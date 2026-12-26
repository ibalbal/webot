package sqlite_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/store"
)

func TestSkillStoreCRUDAndEffectiveOverrides(t *testing.T) {
	db := openTestDB(t)

	if err := db.SeedBuiltinSkills(); err != nil {
		t.Fatalf("SeedBuiltinSkills failed: %v", err)
	}
	// Idempotent second call
	if err := db.SeedBuiltinSkills(); err != nil {
		t.Fatalf("second SeedBuiltinSkills failed: %v", err)
	}

	ctrl, err := db.GetSkillBySlug("", "ai-control")
	if err != nil {
		t.Fatalf("GetSkillBySlug(ai-control) failed: %v", err)
	}
	if ctrl.AccessLevel != "owner" || ctrl.Category != "设备控制" || len(ctrl.Triggers) != 0 {
		t.Fatalf("unexpected builtin ai-control skill: %+v", ctrl)
	}
	chat, err := db.GetSkillBySlug("", "ai-chat")
	if err != nil {
		t.Fatalf("GetSkillBySlug(ai-chat) failed: %v", err)
	}
	if chat.AccessLevel != "all" || chat.Category != "AI 助手" || len(chat.Triggers) != 1 || chat.Triggers[0] != "ai" {
		t.Fatalf("unexpected builtin ai-chat skill: %+v", chat)
	}

	// Custom skill CRUD
	b := createTestBot(t, db)
	created, err := db.CreateSkill(b.UserID, &store.Skill{
		Slug:           "weather",
		Name:           "天气查询",
		Category:       "生活工具",
		Description:    "查询城市天气",
		UsageHint:      "天气 北京",
		Triggers:       []string{"天气", "weather"},
		SkillType:      "http",
		Config:         json.RawMessage(`{"url":"https://example.com/weather"}`),
		AccessLevel:    "all",
		DailyFreeLimit: 3,
		VIPDailyLimit:  20,
		CostPoints:     2,
		RequireQuery:   true,
		SortOrder:      5,
		Enabled:        true,
		ShowInMenu:     true,
	})
	if err != nil {
		t.Fatalf("CreateSkill failed: %v", err)
	}

	got, err := db.GetSkill(b.UserID, created.ID)
	if err != nil {
		t.Fatalf("GetSkill failed: %v", err)
	}
	if got.Slug != "weather" || len(got.Triggers) != 2 || !got.RequireQuery || got.CostPoints != 2 {
		t.Fatalf("unexpected skill: %+v", got)
	}

	got.Name = "实时天气"
	got.CostPoints = 5
	if err := db.UpdateSkill(b.UserID, got); err != nil {
		t.Fatalf("UpdateSkill failed: %v", err)
	}

	// Bot overrides
	disabled := false
	newCost := 1
	newSort := 99
	if err := db.UpsertBotSkill(&store.BotSkill{
		BotID:      b.ID,
		SkillID:    created.ID,
		Enabled:    &disabled,
		CostPoints: &newCost,
		SortOrder:  &newSort,
	}); err != nil {
		t.Fatalf("UpsertBotSkill failed: %v", err)
	}

	eff, err := db.ListEffectiveBotSkills(b.ID)
	if err != nil {
		t.Fatalf("ListEffectiveBotSkills failed: %v", err)
	}
	if len(eff) != 3 {
		t.Fatalf("expected 3 effective skills, got %d", len(eff))
	}
	// Weather should now be sorted last (sort_order=99) with overridden enabled=false and cost=1
	last := eff[len(eff)-1]
	if last.Slug != "weather" || last.Enabled || last.CostPoints != 1 || !last.HasOverride || last.DailyFreeLimit != 3 {
		t.Fatalf("unexpected effective skill override: %+v", last)
	}

	if err := db.DeleteSkill(b.UserID, created.ID); err != nil {
		t.Fatalf("DeleteSkill failed: %v", err)
	}
	skills, err := db.ListSkills(b.UserID)
	if err != nil || len(skills) != 2 {
		t.Fatalf("expected 2 skills after delete, got %d err=%v", len(skills), err)
	}
}

func TestCustomersPointsRedemptionAndUsageStats(t *testing.T) {
	db := openTestDB(t)
	clock := &fakeClock{t: time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)}
	db.SetClock(clock)

	if err := db.SeedBuiltinSkills(); err != nil {
		t.Fatal(err)
	}
	u, err := db.CreateUser("owner1", "Owner")
	if err != nil {
		t.Fatal(err)
	}
	b1, err := db.CreateBot(u.ID, "bot1", "ilink", "p1", nil)
	if err != nil {
		t.Fatal(err)
	}
	b2, err := db.CreateBot(u.ID, "bot2", "ilink", "p2", nil)
	if err != nil {
		t.Fatal(err)
	}

	c1, err := db.UpsertCustomer(b1.ID, "wx_user_1")
	if err != nil {
		t.Fatal(err)
	}
	// Upsert again updates last_active_at and keeps same ID
	clock.Advance(time.Minute)
	c1Again, err := db.UpsertCustomer(b1.ID, "wx_user_1")
	if err != nil || c1Again.ID != c1.ID || c1Again.LastActiveAt <= c1.LastActiveAt {
		t.Fatalf("unexpected upsert result: %+v vs %+v err=%v", c1Again, c1, err)
	}

	// Patch customer
	remark := "老客户"
	pts := 10
	if err := db.UpdateCustomer(c1.ID, store.CustomerPatch{Remark: &remark, Points: &pts}); err != nil {
		t.Fatal(err)
	}

	// Atomic points deduction & refund
	if err := db.DeductCustomerPoints(c1.ID, 4); err != nil {
		t.Fatalf("DeductCustomerPoints(4) failed: %v", err)
	}
	if err := db.DeductCustomerPoints(c1.ID, 7); !errors.Is(err, store.ErrInsufficientPoints) {
		t.Fatalf("expected ErrInsufficientPoints, got %v", err)
	}
	if err := db.RefundCustomerPoints(c1.ID, 2); err != nil {
		t.Fatalf("RefundCustomerPoints(2) failed: %v", err)
	}
	c1Now, err := db.GetCustomer(c1.ID)
	if err != nil || c1Now.Points != 8 || c1Now.Remark != "老客户" {
		t.Fatalf("unexpected customer state: %+v err=%v", c1Now, err)
	}

	// Redemption codes
	now := clock.Now().Unix()
	codes, err := db.CreateRedemptionCodes(u.ID, []store.RedemptionCode{
		{BotID: "", Code: "VIP7DAYS", RewardType: "vip_days", RewardValue: 7, MaxUses: 2, Note: "promo"},
		{BotID: b1.ID, Code: "PTS50", RewardType: "points", RewardValue: 50, MaxUses: 1},
		{BotID: b2.ID, Code: "OTHERBOT", RewardType: "points", RewardValue: 10, MaxUses: 1},
		{BotID: "", Code: "EXPIRED", RewardType: "points", RewardValue: 10, MaxUses: 1, ExpiresAt: now - 1},
	})
	if err != nil || len(codes) != 4 {
		t.Fatalf("CreateRedemptionCodes failed: len=%d err=%v", len(codes), err)
	}

	// Bot mismatch
	if _, err := db.RedeemCode(b1.ID, c1.ID, "OTHERBOT", now); !errors.Is(err, store.ErrCodeBotMismatch) {
		t.Fatalf("expected ErrCodeBotMismatch, got %v", err)
	}
	// Expired
	if _, err := db.RedeemCode(b1.ID, c1.ID, "EXPIRED", now); !errors.Is(err, store.ErrCodeExpired) {
		t.Fatalf("expected ErrCodeExpired, got %v", err)
	}
	// Invalid
	if _, err := db.RedeemCode(b1.ID, c1.ID, "NOPE", now); !errors.Is(err, store.ErrInvalidCode) {
		t.Fatalf("expected ErrInvalidCode, got %v", err)
	}
	// Redeem VIP 7 days (case-insensitive)
	res1, err := db.RedeemCode(b1.ID, c1.ID, "vip7days", now)
	if err != nil {
		t.Fatalf("RedeemCode VIP7DAYS failed: %v", err)
	}
	wantExp1 := now + 7*86400
	if res1.NewPlan != "vip" || res1.NewVIPExpiresAt != wantExp1 {
		t.Fatalf("unexpected VIP result: %+v", res1)
	}
	// Redeem same multi-use code again -> stacks from current vip_expires_at!
	res2, err := db.RedeemCode(b1.ID, c1.ID, "VIP7DAYS", now+100)
	if err != nil {
		t.Fatalf("second RedeemCode VIP7DAYS failed: %v", err)
	}
	if res2.NewVIPExpiresAt != wantExp1+7*86400 {
		t.Fatalf("expected stacked expiry %d, got %d", wantExp1+7*86400, res2.NewVIPExpiresAt)
	}
	// 3rd redeem fails (max_uses=2)
	if _, err := db.RedeemCode(b1.ID, c1.ID, "VIP7DAYS", now+200); !errors.Is(err, store.ErrCodeExhausted) {
		t.Fatalf("expected ErrCodeExhausted, got %v", err)
	}
	// Points redemption
	resPts, err := db.RedeemCode(b1.ID, c1.ID, "PTS50", now+300)
	if err != nil || resPts.NewPoints != 58 {
		t.Fatalf("expected 58 points, got %+v err=%v", resPts, err)
	}

	// List customers filtering
	list, total, err := db.ListCustomers(u.ID, b1.ID, "老客", "vip", 10, 0)
	if err != nil || total != 1 || len(list) != 1 {
		t.Fatalf("ListCustomers mismatch: len=%d total=%d err=%v", len(list), total, err)
	}

	// Skill usage logs & overview stats
	chatSkill, _ := db.GetSkillBySlug("", "ai-chat")
	dayStart := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC).Unix()
	_ = db.RecordSkillUsage(&store.SkillUsageLog{
		BotID: b1.ID, CustomerID: c1.ID, SkillID: chatSkill.ID, SkillSlug: "ai-chat",
		TriggerText: "ai hi", Status: "ok", BilledType: "free", CostPoints: 0, LatencyMs: 120,
		CreatedAt: dayStart + 60,
	})
	_ = db.RecordSkillUsage(&store.SkillUsageLog{
		BotID: b1.ID, CustomerID: c1.ID, SkillID: chatSkill.ID, SkillSlug: "ai-chat",
		TriggerText: "ai hi2", Status: "ok", BilledType: "points", CostPoints: 5, LatencyMs: 150,
		CreatedAt: dayStart + 120,
	})
	_ = db.RecordSkillUsage(&store.SkillUsageLog{
		BotID: b1.ID, CustomerID: c1.ID, SkillID: chatSkill.ID, SkillSlug: "ai-chat",
		TriggerText: "ai fail", Status: "error", BilledType: "free", CostPoints: 0, LatencyMs: 50,
		ErrorMessage: "boom", CreatedAt: dayStart + 180,
	})

	freeCnt, err := db.CountCustomerDailyFreeUsage(b1.ID, c1.ID, chatSkill.ID, dayStart)
	if err != nil || freeCnt != 1 {
		t.Fatalf("expected 1 daily free usage, got %d err=%v", freeCnt, err)
	}
	totalCnt, err := db.CountCustomerDailyTotalUsage(b1.ID, c1.ID, chatSkill.ID, dayStart)
	if err != nil || totalCnt != 2 {
		t.Fatalf("expected 2 daily total usage, got %d err=%v", totalCnt, err)
	}
	logs, err := db.ListSkillUsageLogs(u.ID, b1.ID, c1.ID, chatSkill.ID, 10)
	if err != nil || len(logs) != 3 {
		t.Fatalf("expected 3 logs, got %d err=%v", len(logs), err)
	}

	overview, err := db.GetOverviewStats(u.ID, dayStart)
	if err != nil {
		t.Fatalf("GetOverviewStats failed: %v", err)
	}
	if overview.TotalBots != 2 || overview.OnlineBots != 2 || overview.TotalSkills != 2 ||
		overview.TotalCustomers != 1 || overview.VIPCustomers != 1 ||
		overview.TodayCalls != 2 || overview.TodayPointsSpent != 5 {
		t.Fatalf("unexpected overview stats: %+v", overview)
	}
}
