package skill

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type memRepo struct {
	mu          sync.Mutex
	customers   map[string]*Customer // key: botID + ":" + senderID
	byID        map[string]*Customer // key: customerID
	skills      map[string][]EffectiveSkill
	logs        []UsageLog
	codes       map[string]*RedemptionCode
	usedByCust  map[string]map[string]bool // code -> customerID -> true
	nextCustSeq int
}

func newMemRepo() *memRepo {
	return &memRepo{
		customers:  make(map[string]*Customer),
		byID:       make(map[string]*Customer),
		skills:     make(map[string][]EffectiveSkill),
		codes:      make(map[string]*RedemptionCode),
		usedByCust: make(map[string]map[string]bool),
	}
}

func (m *memRepo) UpsertCustomer(_ context.Context, botID, senderID string) (*Customer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := botID + ":" + senderID
	if c, ok := m.customers[key]; ok {
		cp := *c
		return &cp, nil
	}
	m.nextCustSeq++
	c := &Customer{
		ID:       fmt.Sprintf("cust-%d", m.nextCustSeq),
		BotID:    botID,
		SenderID: senderID,
		Plan:     PlanFree,
	}
	m.customers[key] = c
	m.byID[c.ID] = c
	cp := *c
	return &cp, nil
}

func (m *memRepo) ListBotEffectiveSkills(_ context.Context, botID string) ([]EffectiveSkill, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.skills[botID]
	out := make([]EffectiveSkill, len(list))
	copy(out, list)
	return out, nil
}

func (m *memRepo) CountCustomerDailyFreeUsage(_ context.Context, botID, customerID, skillID string, dayStartUnix int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for _, l := range m.logs {
		if l.BotID == botID && l.CustomerID == customerID && l.SkillID == skillID &&
			l.CreatedAt >= dayStartUnix && l.Status == UsageStatusOK && l.BilledType == BilledFree {
			count++
		}
	}
	return count, nil
}

func (m *memRepo) CountCustomerDailyTotalUsage(_ context.Context, botID, customerID, skillID string, dayStartUnix int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for _, l := range m.logs {
		if l.BotID == botID && l.CustomerID == customerID && l.SkillID == skillID &&
			l.CreatedAt >= dayStartUnix && l.Status == UsageStatusOK {
			count++
		}
	}
	return count, nil
}

func (m *memRepo) DeductCustomerPoints(_ context.Context, customerID string, cost int) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.byID[customerID]
	if !ok || c.Points < cost {
		return false, nil
	}
	c.Points -= cost
	return true, nil
}

func (m *memRepo) RefundCustomerPoints(_ context.Context, customerID string, amount int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.byID[customerID]; ok {
		c.Points += amount
	}
	return nil
}

func (m *memRepo) RecordUsage(_ context.Context, log *UsageLog) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logs = append(m.logs, *log)
	return nil
}

func (m *memRepo) RedeemCode(_ context.Context, botID, customerID, code string, nowUnix int64) (*RedemptionResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	rc, ok := m.codes[code]
	if !ok {
		return nil, ErrCodeNotFound
	}
	if rc.BotID != "" && rc.BotID != botID {
		return nil, ErrCodeWrongBot
	}
	if rc.ExpiresAt > 0 && rc.ExpiresAt <= nowUnix {
		return nil, ErrCodeExpired
	}
	if rc.MaxUses > 0 && rc.UsedCount >= rc.MaxUses {
		return nil, ErrCodeExhausted
	}
	if m.usedByCust[code] != nil && m.usedByCust[code][customerID] {
		return nil, ErrCodeAlreadyUsed
	}
	c, ok := m.byID[customerID]
	if !ok {
		return nil, errors.New("customer not found")
	}

	rc.UsedCount++
	if m.usedByCust[code] == nil {
		m.usedByCust[code] = make(map[string]bool)
	}
	m.usedByCust[code][customerID] = true

	res := &RedemptionResult{
		Code:  code,
		Type:  rc.Type,
		Value: rc.Value,
	}

	switch rc.Type {
	case CodeTypeVIPDays:
		base := nowUnix
		if c.Plan == PlanVIP && c.VIPExpiresAt > base {
			base = c.VIPExpiresAt
		}
		c.Plan = PlanVIP
		c.VIPExpiresAt = base + int64(rc.Value)*86400
		res.NewPlan = c.Plan
		res.VIPExpiresAt = c.VIPExpiresAt
		res.NewPoints = c.Points
	case CodeTypePoints:
		c.Points += rc.Value
		res.NewPlan = c.Plan
		res.VIPExpiresAt = c.VIPExpiresAt
		res.NewPoints = c.Points
	}
	return res, nil
}

func TestEngine_SystemCommands_MenuAccountRedeem(t *testing.T) {
	repo := newMemRepo()
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 11, 23, 10, 0, 0, 0, loc)

	bot := BotConfig{
		BotID:         "bot-1",
		OwnerSenderID: "owner-wx",
	}

	repo.skills["bot-1"] = []EffectiveSkill{
		{
			Skill: Skill{
				ID:             "s-drama",
				Slug:           "drama",
				Name:           "短剧搜索",
				Type:           SkillTypeTemplate,
				AccessLevel:    AccessAll,
				DailyFreeLimit: 3,
				ShowInMenu:     true,
				Enabled:        true,
				SortOrder:      1,
				Triggers:       []TriggerRule{{Type: TriggerPrefix, Value: "短剧"}},
				TemplateConfig: &TemplateConfig{Body: "搜索：{{query}}"},
			},
		},
		{
			Skill: Skill{
				ID:          "s-owner",
				Slug:        "owner-ops",
				Name:        "老板后台",
				Type:        SkillTypeTemplate,
				AccessLevel: AccessOwner,
				ShowInMenu:  true,
				Enabled:     true,
				SortOrder:   0,
				Triggers:    []TriggerRule{{Type: TriggerSlash, Value: "/ops"}},
				TemplateConfig: &TemplateConfig{
					Body: "ops ok",
				},
			},
		},
	}

	repo.codes["VIP7"] = &RedemptionCode{
		Code:    "VIP7",
		Type:    CodeTypeVIPDays,
		Value:   7,
		MaxUses: 1,
	}
	repo.codes["PTS20"] = &RedemptionCode{
		Code:    "PTS20",
		Type:    CodeTypePoints,
		Value:   20,
		MaxUses: 5,
	}

	eng := NewEngine(repo, nil, WithClock(func() time.Time { return now }), WithLocation(loc))

	// 1. Menu as normal user hides owner skill
	res, err := eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "user-1", Content: "菜单"})
	if err != nil {
		t.Fatalf("HandleMessage(菜单): %v", err)
	}
	if !res.Handled || res.Kind != ResultKindSystemMenu {
		t.Fatalf("unexpected result: %+v", res)
	}
	if strings.Contains(res.Reply, "老板后台") {
		t.Errorf("owner skill leaked in menu: %s", res.Reply)
	}
	if !strings.Contains(res.Reply, "短剧搜索") {
		t.Errorf("expected public skill in menu: %s", res.Reply)
	}

	// 2. Account status before redemption
	res, err = eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "user-1", Content: "我的"})
	if err != nil {
		t.Fatalf("HandleMessage(我的): %v", err)
	}
	if res.Kind != ResultKindSystemAccount || !strings.Contains(res.Reply, "普通用户") || !strings.Contains(res.Reply, "剩余 3/3 次") {
		t.Errorf("unexpected account reply:\n%s", res.Reply)
	}

	// 3. Bare redeem gives hint
	res, err = eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "user-1", Content: "兑换"})
	if err != nil || !strings.Contains(res.Reply, "兑换 卡密") {
		t.Errorf("expected bare redeem usage hint, got %+v err=%v", res, err)
	}

	// 4. Redeem points with Chinese colon
	res, err = eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "user-1", Content: "兑换：PTS20"})
	if err != nil || !strings.Contains(res.Reply, "20 积分") {
		t.Errorf("expected points redemption success, got %+v err=%v", res, err)
	}

	// 5. Redeem VIP
	res, err = eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "user-1", Content: "兑换 VIP7"})
	if err != nil || !strings.Contains(res.Reply, "7 天") {
		t.Errorf("expected VIP redemption success, got %+v err=%v", res, err)
	}

	// 6. Re-using exhausted code fails cleanly
	res, err = eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "user-2", Content: "redeem VIP7"})
	if err != nil || !strings.Contains(res.Reply, "兑换完") {
		t.Errorf("expected exhausted code message, got %+v err=%v", res, err)
	}

	// 7. Account status after VIP redemption shows VIP
	res, err = eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "user-1", Content: "/my"})
	if err != nil || !strings.Contains(res.Reply, "VIP 会员") || !strings.Contains(res.Reply, "20 积分") {
		t.Errorf("expected VIP + 20 points in account status:\n%s", res.Reply)
	}
}

func TestEngine_OwnerOnlySkillAndBarePrefixHint(t *testing.T) {
	repo := newMemRepo()
	builtins := NewBuiltinRegistry()

	ownerCalls := 0
	builtins.RegisterFunc("owner-ops", func(_ context.Context, req ExecuteRequest, _ EffectiveSkill) (ExecuteResponse, error) {
		ownerCalls++
		return ExecuteResponse{Reply: "secret-status:" + req.Query, Consume: true}, nil
	})

	httpCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpCalls++
		var req ExecuteRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"reply": "结果:" + req.Query})
	}))
	defer srv.Close()

	bot := BotConfig{BotID: "bot-1", OwnerSenderID: "owner-1"}
	repo.skills["bot-1"] = []EffectiveSkill{
		{
			Skill: Skill{
				ID:          "s-owner",
				Slug:        "owner-ops",
				Name:        "私有运维",
				Type:        SkillTypeBuiltin,
				AccessLevel: AccessOwner,
				UsageHint:   "绝密提示：发送 运维 指令",
				ShowInMenu:  true,
				Enabled:     true,
				Triggers:    []TriggerRule{{Type: TriggerPrefix, Value: "运维"}},
			},
		},
		{
			Skill: Skill{
				ID:             "s-drama",
				Slug:           "drama",
				Name:           "短剧搜索",
				Type:           SkillTypeHTTP,
				AccessLevel:    AccessAll,
				DailyFreeLimit: 1,
				UsageHint:      "请发送：短剧 剧名（例如：短剧 斗破）",
				ShowInMenu:     true,
				Enabled:        true,
				Triggers:       []TriggerRule{{Type: TriggerPrefix, Value: "短剧"}},
				HTTPConfig:     &HTTPConfig{URL: srv.URL, AllowPrivateNet: true},
			},
		},
	}

	eng := NewEngine(repo, builtins)

	// Normal user guesses owner skill -> denied with generic fallback (does NOT leak name or UsageHint)
	res, err := eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "normie", Content: "运维"})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.Kind != ResultKindDenied || ownerCalls != 0 {
		t.Fatalf("expected denied without execution, got res=%+v calls=%d", res, ownerCalls)
	}
	if strings.Contains(res.Reply, "绝密") || strings.Contains(res.Reply, "私有运维") {
		t.Errorf("owner skill details leaked in denial reply: %s", res.Reply)
	}

	// Owner executes owner skill -> allowed, billed_type = owner
	res, err = eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "owner-1", Content: "运维 restart"})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.Kind != ResultKindSkill || res.BilledType != BilledOwner || res.Reply != "secret-status:restart" || ownerCalls != 1 {
		t.Fatalf("owner execution failed: res=%+v calls=%d", res, ownerCalls)
	}

	// Bare prefix on HTTP skill returns UsageHint WITHOUT charging or calling HTTP server!
	res, err = eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "normie", Content: "短剧"})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.Kind != ResultKindUsageHint || res.Reply != "请发送：短剧 剧名（例如：短剧 斗破）" || res.Consumed || httpCalls != 0 {
		t.Fatalf("bare prefix should return usage hint without calling/charging: res=%+v httpCalls=%d", res, httpCalls)
	}

	// Actual query consumes the 1 daily free call
	res, err = eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "normie", Content: "短剧：斗破"})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.Kind != ResultKindSkill || res.Reply != "结果:斗破" || res.BilledType != BilledFree || !res.Consumed || httpCalls != 1 {
		t.Fatalf("expected successful billed call: res=%+v httpCalls=%d", res, httpCalls)
	}
}

func TestEngine_QuotaPointsRefundAndVIP(t *testing.T) {
	repo := newMemRepo()
	builtins := NewBuiltinRegistry()

	loc := time.FixedZone("CST", 8*3600)
	currentTime := time.Date(2026, 11, 23, 14, 0, 0, 0, loc)

	var nextConsume bool = true
	var nextErr error
	builtins.RegisterFunc("search", func(_ context.Context, req ExecuteRequest, _ EffectiveSkill) (ExecuteResponse, error) {
		if nextErr != nil {
			return ExecuteResponse{}, nextErr
		}
		return ExecuteResponse{Reply: "found:" + req.Query, Consume: nextConsume}, nil
	})

	bot := BotConfig{BotID: "bot-1"}
	repo.skills["bot-1"] = []EffectiveSkill{
		{
			Skill: Skill{
				ID:             "s-search",
				Slug:           "search",
				Name:           "搜索",
				Type:           SkillTypeBuiltin,
				AccessLevel:    AccessAll,
				DailyFreeLimit: 2,
				VIPDailyLimit:  0, // unlimited for VIP
				CostPoints:     5,
				DenyReply:      "额度用完啦，请充值！",
				Enabled:        true,
				ShowInMenu:     true,
				Triggers:       []TriggerRule{{Type: TriggerPrefix, Value: "搜"}},
			},
		},
	}

	eng := NewEngine(repo, builtins, WithClock(func() time.Time { return currentTime }), WithLocation(loc))

	// Give free user 10 points (enough for 2 paid calls after 2 free calls)
	c, _ := repo.UpsertCustomer(context.Background(), "bot-1", "u1")
	repo.byID[c.ID].Points = 10

	// Call 1 (free): consume=false -> MUST NOT count against daily free quota!
	nextConsume = false
	res, err := eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "u1", Content: "搜 无结果"})
	if err != nil || res.Consumed || res.Reply != "found:无结果" {
		t.Fatalf("call 1 (no_charge) failed: res=%+v err=%v", res, err)
	}

	// Call 2 & 3 (free): consume=true -> uses 2/2 daily free quota
	nextConsume = true
	for i := 1; i <= 2; i++ {
		res, err = eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "u1", Content: fmt.Sprintf("搜 kw%d", i)})
		if err != nil || res.BilledType != BilledFree || !res.Consumed {
			t.Fatalf("free call %d failed: res=%+v err=%v", i, res, err)
		}
	}

	// Call 4 (points fallback, 10 -> 5): consume=false -> MUST refund points back to 10!
	nextConsume = false
	res, err = eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "u1", Content: "搜 没找到"})
	if err != nil || res.Consumed || res.CostPoints != 0 {
		t.Fatalf("call 4 (points no_charge) failed: res=%+v err=%v", res, err)
	}
	if repo.byID[c.ID].Points != 10 {
		t.Fatalf("points were not refunded on consume=false: got %d, want 10", repo.byID[c.ID].Points)
	}

	// Call 5 (points fallback): executor error -> MUST refund points back to 10 and return friendly error!
	nextErr = errors.New("upstream db connection refused at 10.0.0.5")
	res, err = eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "u1", Content: "搜 报错"})
	if err != nil || res.Kind != ResultKindError || res.Consumed {
		t.Fatalf("call 5 (error) failed: res=%+v err=%v", res, err)
	}
	if strings.Contains(res.Reply, "10.0.0.5") || strings.Contains(res.Reply, "db connection") {
		t.Errorf("error reply leaked internal details: %s", res.Reply)
	}
	if repo.byID[c.ID].Points != 10 {
		t.Fatalf("points were not refunded on executor error: got %d, want 10", repo.byID[c.ID].Points)
	}

	// Call 6 & 7 (points fallback): consume=true -> deducts 5 each, balance 10 -> 5 -> 0
	nextErr = nil
	nextConsume = true
	for i := 1; i <= 2; i++ {
		res, err = eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "u1", Content: fmt.Sprintf("搜 paid%d", i)})
		if err != nil || res.BilledType != BilledPoints || res.CostPoints != 5 || !res.Consumed {
			t.Fatalf("paid call %d failed: res=%+v err=%v", i, res, err)
		}
	}
	if repo.byID[c.ID].Points != 0 {
		t.Fatalf("expected 0 points remaining, got %d", repo.byID[c.ID].Points)
	}

	// Call 8: free exhausted and 0 points -> denied with custom DenyReply
	res, err = eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "u1", Content: "搜 超限"})
	if err != nil || res.Kind != ResultKindDenied || res.Reply != "额度用完啦，请充值！" {
		t.Fatalf("expected denial with custom DenyReply, got res=%+v err=%v", res, err)
	}

	// Upgrade user to VIP -> unlimited calls succeed!
	repo.byID[c.ID].Plan = PlanVIP
	repo.byID[c.ID].VIPExpiresAt = currentTime.Add(24 * time.Hour).Unix()
	for i := 0; i < 5; i++ {
		res, err = eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "u1", Content: "搜 vip"})
		if err != nil || res.BilledType != BilledVIP || !res.Consumed {
			t.Fatalf("VIP call %d failed: res=%+v err=%v", i, res, err)
		}
	}

	// Advance clock by 2 days -> VIP expired AND new day -> free quota resets!
	currentTime = currentTime.Add(48 * time.Hour)
	res, err = eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "u1", Content: "搜 nextday"})
	if err != nil || res.BilledType != BilledFree || !res.Consumed {
		t.Fatalf("expected expired VIP to fall back to fresh daily free quota: res=%+v err=%v", res, err)
	}
}

func TestEngine_FallbackModesAndBlockedUser(t *testing.T) {
	repo := newMemRepo()
	builtins := NewBuiltinRegistry()
	builtins.RegisterFunc("ai-chat", func(_ context.Context, req ExecuteRequest, _ EffectiveSkill) (ExecuteResponse, error) {
		return ExecuteResponse{Reply: "AI:" + req.Query, Consume: true}, nil
	})

	repo.skills["bot-ai"] = []EffectiveSkill{
		{
			Skill: Skill{
				ID:          "s-ai",
				Slug:        "ai-chat",
				Name:        "AI对话",
				Type:        SkillTypeBuiltin,
				AccessLevel: AccessAll,
				Enabled:     true,
			},
		},
	}

	eng := NewEngine(repo, builtins)

	// Silent mode -> Handled=false
	res, err := eng.HandleMessage(context.Background(), InboundMessage{
		Bot:      BotConfig{BotID: "bot-silent", FallbackMode: FallbackSilent},
		SenderID: "u1",
		Content:  "随便聊聊",
	})
	if err != nil || res.Handled || res.Kind != ResultKindSilent {
		t.Fatalf("expected silent unhandled result, got res=%+v err=%v", res, err)
	}

	// AI chat fallback -> delegates to enabled builtin ai-chat
	res, err = eng.HandleMessage(context.Background(), InboundMessage{
		Bot:      BotConfig{BotID: "bot-ai", FallbackMode: FallbackAIChat},
		SenderID: "u1",
		Content:  "你好呀",
	})
	if err != nil || !res.Handled || res.SkillSlug != "ai-chat" || res.Reply != "AI:你好呀" {
		t.Fatalf("expected ai-chat fallback delegation, got res=%+v err=%v", res, err)
	}

	// AI chat fallback when ai-chat is NOT enabled on bot -> falls back to menu hint
	res, err = eng.HandleMessage(context.Background(), InboundMessage{
		Bot:      BotConfig{BotID: "bot-no-ai", FallbackMode: FallbackAIChat},
		SenderID: "u1",
		Content:  "你好呀",
	})
	if err != nil || !res.Handled || res.Kind != ResultKindFallback || res.Reply != DefaultFallbackReply {
		t.Fatalf("expected menu hint fallback when ai-chat not enabled, got res=%+v err=%v", res, err)
	}

	// Blocked customer is denied
	c, _ := repo.UpsertCustomer(context.Background(), "bot-ai", "bad-user")
	repo.byID[c.ID].Blocked = true
	res, err = eng.HandleMessage(context.Background(), InboundMessage{
		Bot:      BotConfig{BotID: "bot-ai", FallbackMode: FallbackAIChat},
		SenderID: "bad-user",
		Content:  "菜单",
	})
	if err != nil || !res.Handled || res.Kind != ResultKindBlocked {
		t.Fatalf("expected blocked result, got res=%+v err=%v", res, err)
	}
}

func TestEngine_TestSkillSimulator(t *testing.T) {
	repo := newMemRepo()
	eng := NewEngine(repo, nil)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req ExecuteRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"reply": fmt.Sprintf("sim[%s]:%s(vip=%v)", req.Trigger, req.Query, req.User.IsVIP),
		})
	}))
	defer srv.Close()

	httpSkill := Skill{
		ID:       "draft-1",
		Slug:     "drama",
		Name:     "短剧搜索",
		Type:     SkillTypeHTTP,
		Enabled:  false, // Even disabled draft skills can be tested!
		Triggers: []TriggerRule{{Type: TriggerPrefix, Value: "短剧"}},
		HTTPConfig: &HTTPConfig{
			URL:             srv.URL,
			AllowPrivateNet: true,
		},
	}

	result := eng.TestSkill(context.Background(), httpSkill, TestRequest{
		BotID:      "bot-1",
		IsVIP:      true,
		RawContent: "短剧 庆余年",
	})
	if !result.OK {
		t.Fatalf("TestSkill failed: %+v", result)
	}
	if result.Response.Reply != "sim[短剧]:庆余年(vip=true)" || !result.Response.Consume {
		t.Errorf("unexpected TestSkill response: %+v", result.Response)
	}
	// Verify repo was completely untouched (no customers created, no usage logs recorded).
	if len(repo.customers) != 0 || len(repo.logs) != 0 {
		t.Errorf("TestSkill mutated repository: customers=%d logs=%d", len(repo.customers), len(repo.logs))
	}

	// Template skill simulation
	tplSkill := Skill{
		Slug:           "welcome",
		Type:           SkillTypeTemplate,
		TemplateConfig: &TemplateConfig{Body: "Hi {{sender_id}}, query={{query}}, pts={{points}}"},
	}
	tplResult := eng.TestSkill(context.Background(), tplSkill, TestRequest{
		SenderID: "admin",
		Query:    "hello",
		Points:   99,
	})
	if !tplResult.OK || tplResult.Response.Reply != "Hi admin, query=hello, pts=99" {
		t.Fatalf("template TestSkill failed: %+v", tplResult)
	}
}

func TestEngine_VIPOnlySkillAndMergeEffectiveSkill(t *testing.T) {
	repo := newMemRepo()
	builtins := NewBuiltinRegistry()
	builtins.RegisterFunc("vip-tool", func(_ context.Context, req ExecuteRequest, _ EffectiveSkill) (ExecuteResponse, error) {
		return ExecuteResponse{Reply: "vip-ok:" + req.Query, Consume: true}, nil
	})

	overrideAccess := AccessVIP
	overrideVIPDaily := 1
	overridePoints := 20
	base := Skill{
		ID:          "s-vip",
		Slug:        "vip-tool",
		Name:        "VIP工具",
		Type:        SkillTypeBuiltin,
		AccessLevel: AccessAll,
		Enabled:     true,
		ShowInMenu:  true,
		Triggers:    []TriggerRule{{Type: TriggerPrefix, Value: "高级"}},
		ExtraConfig: map[string]any{"a": 1, "b": 2},
	}
	eff := MergeEffectiveSkill(base, &BotSkill{
		BotID:         "bot-1",
		SkillID:       "s-vip",
		Enabled:       true,
		AccessLevel:   &overrideAccess,
		VIPDailyLimit: &overrideVIPDaily,
		CostPoints:    &overridePoints,
		ExtraConfig:   map[string]any{"b": 99, "c": 3},
	})
	if eff.AccessLevel != AccessVIP || eff.VIPDailyLimit != 1 || eff.CostPoints != 20 || eff.ExtraConfig["b"] != 99 || eff.ExtraConfig["c"] != 3 {
		t.Fatalf("MergeEffectiveSkill did not merge overrides cleanly: %+v", eff)
	}

	repo.skills["bot-1"] = []EffectiveSkill{eff}
	eng := NewEngine(repo, builtins)
	bot := BotConfig{BotID: "bot-1"}

	// Non-VIP with 0 points -> denied
	res, err := eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "free-u", Content: "高级 测试"})
	if err != nil || res.Kind != ResultKindDenied {
		t.Fatalf("expected denial for non-VIP with 0 points: res=%+v err=%v", res, err)
	}

	// Give non-VIP 20 points -> pay-per-use succeeds
	c, _ := repo.UpsertCustomer(context.Background(), "bot-1", "free-u")
	repo.byID[c.ID].Points = 20
	res, err = eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "free-u", Content: "高级 测试"})
	if err != nil || res.Kind != ResultKindSkill || res.BilledType != BilledPoints || res.CostPoints != 20 {
		t.Fatalf("expected points pay-per-use success: res=%+v err=%v", res, err)
	}

	// VIP user respects VIPDailyLimit=1
	vc, _ := repo.UpsertCustomer(context.Background(), "bot-1", "vip-u")
	repo.byID[vc.ID].Plan = PlanVIP
	repo.byID[vc.ID].VIPExpiresAt = 0 // lifetime VIP
	res, err = eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "vip-u", Content: "高级 第一次"})
	if err != nil || res.Kind != ResultKindSkill || res.BilledType != BilledVIP {
		t.Fatalf("expected 1st VIP call to succeed: res=%+v err=%v", res, err)
	}
	res, err = eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "vip-u", Content: "高级 第二次"})
	if err != nil || res.Kind != ResultKindDenied {
		t.Fatalf("expected 2nd VIP call to hit VIPDailyLimit: res=%+v err=%v", res, err)
	}
}
