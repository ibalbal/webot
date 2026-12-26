package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/openilink/openilink-hub/internal/bot"
	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/skill"
	"github.com/openilink/openilink-hub/internal/store"
)

// skillStoredConfig is the unified JSON structure stored inside store.Skill.Config.
type skillStoredConfig struct {
	URL             string            `json:"url,omitempty"`
	Secret          string            `json:"secret,omitempty"`
	Headers         map[string]string `json:"headers,omitempty"`
	TimeoutSec      int               `json:"timeout_sec,omitempty"`
	AllowPrivateNet bool              `json:"allow_private_net,omitempty"`
	ExtraConfig     map[string]any    `json:"extra_config,omitempty"`
	TemplateBody    string            `json:"template_body,omitempty"`
}

func encodeTriggerRules(rules []skill.TriggerRule) []string {
	out := make([]string, 0, len(rules))
	for _, r := range rules {
		v := strings.TrimSpace(r.Value)
		if v == "" {
			continue
		}
		mode := strings.ToLower(strings.TrimSpace(r.Type))
		switch mode {
		case skill.TriggerSlash, skill.TriggerExact, skill.TriggerPrefix, skill.TriggerRegex:
		default:
			if strings.HasPrefix(v, "/") {
				mode = skill.TriggerSlash
			} else {
				mode = skill.TriggerPrefix
			}
		}
		if mode == skill.TriggerSlash && !strings.HasPrefix(v, "/") {
			v = "/" + v
		}
		out = append(out, mode+":"+v)
	}
	return out
}

func decodeTriggerRules(raw []string) []skill.TriggerRule {
	out := make([]skill.TriggerRule, 0, len(raw))
	for _, item := range raw {
		s := strings.TrimSpace(item)
		if s == "" {
			continue
		}
		var mode, val string
		for _, prefix := range []string{"slash:", "exact:", "prefix:", "regex:"} {
			if strings.HasPrefix(s, prefix) {
				mode = strings.TrimSuffix(prefix, ":")
				val = strings.TrimSpace(strings.TrimPrefix(s, prefix))
				break
			}
		}
		if mode == "" {
			if strings.HasPrefix(s, "/") {
				mode = skill.TriggerSlash
				val = s
			} else {
				mode = skill.TriggerPrefix
				val = s
			}
		}
		if val == "" {
			continue
		}
		if mode == skill.TriggerSlash && !strings.HasPrefix(val, "/") {
			val = "/" + val
		}
		out = append(out, skill.TriggerRule{Type: mode, Value: val})
	}
	return out
}

func parseStoredConfig(raw json.RawMessage) skillStoredConfig {
	var cfg skillStoredConfig
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &cfg)
	}
	return cfg
}

func storeSkillToEngine(sk store.Skill) skill.Skill {
	cfg := parseStoredConfig(sk.Config)
	reqQuery := sk.RequireQuery
	out := skill.Skill{
		ID:             sk.ID,
		Slug:           sk.Slug,
		Name:           sk.Name,
		Description:    sk.Description,
		Category:       sk.Category,
		Type:           sk.SkillType,
		Triggers:       decodeTriggerRules(sk.Triggers),
		UsageHint:      sk.UsageHint,
		RequireQuery:   &reqQuery,
		AccessLevel:    sk.AccessLevel,
		DailyFreeLimit: sk.DailyFreeLimit,
		VIPDailyLimit:  sk.VIPDailyLimit,
		CostPoints:     sk.CostPoints,
		DenyReply:      sk.DenyReply,
		ShowInMenu:     sk.ShowInMenu,
		SortOrder:      sk.SortOrder,
		Enabled:        sk.Enabled,
		ExtraConfig:    cfg.ExtraConfig,
		CreatedAt:      sk.CreatedAt,
		UpdatedAt:      sk.UpdatedAt,
	}
	switch sk.SkillType {
	case skill.SkillTypeHTTP:
		out.HTTPConfig = &skill.HTTPConfig{
			URL:             cfg.URL,
			Secret:          cfg.Secret,
			Headers:         cfg.Headers,
			TimeoutSec:      cfg.TimeoutSec,
			AllowPrivateNet: cfg.AllowPrivateNet,
			ExtraConfig:     cfg.ExtraConfig,
		}
	case skill.SkillTypeTemplate:
		out.TemplateConfig = &skill.TemplateConfig{
			Body: cfg.TemplateBody,
		}
	}
	return out
}

func storeCustomerToEngine(c *store.BotCustomer) *skill.Customer {
	if c == nil {
		return nil
	}
	return &skill.Customer{
		ID:           c.ID,
		BotID:        c.BotID,
		SenderID:     c.SenderID,
		Plan:         c.Plan,
		VIPExpiresAt: c.VIPExpiresAt,
		Points:       c.Points,
		Blocked:      c.Blocked,
		Note:         c.Remark,
		CreatedAt:    c.FirstSeenAt,
		UpdatedAt:    c.LastActiveAt,
	}
}

// skillStoreAdapter bridges store.Store to skill.Repository.
type skillStoreAdapter struct {
	store store.Store
}

func (a *skillStoreAdapter) UpsertCustomer(_ context.Context, botID, senderID string) (*skill.Customer, error) {
	c, err := a.store.UpsertCustomer(botID, senderID)
	if err != nil {
		return nil, err
	}
	return storeCustomerToEngine(c), nil
}

func isSkillAdmin(st store.Store, userID string) bool {
	u, err := st.GetUserByID(userID)
	return err == nil && u != nil && u.Status == store.StatusActive && store.IsAdmin(u.Role)
}

func (a *skillStoreAdapter) ListBotEffectiveSkills(_ context.Context, botID string) ([]skill.EffectiveSkill, error) {
	items, err := a.store.ListEffectiveBotSkills(botID)
	if err != nil {
		return nil, err
	}
	b, err := a.store.GetBot(botID)
	if err != nil {
		return nil, err
	}
	checked, privateAllowed := false, false
	out := make([]skill.EffectiveSkill, 0, len(items))
	for _, item := range items {
		eng := storeSkillToEngine(item.Skill)
		// Refresh permission when the owner loses the administrator role.
		if eng.HTTPConfig != nil && eng.HTTPConfig.AllowPrivateNet {
			if !checked {
				privateAllowed = isSkillAdmin(a.store, b.UserID)
				checked = true
			}
			eng.HTTPConfig.AllowPrivateNet = privateAllowed
		}
		if eng.Slug == "ai-control" && b != nil {
			eng.Enabled = eng.Enabled && b.AIControlEnabled
		}
		out = append(out, skill.EffectiveSkill{
			Skill: eng,
			BotID: botID,
		})
	}
	return out, nil
}

func (a *skillStoreAdapter) CountCustomerDailyFreeUsage(_ context.Context, botID, customerID, skillID string, dayStartUnix int64) (int, error) {
	return a.store.CountCustomerDailyFreeUsage(botID, customerID, skillID, dayStartUnix)
}

func (a *skillStoreAdapter) CountCustomerDailyTotalUsage(_ context.Context, botID, customerID, skillID string, dayStartUnix int64) (int, error) {
	return a.store.CountCustomerDailyTotalUsage(botID, customerID, skillID, dayStartUnix)
}

func (a *skillStoreAdapter) DeductCustomerPoints(_ context.Context, customerID string, cost int) (bool, error) {
	err := a.store.DeductCustomerPoints(customerID, cost)
	if errors.Is(err, store.ErrInsufficientPoints) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (a *skillStoreAdapter) RefundCustomerPoints(_ context.Context, customerID string, amount int) error {
	return a.store.RefundCustomerPoints(customerID, amount)
}

func (a *skillStoreAdapter) RecordUsage(_ context.Context, log *skill.UsageLog) error {
	if log == nil {
		return nil
	}
	return a.store.RecordSkillUsage(&store.SkillUsageLog{
		BotID:        log.BotID,
		CustomerID:   log.CustomerID,
		SkillID:      log.SkillID,
		SkillSlug:    log.SkillSlug,
		TriggerText:  log.Trigger,
		Status:       log.Status,
		BilledType:   log.BilledType,
		CostPoints:   log.CostPoints,
		LatencyMs:    log.LatencyMs,
		ErrorMessage: log.ErrorMsg,
		CreatedAt:    log.CreatedAt,
	})
}

func (a *skillStoreAdapter) RedeemCode(_ context.Context, botID, customerID, code string, nowUnix int64) (*skill.RedemptionResult, error) {
	res, err := a.store.RedeemCode(botID, customerID, code, nowUnix)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrInvalidCode):
			return nil, skill.ErrCodeNotFound
		case errors.Is(err, store.ErrCodeExpired):
			return nil, skill.ErrCodeExpired
		case errors.Is(err, store.ErrCodeExhausted):
			return nil, skill.ErrCodeExhausted
		case errors.Is(err, store.ErrCodeBotMismatch):
			return nil, skill.ErrCodeWrongBot
		default:
			return nil, err
		}
	}
	return &skill.RedemptionResult{
		Code:         res.Code,
		Type:         res.RewardType,
		Value:        res.RewardValue,
		NewPlan:      res.NewPlan,
		VIPExpiresAt: res.NewVIPExpiresAt,
		NewPoints:    res.NewPoints,
	}, nil
}

func extractBotOwnerSenderID(b *store.Bot) string {
	if b == nil || b.Provider != "ilink" || len(b.Credentials) == 0 {
		return ""
	}
	var creds struct {
		ILinkUserID string `json:"ilink_user_id"`
	}
	if err := json.Unmarshal(b.Credentials, &creds); err != nil {
		return ""
	}
	return strings.TrimSpace(creds.ILinkUserID)
}

func normalizeFallbackMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "ai_router":
		return skill.FallbackAIRouter
	case "ai", "ai_chat":
		return skill.FallbackAIChat
	case "silent":
		return skill.FallbackSilent
	default:
		return skill.FallbackMenuHint
	}
}

func (s *Server) routerConfigSnapshot() skill.RouterConfig {
	cfg, err := s.Store.GetRouterConfig()
	if err != nil || cfg == nil {
		return skill.RouterConfig{}
	}
	return skill.RouterConfig{
		Enabled:      cfg.Enabled,
		BaseURL:      cfg.BaseURL,
		APIKey:       cfg.APIKey,
		Model:        cfg.Model,
		TimeoutMs:    cfg.TimeoutMs,
		SystemPrompt: cfg.SystemPrompt,
	}
}

func (s *Server) skillEngine() *skill.Engine {
	s.skillEngineOnce.Do(func() {
		builtins := skill.NewBuiltinRegistry()

		// Builtin: ai-control (natural-language remote computer control)
		builtins.RegisterFunc("ai-control", func(ctx context.Context, req skill.ExecuteRequest, _ skill.EffectiveSkill) (skill.ExecuteResponse, error) {
			if s.BotManager == nil {
				return skill.ExecuteResponse{Reply: "AI 控制服务未就绪。", Consume: false}, nil
			}
			b, err := s.Store.GetBot(req.BotID)
			if err != nil || b == nil {
				return skill.ExecuteResponse{Reply: "当前未关联有效 Bot。", Consume: false}, nil
			}
			if !b.AIControlEnabled {
				return skill.ExecuteResponse{Reply: "当前 Bot 未开启 AI 控制功能。", Consume: false}, nil
			}
			msgText := strings.TrimSpace(req.Query)
			if msgText == "" {
				msgText = strings.TrimSpace(req.RawContent)
			}
			if err := s.BotManager.HandleMessage(b, req.User.SenderID, req.MsgType, msgText, req.RequestID, 0); err != nil {
				return skill.ExecuteResponse{}, err
			}
			// ai-control replies asynchronously via its own notification worker
			return skill.ExecuteResponse{Reply: "", Consume: true}, nil
		})

		// Builtin: ai-chat (configured LLM conversation)
		builtins.RegisterFunc("ai-chat", func(ctx context.Context, req skill.ExecuteRequest, _ skill.EffectiveSkill) (skill.ExecuteResponse, error) {
			if s.BotManager == nil || s.BotManager.AISink() == nil {
				return skill.ExecuteResponse{Reply: "AI 对话服务未配置，请先在后台系统设置中配置模型。", Consume: false}, nil
			}
			model := ""
			if req.BotID != "" {
				if b, err := s.Store.GetBot(req.BotID); err == nil && b != nil {
					model = b.AIModel
				}
			}
			prompt := strings.TrimSpace(req.Query)
			if prompt == "" {
				prompt = strings.TrimSpace(req.RawContent)
			}
			reply, _, err := s.BotManager.AISink().CompleteText(ctx, req.BotID, model, req.User.SenderID, prompt, nil)
			if err != nil {
				return skill.ExecuteResponse{}, err
			}
			return skill.ExecuteResponse{Reply: reply, Consume: true}, nil
		})

		aiRouter := skill.NewOpenAIRouter(s.routerConfigSnapshot)
		if s.AIHTTPClient != nil {
			aiRouter.HTTPClient = s.AIHTTPClient
		}
		recorder := func(_ context.Context, sample *skill.RouterSample) {
			if sample == nil || sample.BotID == "" {
				return
			}
			_, err := s.Store.RecordRouterSample(&store.RouterSample{
				BotID:               sample.BotID,
				CustomerID:          sample.CustomerID,
				SenderID:            sample.SenderID,
				RouteSource:         sample.RouteSource,
				UserInput:           sample.UserInput,
				ContextJSON:         sample.ContextJSON,
				AvailableSkillsJSON: sample.AvailableSkillsJSON,
				PredictedAction:     sample.PredictedAction,
				PredictedSkillSlug:  sample.PredictedSkillSlug,
				PredictedQuery:      sample.PredictedQuery,
				PredictedJSON:       sample.PredictedJSON,
				Confidence:          sample.Confidence,
				ModelName:           sample.ModelName,
				LatencyMs:           sample.LatencyMs,
				ExecutionStatus:     sample.ExecutionStatus,
				LabelStatus:         store.RouterLabelUnreviewed,
				CreatedAt:           sample.CreatedAt,
			})
			if err != nil {
				slog.Warn("record router sample failed", "bot", sample.BotID, "err", err)
			}
		}

		s.skillEngineInstance = skill.NewEngine(
			&skillStoreAdapter{store: s.Store},
			builtins,
			skill.WithAIRouter(aiRouter),
			skill.WithSampleRecorder(recorder),
		)
	})
	return s.skillEngineInstance
}

// SetupSkillHub attaches the Skill Hub engine to BotManager's inbound message pipeline.
func (s *Server) SetupSkillHub() {
	if s.BotManager == nil {
		return
	}
	eng := s.skillEngine()
	s.BotManager.SetInboundHandler(func(ctx context.Context, in bot.InboundContext) bool {
		// Group chats bypass private Skill Hub routing for now.
		if in.Message.GroupID != "" || in.Message.Sender == "" {
			return false
		}
		if in.Bot == nil {
			return false
		}

		trace := &store.DebugMessage{Route: "fallback", Status: "skipped", Detail: "没有匹配的处理方式", Replayable: true}
		defer s.recordMessageRoute(in, trace, time.Now())
		// 1. Global system commands (菜单/我的/兑换) always work, even inside captured AI Control chats.
		_, isSystemCmd := eng.Router().MatchSystemCommand(in.Content)

		// 2. If not a global system command, check active AI Control captured chat or /webot command.
		if !isSystemCmd && in.Bot.AIControlEnabled && s.BotManager.ChatRoute(in.Bot.ID, in.Message.Sender, in.Content) {
			trace.Route, trace.Status, trace.Detail = "control", "succeeded", "已转交电脑控制会话"
			if err := s.BotManager.HandleMessage(in.Bot, in.Message.Sender, in.MsgType, in.Content, in.Message.ExternalID, in.SourceMessageDBID); err != nil {
				trace.Status, trace.Detail = "failed", "电脑控制处理失败"
				slog.Error("ai-control handle message failed", "bot", in.Bot.ID, "err", err)
			}
			return true
		}

		// 3. Keep a single owner for each message. Workflows precede simple rules.
		if !isSystemCmd {
			if matched, reason := s.queueMessageWorkflow(in); matched {
				trace.Route, trace.Status, trace.Detail = "workflow", "queued", "命中已发布工作流"
				if reason != "" {
					trace.Status, trace.Detail, trace.Replayable = "failed", reason, false
				}
				return true
			}
			if s.queueMessageRule(in) {
				trace.Route, trace.Status, trace.Detail = "rule", "queued", "命中简单规则"
				return true
			}
		}

		// 4. Route unmatched messages through the unified Skill Engine.
		res, err := eng.HandleMessage(ctx, skill.InboundMessage{
			Bot: skill.BotConfig{
				BotID:         in.Bot.ID,
				OwnerSenderID: extractBotOwnerSenderID(in.Bot),
				MenuHeader:    in.Bot.MenuHeader,
				MenuFooter:    in.Bot.MenuFooter,
				FallbackMode:  normalizeFallbackMode(in.Bot.FallbackMode),
				FallbackReply: in.Bot.FallbackReply,
			},
			SenderID:  in.Message.Sender,
			Content:   in.Content,
			MsgType:   in.MsgType,
			RequestID: in.Message.ExternalID,
		})
		if err != nil {
			trace.Status, trace.Detail = "failed", "技能引擎处理失败"
			slog.Error("skill engine handle failed", "bot", in.Bot.ID, "err", err)
			return false
		}
		switch {
		case isSystemCmd:
			trace.Route, trace.Detail = "system", "系统命令"
		case res.Kind == skill.ResultKindBlocked:
			trace.Route, trace.Detail = "blocked", "访客已被限制"
		case in.MsgType != "text":
			trace.Route, trace.Detail = "media", "非文字消息，不触发工作流"
		case res.SkillSlug != "":
			trace.Route, trace.Detail = "skill", "命中技能 "+res.SkillSlug
		case res.Kind == skill.ResultKindAIChat:
			trace.Route, trace.Detail = "skill", "AI 对话"
		default:
			trace.Detail = "未命中工作流和简单规则，进入默认处理"
		}
		if !res.Handled {
			return false
		}
		if res.Kind == skill.ResultKindError {
			trace.Status, trace.Detail = "failed", "技能执行失败"
		}
		if strings.TrimSpace(res.Reply) == "" {
			return true
		}

		sendCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if in.Instance == nil || in.Instance.Provider == nil {
			trace.Status, trace.Detail = "failed", "机器人未连接"
			slog.Warn("skill reply skipped: bot provider unavailable", "bot", in.Bot.ID)
			return true
		}
		if _, err := in.Instance.Provider.Send(sendCtx, provider.OutboundMessage{
			Recipient: in.Message.Sender,
			Text:      res.Reply,
		}); err != nil {
			trace.Status, trace.Detail = "failed", "技能回复发送失败"
			slog.Error("skill reply send failed", "bot", in.Bot.ID, "kind", res.Kind, "err", err)
			return true
		}

		if trace.Status != "failed" {
			trace.Status = "accepted"
			trace.Detail += "，微信接口已接受回复"
		}
		// Record outbound reply in message history.
		itemList, _ := json.Marshal([]map[string]any{{
			"type":      1,
			"text_item": map[string]string{"text": res.Reply},
		}})
		if _, err := s.Store.SaveMessage(&store.Message{
			BotID:       in.Bot.ID,
			Direction:   "outbound",
			FromUserID:  "bot",
			ToUserID:    in.Message.Sender,
			MessageType: 2,
			ItemList:    itemList,
			CreatedAt:   time.Now().Unix(),
		}); err != nil {
			slog.Warn("save skill outbound message failed", "bot", in.Bot.ID, "err", err)
		}
		return true
	})
}

// buildBotMenuPreview renders the exact WeChat text menu for a bot & simulated role.
func (s *Server) buildBotMenuPreview(ctx context.Context, b *store.Bot, role string) (string, error) {
	adapter := &skillStoreAdapter{store: s.Store}
	skills, err := adapter.ListBotEffectiveSkills(ctx, b.ID)
	if err != nil {
		return "", fmt.Errorf("list bot skills: %w", err)
	}
	isOwner := role == "owner"
	return skill.RenderMenu(skill.BotConfig{
		BotID:         b.ID,
		OwnerSenderID: extractBotOwnerSenderID(b),
		MenuHeader:    b.MenuHeader,
		MenuFooter:    b.MenuFooter,
		FallbackMode:  normalizeFallbackMode(b.FallbackMode),
		FallbackReply: b.FallbackReply,
	}, skills, isOwner), nil
}
