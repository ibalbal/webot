package skill

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	DefaultFallbackReply    = "未识别的指令，请发送「菜单」查看全部功能。"
	DefaultBlockedReply     = "抱歉，您的账号已被限制使用，如有疑问请联系管理员。"
	DefaultRedeemUsageReply = "请发送「兑换 卡密」进行兑换，例如：兑换 VIP2026"
	DefaultSkillErrorReply  = "服务暂时不可用，请稍后再试。（本次不扣除次数/积分）"
	DefaultClarifyReply     = "请问您具体想查询或办理什么内容？"

	aiChatBuiltinSlug = "ai-chat"
)

// EngineOption customizes Engine construction.
type EngineOption func(*Engine)

// WithClock overrides the Engine's clock (useful for deterministic tests).
func WithClock(fn func() time.Time) EngineOption {
	return func(e *Engine) {
		if fn != nil {
			e.now = fn
		}
	}
}

// WithLocation sets the timezone used to calculate daily quota boundaries and format timestamps.
func WithLocation(loc *time.Location) EngineOption {
	return func(e *Engine) {
		if loc != nil {
			e.dayLocation = loc
		}
	}
}

// WithHTTPExecutor overrides the default HTTPExecutor.
func WithHTTPExecutor(exec Executor) EngineOption {
	return func(e *Engine) {
		if exec != nil {
			e.httpExec = exec
		}
	}
}

// WithTemplateExecutor overrides the default TemplateExecutor.
func WithTemplateExecutor(exec Executor) EngineOption {
	return func(e *Engine) {
		if exec != nil {
			e.templateExec = exec
			e.customTemplateExec = true
		}
	}
}

// WithAIRouter configures the optional OpenAI-compatible AI intent router.
func WithAIRouter(r AIRouter) EngineOption {
	return func(e *Engine) {
		e.aiRouter = r
	}
}

// WithSampleRecorder configures a callback for capturing routing samples for dataset export.
func WithSampleRecorder(fn SampleRecorder) EngineOption {
	return func(e *Engine) {
		e.sampleRecorder = fn
	}
}

// Engine orchestrates routing, entitlement gating, billing, and execution for the Skill Hub.
type Engine struct {
	repo               Repository
	builtins           *BuiltinRegistry
	httpExec           Executor
	templateExec       Executor
	customTemplateExec bool
	router             *Router
	aiRouter           AIRouter
	sampleRecorder     SampleRecorder
	memory             *ConversationMemory
	now                func() time.Time
	dayLocation        *time.Location
}

// NewEngine constructs a Skill Hub Engine.
func NewEngine(repo Repository, builtins *BuiltinRegistry, opts ...EngineOption) *Engine {
	if builtins == nil {
		builtins = NewBuiltinRegistry()
	}
	e := &Engine{
		repo:        repo,
		builtins:    builtins,
		httpExec:    NewHTTPExecutor(),
		router:      NewRouter(),
		now:         time.Now,
		dayLocation: time.Local,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(e)
		}
	}
	if !e.customTemplateExec {
		e.templateExec = NewTemplateExecutor(e.dayLocation)
	}
	e.memory = NewConversationMemory(defaultMemoryMaxSessions, defaultMemoryMaxTurns, defaultMemoryTTL, e.now)
	return e
}

// Builtins returns the Engine's BuiltinRegistry.
func (e *Engine) Builtins() *BuiltinRegistry {
	return e.builtins
}

// Router returns the Engine's Router.
func (e *Engine) Router() *Router {
	return e.router
}

// HandleMessage processes an inbound message through fast-path system commands & trigger matching,
// optional AI intent routing, access/quota gating, execution, refund-on-no-charge, usage logging,
// short-term memory updates, and training sample recording.
func (e *Engine) HandleMessage(ctx context.Context, msg InboundMessage) (HandleResult, error) {
	if e.repo == nil {
		return HandleResult{}, errors.New("skill engine repository is nil")
	}

	nowTime := e.now().In(e.dayLocation)
	nowUnix := nowTime.Unix()
	dayStartUnix := time.Date(nowTime.Year(), nowTime.Month(), nowTime.Day(), 0, 0, 0, 0, e.dayLocation).Unix()

	customer, err := e.repo.UpsertCustomer(ctx, msg.Bot.BotID, msg.SenderID)
	if err != nil {
		return HandleResult{}, fmt.Errorf("upsert customer: %w", err)
	}
	if customer == nil {
		return HandleResult{}, errors.New("repository returned nil customer")
	}

	isOwner := msg.Bot.OwnerSenderID != "" && msg.SenderID == msg.Bot.OwnerSenderID

	if customer.Blocked && !isOwner {
		return HandleResult{
			Handled: true,
			Kind:    ResultKindBlocked,
			Reply:   DefaultBlockedReply,
		}, nil
	}

	skills, err := e.repo.ListBotEffectiveSkills(ctx, msg.Bot.BotID)
	if err != nil {
		return HandleResult{}, fmt.Errorf("list bot effective skills: %w", err)
	}

	// Snapshot strictly visible skills (never exposing owner-only skills to non-owners).
	visibleSkills := FilterVisibleSkills(skills, isOwner)
	visibleSummaries := SummarizeSkills(visibleSkills)

	memKey := memoryKey(msg.Bot.BotID, msg.SenderID)
	historyBefore := e.memory.Get(memKey)
	userInput := strings.TrimSpace(msg.Content)

	// 1. Fast path: built-in system commands (Menu, Account, Redeem).
	if sysCmd, ok := e.router.MatchSystemCommand(msg.Content); ok {
		res, err := e.handleSystemCommand(ctx, msg, customer, isOwner, sysCmd, skills, nowUnix, dayStartUnix)
		if err != nil {
			return HandleResult{}, err
		}
		res.RouteSource = RouteSourceFastPath
		res.Confidence = 1.0

		decision := systemCommandToDecision(sysCmd)
		e.recordSampleSafe(ctx, buildRouterSample(
			msg.Bot.BotID, customer.ID, msg.SenderID,
			RouteSourceFastPath, userInput, historyBefore, visibleSummaries,
			decision, SampleStatusSystem, nowUnix,
		))
		e.rememberTurn(memKey, userInput, res.Reply)
		return res, nil
	}

	// 2. Fast path: deterministic skill triggers (slash / exact / prefix / regex).
	if match, matched := e.router.MatchSkill(msg.Content, skills); matched {
		res, execStatus, err := e.executeSkill(ctx, msg, customer, isOwner, match, nowUnix, dayStartUnix)
		if err != nil {
			return HandleResult{}, err
		}
		res.RouteSource = RouteSourceFastPath
		res.Confidence = 1.0

		// Never leak owner-only skill metadata into training samples or memory for non-owners.
		if match.Skill.AccessLevel != AccessOwner || isOwner {
			decision := RouteDecision{
				Action:     RouteActionCallSkill,
				SkillSlug:  match.Skill.Slug,
				Query:      match.Query,
				Confidence: 1.0,
			}
			if res.Kind == ResultKindUsageHint {
				decision = RouteDecision{
					Action:     RouteActionClarify,
					SkillSlug:  match.Skill.Slug,
					Reply:      res.Reply,
					Confidence: 1.0,
				}
			}
			e.recordSampleSafe(ctx, buildRouterSample(
				msg.Bot.BotID, customer.ID, msg.SenderID,
				RouteSourceFastPath, userInput, historyBefore, visibleSummaries,
				decision, execStatus, nowUnix,
			))
			e.rememberTurn(memKey, userInput, res.Reply)
		}
		return res, nil
	}

	// 3. Fallback / AI Intent Router when fast path did not match.
	switch msg.Bot.FallbackMode {
	case FallbackSilent:
		return HandleResult{
			Handled:     false,
			Kind:        ResultKindSilent,
			RouteSource: RouteSourceFallback,
		}, nil

	case FallbackAIChat:
		if aiSkill, ok := e.findEnabledAIChatSkill(skills); ok {
			match := MatchResult{
				Skill:       aiSkill,
				TriggerType: "",
				Trigger:     "",
				Query:       userInput,
			}
			res, execStatus, err := e.executeSkill(ctx, msg, customer, isOwner, match, nowUnix, dayStartUnix)
			if err != nil {
				return HandleResult{}, err
			}
			res.RouteSource = RouteSourceFallback
			e.recordSampleSafe(ctx, buildRouterSample(
				msg.Bot.BotID, customer.ID, msg.SenderID,
				RouteSourceFallback, userInput, historyBefore, visibleSummaries,
				RouteDecision{Action: RouteActionCallSkill, SkillSlug: aiSkill.Slug, Query: userInput},
				execStatus, nowUnix,
			))
			e.rememberTurn(memKey, userInput, res.Reply)
			return res, nil
		}

	case FallbackAIRouter:
		if e.aiRouter != nil {
			return e.handleAIRouter(
				ctx, msg, customer, isOwner,
				skills, visibleSkills, visibleSummaries,
				memKey, historyBefore, nowUnix, dayStartUnix,
			)
		}
	}

	return HandleResult{
		Handled:     true,
		Kind:        ResultKindFallback,
		Reply:       fallbackReply(msg.Bot),
		RouteSource: RouteSourceFallback,
	}, nil
}

func (e *Engine) handleAIRouter(
	ctx context.Context,
	msg InboundMessage,
	customer *Customer,
	isOwner bool,
	allSkills []EffectiveSkill,
	visibleSkills []EffectiveSkill,
	visibleSummaries []SkillSummary,
	memKey string,
	historyBefore []ChatTurn,
	nowUnix int64,
	dayStartUnix int64,
) (HandleResult, error) {
	userInput := strings.TrimSpace(msg.Content)
	routeReq := RouteRequest{
		BotID:           msg.Bot.BotID,
		SenderID:        msg.SenderID,
		UserInput:       userInput,
		History:         historyBefore,
		AvailableSkills: visibleSummaries,
		IsOwner:         isOwner,
		IsVIP:           customer.IsVIP(nowUnix),
		Points:          customer.Points,
		MenuHeader:      msg.Bot.MenuHeader,
	}

	decision, err := e.aiRouter.Route(ctx, routeReq)
	if err != nil {
		e.recordSampleSafe(ctx, buildRouterSample(
			msg.Bot.BotID, customer.ID, msg.SenderID,
			RouteSourceFallback, userInput, historyBefore, visibleSummaries,
			RouteDecision{Action: ""}, UsageStatusError, nowUnix,
		))
		return HandleResult{
			Handled:     true,
			Kind:        ResultKindFallback,
			Reply:       fallbackReply(msg.Bot),
			RouteSource: RouteSourceFallback,
		}, nil
	}

	decision.Action = strings.ToLower(strings.TrimSpace(decision.Action))
	decision.SkillSlug = strings.TrimSpace(decision.SkillSlug)
	decision.Query = strings.TrimSpace(decision.Query)
	decision.Code = strings.TrimSpace(decision.Code)
	decision.Reply = strings.TrimSpace(decision.Reply)

	switch decision.Action {
	case RouteActionCallSkill:
		target, ok := findSkillBySlug(visibleSkills, decision.SkillSlug)
		if !ok || !target.Enabled || (target.AccessLevel == AccessOwner && !isOwner) {
			// Reject hallucinated, disabled, or unpermitted (e.g. owner-only) skills cleanly.
			e.recordSampleSafe(ctx, buildRouterSample(
				msg.Bot.BotID, customer.ID, msg.SenderID,
				RouteSourceFallback, userInput, historyBefore, visibleSummaries,
				RouteDecision{
					Action:     "",
					Confidence: decision.Confidence,
					Model:      decision.Model,
					LatencyMs:  decision.LatencyMs,
				}, UsageStatusError, nowUnix,
			))
			return HandleResult{
				Handled:     true,
				Kind:        ResultKindFallback,
				Reply:       fallbackReply(msg.Bot),
				RouteSource: RouteSourceFallback,
			}, nil
		}

		match := MatchResult{
			Skill:       target,
			TriggerType: RouteSourceAIRouter,
			Trigger:     RouteSourceAIRouter,
			Query:       decision.Query,
		}
		res, execStatus, err := e.executeSkill(ctx, msg, customer, isOwner, match, nowUnix, dayStartUnix)
		if err != nil {
			return HandleResult{}, err
		}
		res.RouteSource = RouteSourceAIRouter
		res.Confidence = decision.Confidence

		e.recordSampleSafe(ctx, buildRouterSample(
			msg.Bot.BotID, customer.ID, msg.SenderID,
			RouteSourceAIRouter, userInput, historyBefore, visibleSummaries,
			decision, execStatus, nowUnix,
		))
		e.rememberTurn(memKey, userInput, res.Reply)
		return res, nil

	case RouteActionShowMenu:
		reply := decision.Reply
		if reply == "" {
			reply = RenderMenu(msg.Bot, allSkills, isOwner)
		}
		res := HandleResult{
			Handled:     true,
			Kind:        ResultKindSystemMenu,
			Reply:       reply,
			RouteSource: RouteSourceAIRouter,
			Confidence:  decision.Confidence,
		}
		e.recordSampleSafe(ctx, buildRouterSample(
			msg.Bot.BotID, customer.ID, msg.SenderID,
			RouteSourceAIRouter, userInput, historyBefore, visibleSummaries,
			decision, SampleStatusSystem, nowUnix,
		))
		e.rememberTurn(memKey, userInput, res.Reply)
		return res, nil

	case RouteActionShowAccount:
		res, err := e.handleAccountCommand(ctx, msg.Bot.BotID, customer, isOwner, allSkills, nowUnix, dayStartUnix)
		if err != nil {
			return HandleResult{}, err
		}
		res.RouteSource = RouteSourceAIRouter
		res.Confidence = decision.Confidence
		e.recordSampleSafe(ctx, buildRouterSample(
			msg.Bot.BotID, customer.ID, msg.SenderID,
			RouteSourceAIRouter, userInput, historyBefore, visibleSummaries,
			decision, SampleStatusSystem, nowUnix,
		))
		e.rememberTurn(memKey, userInput, res.Reply)
		return res, nil

	case RouteActionRedeem:
		if decision.Code != "" {
			res, err := e.handleRedeemCommand(ctx, msg.Bot.BotID, customer, decision.Code, nowUnix)
			if err != nil {
				return HandleResult{}, err
			}
			res.RouteSource = RouteSourceAIRouter
			res.Confidence = decision.Confidence
			e.recordSampleSafe(ctx, buildRouterSample(
				msg.Bot.BotID, customer.ID, msg.SenderID,
				RouteSourceAIRouter, userInput, historyBefore, visibleSummaries,
				decision, SampleStatusSystem, nowUnix,
			))
			e.rememberTurn(memKey, userInput, res.Reply)
			return res, nil
		}
		reply := decision.Reply
		if reply == "" {
			reply = DefaultRedeemUsageReply
		}
		res := HandleResult{
			Handled:     true,
			Kind:        ResultKindSystemRedeem,
			Reply:       reply,
			RouteSource: RouteSourceAIRouter,
			Confidence:  decision.Confidence,
		}
		e.recordSampleSafe(ctx, buildRouterSample(
			msg.Bot.BotID, customer.ID, msg.SenderID,
			RouteSourceAIRouter, userInput, historyBefore, visibleSummaries,
			decision, SampleStatusClarify, nowUnix,
		))
		e.rememberTurn(memKey, userInput, res.Reply)
		return res, nil

	case RouteActionClarify:
		safeSlug := ""
		reply := decision.Reply
		if decision.SkillSlug != "" {
			if target, ok := findSkillBySlug(visibleSkills, decision.SkillSlug); ok {
				safeSlug = target.Slug
				if reply == "" {
					reply = strings.TrimSpace(target.UsageHint)
				}
			} else if ownerTarget, exists := findSkillBySlug(allSkills, decision.SkillSlug); exists && ownerTarget.AccessLevel == AccessOwner && !isOwner {
				// Never leak owner-only skill via clarify for non-owners.
				e.recordSampleSafe(ctx, buildRouterSample(
					msg.Bot.BotID, customer.ID, msg.SenderID,
					RouteSourceFallback, userInput, historyBefore, visibleSummaries,
					RouteDecision{
						Action:     "",
						Confidence: decision.Confidence,
						Model:      decision.Model,
						LatencyMs:  decision.LatencyMs,
					}, UsageStatusError, nowUnix,
				))
				return HandleResult{
					Handled:     true,
					Kind:        ResultKindFallback,
					Reply:       fallbackReply(msg.Bot),
					RouteSource: RouteSourceFallback,
				}, nil
			}
		}
		if reply == "" {
			reply = DefaultClarifyReply
		}
		decision.SkillSlug = safeSlug
		decision.Reply = reply
		res := HandleResult{
			Handled:     true,
			Kind:        ResultKindClarify,
			SkillSlug:   safeSlug,
			Reply:       reply,
			RouteSource: RouteSourceAIRouter,
			Confidence:  decision.Confidence,
		}
		e.recordSampleSafe(ctx, buildRouterSample(
			msg.Bot.BotID, customer.ID, msg.SenderID,
			RouteSourceAIRouter, userInput, historyBefore, visibleSummaries,
			decision, SampleStatusClarify, nowUnix,
		))
		e.rememberTurn(memKey, userInput, res.Reply)
		return res, nil

	case RouteActionChat:
		reply := decision.Reply
		if reply == "" {
			reply = fallbackReply(msg.Bot)
		}
		decision.Reply = reply
		res := HandleResult{
			Handled:     true,
			Kind:        ResultKindAIChat,
			Reply:       reply,
			RouteSource: RouteSourceAIRouter,
			Confidence:  decision.Confidence,
		}
		e.recordSampleSafe(ctx, buildRouterSample(
			msg.Bot.BotID, customer.ID, msg.SenderID,
			RouteSourceAIRouter, userInput, historyBefore, visibleSummaries,
			decision, SampleStatusChat, nowUnix,
		))
		e.rememberTurn(memKey, userInput, res.Reply)
		return res, nil

	default:
		e.recordSampleSafe(ctx, buildRouterSample(
			msg.Bot.BotID, customer.ID, msg.SenderID,
			RouteSourceFallback, userInput, historyBefore, visibleSummaries,
			RouteDecision{
				Action:     "",
				Confidence: decision.Confidence,
				Model:      decision.Model,
				LatencyMs:  decision.LatencyMs,
			}, UsageStatusError, nowUnix,
		))
		return HandleResult{
			Handled:     true,
			Kind:        ResultKindFallback,
			Reply:       fallbackReply(msg.Bot),
			RouteSource: RouteSourceFallback,
		}, nil
	}
}

func (e *Engine) executeSkill(
	ctx context.Context,
	msg InboundMessage,
	customer *Customer,
	isOwner bool,
	match MatchResult,
	nowUnix int64,
	dayStartUnix int64,
) (HandleResult, string, error) {
	// 1. Enforce owner-only visibility before UsageHint so private owner skills are never leaked.
	accessLevel := match.Skill.AccessLevel
	if accessLevel == "" {
		accessLevel = AccessAll
	}
	if accessLevel == AccessOwner && !isOwner {
		e.recordUsageBestEffort(ctx, &UsageLog{
			BotID:      msg.Bot.BotID,
			CustomerID: customer.ID,
			SenderID:   msg.SenderID,
			SkillID:    match.Skill.ID,
			SkillSlug:  match.Skill.Slug,
			Trigger:    match.Trigger,
			Query:      match.Query,
			Status:     UsageStatusDenied,
			ErrorMsg:   "owner_only",
			CreatedAt:  nowUnix,
		})
		return HandleResult{
			Handled: true,
			Kind:    ResultKindDenied,
			Reply:   fallbackReply(msg.Bot),
		}, UsageStatusDenied, nil
	}

	// 2. Empty query on a query-requiring skill returns UsageHint/Clarify immediately WITHOUT charging.
	if strings.TrimSpace(match.Query) == "" && strings.TrimSpace(match.Skill.UsageHint) != "" {
		if match.TriggerType == TriggerPrefix && match.Skill.ShouldRequireQuery(match.TriggerType) {
			return HandleResult{
				Handled:   true,
				Kind:      ResultKindUsageHint,
				SkillSlug: match.Skill.Slug,
				Reply:     match.Skill.UsageHint,
				Consumed:  false,
			}, SampleStatusClarify, nil
		}
		if match.TriggerType == RouteSourceAIRouter && skillRequiresQueryForAIRoute(match.Skill) {
			return HandleResult{
				Handled:   true,
				Kind:      ResultKindClarify,
				SkillSlug: match.Skill.Slug,
				Reply:     match.Skill.UsageHint,
				Consumed:  false,
			}, SampleStatusClarify, nil
		}
	}

	// 3. Access & Quota Gate.
	isVIP := customer.IsVIP(nowUnix)
	billedType, pointsDeducted, denyMsg, err := e.gateEntitlement(ctx, msg.Bot.BotID, customer, isOwner, isVIP, match.Skill, dayStartUnix)
	if err != nil {
		return HandleResult{}, UsageStatusError, err
	}
	if denyMsg != "" {
		e.recordUsageBestEffort(ctx, &UsageLog{
			BotID:      msg.Bot.BotID,
			CustomerID: customer.ID,
			SenderID:   msg.SenderID,
			SkillID:    match.Skill.ID,
			SkillSlug:  match.Skill.Slug,
			Trigger:    match.Trigger,
			Query:      match.Query,
			Status:     UsageStatusDenied,
			ErrorMsg:   "entitlement_denied",
			CreatedAt:  nowUnix,
		})
		return HandleResult{
			Handled:   true,
			Kind:      ResultKindDenied,
			SkillSlug: match.Skill.Slug,
			Reply:     denyMsg,
			Consumed:  false,
		}, UsageStatusDenied, nil
	}

	// 4. Resolve executor and invoke.
	executor, err := e.resolveExecutor(match.Skill)
	if err != nil {
		if pointsDeducted > 0 {
			_ = e.repo.RefundCustomerPoints(context.WithoutCancel(ctx), customer.ID, pointsDeducted)
		}
		e.recordUsageBestEffort(ctx, &UsageLog{
			BotID:      msg.Bot.BotID,
			CustomerID: customer.ID,
			SenderID:   msg.SenderID,
			SkillID:    match.Skill.ID,
			SkillSlug:  match.Skill.Slug,
			Trigger:    match.Trigger,
			Query:      match.Query,
			BilledType: billedType,
			CostPoints: 0,
			Status:     UsageStatusError,
			ErrorMsg:   err.Error(),
			CreatedAt:  nowUnix,
		})
		return HandleResult{
			Handled:   true,
			Kind:      ResultKindError,
			SkillSlug: match.Skill.Slug,
			Reply:     DefaultSkillErrorReply,
			Consumed:  false,
		}, UsageStatusError, nil
	}

	reqID := strings.TrimSpace(msg.RequestID)
	if reqID == "" {
		reqID = uuid.NewString()
	}
	msgType := strings.TrimSpace(msg.MsgType)
	if msgType == "" {
		msgType = "text"
	}
	plan := customer.Plan
	if plan == "" {
		plan = PlanFree
	}

	execReq := ExecuteRequest{
		ProtocolVersion: ProtocolVersionV1,
		RequestID:       reqID,
		BotID:           msg.Bot.BotID,
		SkillSlug:       match.Skill.Slug,
		Trigger:         match.Trigger,
		Query:           match.Query,
		RawContent:      msg.Content,
		MsgType:         msgType,
		MediaURLs:       msg.MediaURLs,
		User: ExecuteUser{
			CustomerID:   customer.ID,
			SenderID:     customer.SenderID,
			IsOwner:      isOwner,
			Plan:         plan,
			IsVIP:        isVIP,
			Points:       customer.Points,
			VIPExpiresAt: customer.VIPExpiresAt,
		},
		ExtraConfig: match.Skill.MergedExtraConfig(),
	}

	start := time.Now()
	resp, execErr := executor.Execute(ctx, execReq, match.Skill)
	latencyMs := time.Since(start).Milliseconds()

	if execErr != nil {
		if pointsDeducted > 0 {
			_ = e.repo.RefundCustomerPoints(context.WithoutCancel(ctx), customer.ID, pointsDeducted)
		}
		e.recordUsageBestEffort(ctx, &UsageLog{
			BotID:      msg.Bot.BotID,
			CustomerID: customer.ID,
			SenderID:   msg.SenderID,
			SkillID:    match.Skill.ID,
			SkillSlug:  match.Skill.Slug,
			Trigger:    match.Trigger,
			Query:      match.Query,
			BilledType: billedType,
			CostPoints: 0,
			Status:     UsageStatusError,
			ErrorMsg:   execErr.Error(),
			LatencyMs:  latencyMs,
			CreatedAt:  nowUnix,
		})
		return HandleResult{
			Handled:   true,
			Kind:      ResultKindError,
			SkillSlug: match.Skill.Slug,
			Reply:     DefaultSkillErrorReply,
			Consumed:  false,
		}, UsageStatusError, nil
	}

	if !resp.Consume {
		if pointsDeducted > 0 {
			_ = e.repo.RefundCustomerPoints(context.WithoutCancel(ctx), customer.ID, pointsDeducted)
		}
		e.recordUsageBestEffort(ctx, &UsageLog{
			BotID:      msg.Bot.BotID,
			CustomerID: customer.ID,
			SenderID:   msg.SenderID,
			SkillID:    match.Skill.ID,
			SkillSlug:  match.Skill.Slug,
			Trigger:    match.Trigger,
			Query:      match.Query,
			BilledType: billedType,
			CostPoints: 0,
			Status:     UsageStatusNoCharge,
			LatencyMs:  latencyMs,
			CreatedAt:  nowUnix,
		})
		return HandleResult{
			Handled:      true,
			Kind:         ResultKindSkill,
			SkillSlug:    match.Skill.Slug,
			Reply:        resp.Reply,
			BilledType:   billedType,
			CostPoints:   0,
			Consumed:     false,
			EnterSession: resp.EnterSession,
			ExitSession:  resp.ExitSession,
			Metadata:     resp.Metadata,
		}, UsageStatusNoCharge, nil
	}

	e.recordUsageBestEffort(ctx, &UsageLog{
		BotID:      msg.Bot.BotID,
		CustomerID: customer.ID,
		SenderID:   msg.SenderID,
		SkillID:    match.Skill.ID,
		SkillSlug:  match.Skill.Slug,
		Trigger:    match.Trigger,
		Query:      match.Query,
		BilledType: billedType,
		CostPoints: pointsDeducted,
		Status:     UsageStatusOK,
		LatencyMs:  latencyMs,
		CreatedAt:  nowUnix,
	})

	return HandleResult{
		Handled:      true,
		Kind:         ResultKindSkill,
		SkillSlug:    match.Skill.Slug,
		Reply:        resp.Reply,
		BilledType:   billedType,
		CostPoints:   pointsDeducted,
		Consumed:     true,
		EnterSession: resp.EnterSession,
		ExitSession:  resp.ExitSession,
		Metadata:     resp.Metadata,
	}, UsageStatusOK, nil
}

// SimulateRoute executes read-only intent routing (fast path first, then AI router)
// for the admin UI live natural-language simulator without mutating state or logs.
func (e *Engine) SimulateRoute(
	ctx context.Context,
	botCfg BotConfig,
	skills []EffectiveSkill,
	user ExecuteUser,
	input string,
) (RouteDecision, string, error) {
	isOwner := user.IsOwner || (botCfg.OwnerSenderID != "" && user.SenderID != "" && user.SenderID == botCfg.OwnerSenderID)
	isVIP := user.IsVIP || user.Plan == PlanVIP

	visibleSkills := FilterVisibleSkills(skills, isOwner)
	visibleSummaries := SummarizeSkills(visibleSkills)

	// 1. Fast path: system commands.
	if sysCmd, ok := e.router.MatchSystemCommand(input); ok {
		return systemCommandToDecision(sysCmd), RouteSourceFastPath, nil
	}

	// 2. Fast path: deterministic skill triggers (strictly on visible skills).
	if match, ok := e.router.MatchSkill(input, visibleSkills); ok {
		if match.TriggerType == TriggerPrefix &&
			strings.TrimSpace(match.Query) == "" &&
			strings.TrimSpace(match.Skill.UsageHint) != "" &&
			match.Skill.ShouldRequireQuery(match.TriggerType) {
			return RouteDecision{
				Action:     RouteActionClarify,
				SkillSlug:  match.Skill.Slug,
				Reply:      match.Skill.UsageHint,
				Confidence: 1.0,
			}, RouteSourceFastPath, nil
		}
		return RouteDecision{
			Action:     RouteActionCallSkill,
			SkillSlug:  match.Skill.Slug,
			Query:      match.Query,
			Confidence: 1.0,
		}, RouteSourceFastPath, nil
	}

	// 3. AI router.
	if e.aiRouter == nil {
		return RouteDecision{}, RouteSourceFallback, errors.New("ai router is not configured")
	}

	req := RouteRequest{
		BotID:           botCfg.BotID,
		SenderID:        user.SenderID,
		UserInput:       strings.TrimSpace(input),
		AvailableSkills: visibleSummaries,
		IsOwner:         isOwner,
		IsVIP:           isVIP,
		Points:          user.Points,
		MenuHeader:      botCfg.MenuHeader,
	}

	decision, err := e.aiRouter.Route(ctx, req)
	if err != nil {
		return RouteDecision{}, RouteSourceFallback, err
	}

	if decision.Action == RouteActionCallSkill {
		if _, ok := findSkillBySlug(visibleSkills, decision.SkillSlug); !ok {
			return RouteDecision{}, RouteSourceFallback, fmt.Errorf("routed skill %q is not visible for this user", decision.SkillSlug)
		}
	}

	return decision, RouteSourceAIRouter, nil
}

// TestSkill invokes a skill executor directly for admin live simulation without
// mutating customer records, points, or usage logs.
func (e *Engine) TestSkill(ctx context.Context, skill Skill, req TestRequest) TestResult {
	eff := EffectiveSkill{
		Skill: skill,
		BotID: req.BotID,
	}

	executor, err := e.resolveExecutor(eff)
	if err != nil {
		return TestResult{
			OK:    false,
			Error: err.Error(),
		}
	}

	trigger := req.Trigger
	query := req.Query
	rawContent := req.RawContent

	if rawContent != "" && trigger == "" && query == "" {
		probe := eff
		probe.Enabled = true
		if m, ok := e.router.MatchSkill(rawContent, []EffectiveSkill{probe}); ok {
			trigger = m.Trigger
			query = m.Query
		} else {
			query = strings.TrimSpace(rawContent)
		}
	}
	if rawContent == "" {
		rawContent = strings.TrimSpace(strings.TrimSpace(trigger) + " " + strings.TrimSpace(query))
	}

	senderID := strings.TrimSpace(req.SenderID)
	if senderID == "" {
		senderID = "test-user"
	}
	plan := strings.TrimSpace(req.Plan)
	if plan == "" {
		if req.IsVIP {
			plan = PlanVIP
		} else {
			plan = PlanFree
		}
	}
	isVIP := req.IsVIP || plan == PlanVIP
	msgType := strings.TrimSpace(req.MsgType)
	if msgType == "" {
		msgType = "text"
	}

	execReq := ExecuteRequest{
		ProtocolVersion: ProtocolVersionV1,
		RequestID:       uuid.NewString(),
		BotID:           req.BotID,
		SkillSlug:       skill.Slug,
		Trigger:         trigger,
		Query:           query,
		RawContent:      rawContent,
		MsgType:         msgType,
		MediaURLs:       req.MediaURLs,
		User: ExecuteUser{
			CustomerID: "test-customer",
			SenderID:   senderID,
			IsOwner:    req.IsOwner,
			Plan:       plan,
			IsVIP:      isVIP,
			Points:     req.Points,
		},
		ExtraConfig: eff.MergedExtraConfig(),
	}

	start := time.Now()
	resp, execErr := executor.Execute(ctx, execReq, eff)
	latencyMs := time.Since(start).Milliseconds()

	if execErr != nil {
		return TestResult{
			OK:        false,
			Error:     execErr.Error(),
			LatencyMs: latencyMs,
		}
	}
	return TestResult{
		OK:        true,
		Response:  resp,
		LatencyMs: latencyMs,
	}
}

func (e *Engine) handleSystemCommand(
	ctx context.Context,
	msg InboundMessage,
	customer *Customer,
	isOwner bool,
	cmd SystemCommand,
	skills []EffectiveSkill,
	nowUnix int64,
	dayStartUnix int64,
) (HandleResult, error) {
	switch cmd.Type {
	case SystemCmdMenu:
		return HandleResult{
			Handled: true,
			Kind:    ResultKindSystemMenu,
			Reply:   RenderMenu(msg.Bot, skills, isOwner),
		}, nil

	case SystemCmdAccount:
		return e.handleAccountCommand(ctx, msg.Bot.BotID, customer, isOwner, skills, nowUnix, dayStartUnix)

	case SystemCmdRedeem:
		return e.handleRedeemCommand(ctx, msg.Bot.BotID, customer, cmd.Arg, nowUnix)

	default:
		return HandleResult{Handled: false}, nil
	}
}

func (e *Engine) handleAccountCommand(
	ctx context.Context,
	botID string,
	customer *Customer,
	isOwner bool,
	skills []EffectiveSkill,
	nowUnix int64,
	dayStartUnix int64,
) (HandleResult, error) {
	var quotas []SkillQuotaSummary
	if !isOwner && !customer.IsVIP(nowUnix) {
		var quotaSkills []EffectiveSkill
		for _, s := range skills {
			if !s.Enabled || !s.ShowInMenu {
				continue
			}
			if (s.AccessLevel == "" || s.AccessLevel == AccessAll) && s.DailyFreeLimit > 0 {
				quotaSkills = append(quotaSkills, s)
			}
		}
		sort.Slice(quotaSkills, func(i, j int) bool {
			if quotaSkills[i].SortOrder != quotaSkills[j].SortOrder {
				return quotaSkills[i].SortOrder < quotaSkills[j].SortOrder
			}
			return quotaSkills[i].Name < quotaSkills[j].Name
		})
		for _, s := range quotaSkills {
			used, err := e.repo.CountCustomerDailyFreeUsage(ctx, botID, customer.ID, s.ID, dayStartUnix)
			if err != nil {
				return HandleResult{}, fmt.Errorf("count daily free usage: %w", err)
			}
			name := strings.TrimSpace(s.Name)
			if name == "" {
				name = s.Slug
			}
			quotas = append(quotas, SkillQuotaSummary{
				SkillName:      name,
				DailyFreeLimit: s.DailyFreeLimit,
				UsedToday:      used,
			})
		}
	}
	return HandleResult{
		Handled: true,
		Kind:    ResultKindSystemAccount,
		Reply:   RenderAccountStatus(customer, isOwner, nowUnix, e.dayLocation, quotas),
	}, nil
}

func (e *Engine) handleRedeemCommand(
	ctx context.Context,
	botID string,
	customer *Customer,
	rawCode string,
	nowUnix int64,
) (HandleResult, error) {
	code := strings.TrimSpace(rawCode)
	if code == "" {
		return HandleResult{
			Handled: true,
			Kind:    ResultKindSystemRedeem,
			Reply:   DefaultRedeemUsageReply,
		}, nil
	}
	res, err := e.repo.RedeemCode(ctx, botID, customer.ID, code, nowUnix)
	if err != nil {
		return HandleResult{
			Handled: true,
			Kind:    ResultKindSystemRedeem,
			Reply:   formatRedeemError(err),
		}, nil
	}
	return HandleResult{
		Handled: true,
		Kind:    ResultKindSystemRedeem,
		Reply:   RenderRedeemResult(res, e.dayLocation),
	}, nil
}

func (e *Engine) gateEntitlement(
	ctx context.Context,
	botID string,
	customer *Customer,
	isOwner bool,
	isVIP bool,
	skill EffectiveSkill,
	dayStartUnix int64,
) (billedType string, pointsDeducted int, denyReply string, err error) {
	if isOwner {
		return BilledOwner, 0, "", nil
	}

	accessLevel := skill.AccessLevel
	if accessLevel == "" {
		accessLevel = AccessAll
	}

	if accessLevel == AccessVIP {
		if isVIP {
			if skill.VIPDailyLimit > 0 {
				used, err := e.repo.CountCustomerDailyTotalUsage(ctx, botID, customer.ID, skill.ID, dayStartUnix)
				if err != nil {
					return "", 0, "", fmt.Errorf("count daily vip usage: %w", err)
				}
				if used >= skill.VIPDailyLimit {
					return "", 0, pickDenyReply(skill.DenyReply, fmt.Sprintf("您今日该功能的 VIP 额度已用完（每日限 %d 次），请明天再试。", skill.VIPDailyLimit)), nil
				}
			}
			return BilledVIP, 0, "", nil
		}

		// Non-VIP accessing a VIP skill: allow pay-per-use with points if configured and sufficient.
		if skill.CostPoints > 0 && customer.Points >= skill.CostPoints {
			ok, err := e.repo.DeductCustomerPoints(ctx, customer.ID, skill.CostPoints)
			if err != nil {
				return "", 0, "", fmt.Errorf("deduct customer points: %w", err)
			}
			if ok {
				customer.Points -= skill.CostPoints
				return BilledPoints, skill.CostPoints, "", nil
			}
		}

		if skill.CostPoints > 0 {
			return "", 0, pickDenyReply(skill.DenyReply, fmt.Sprintf("该功能仅限 VIP 会员使用（或消耗 %d 积分/次，当前余额 %d 积分）。发送「兑换 卡密」可开通会员或充值积分。", skill.CostPoints, customer.Points)), nil
		}
		return "", 0, pickDenyReply(skill.DenyReply, "该功能仅限 VIP 会员使用，发送「兑换 卡密」可开通 VIP 会员。"), nil
	}

	// AccessAll
	if isVIP {
		if skill.VIPDailyLimit > 0 {
			used, err := e.repo.CountCustomerDailyTotalUsage(ctx, botID, customer.ID, skill.ID, dayStartUnix)
			if err != nil {
				return "", 0, "", fmt.Errorf("count daily vip usage: %w", err)
			}
			if used >= skill.VIPDailyLimit {
				return "", 0, pickDenyReply(skill.DenyReply, fmt.Sprintf("您今日该功能的 VIP 额度已用完（每日限 %d 次），请明天再试。", skill.VIPDailyLimit)), nil
			}
		}
		return BilledVIP, 0, "", nil
	}

	// Free user on AccessAll skill.
	if skill.DailyFreeLimit <= 0 {
		return BilledFree, 0, "", nil
	}

	usedFree, err := e.repo.CountCustomerDailyFreeUsage(ctx, botID, customer.ID, skill.ID, dayStartUnix)
	if err != nil {
		return "", 0, "", fmt.Errorf("count daily free usage: %w", err)
	}
	if usedFree < skill.DailyFreeLimit {
		return BilledFree, 0, "", nil
	}

	if skill.CostPoints > 0 {
		ok, err := e.repo.DeductCustomerPoints(ctx, customer.ID, skill.CostPoints)
		if err != nil {
			return "", 0, "", fmt.Errorf("deduct customer points: %w", err)
		}
		if ok {
			customer.Points -= skill.CostPoints
			return BilledPoints, skill.CostPoints, "", nil
		}
		return "", 0, pickDenyReply(skill.DenyReply, fmt.Sprintf("今日免费次数已用完（每日限 %d 次），积分不足（每次需 %d 积分，当前余额 %d 积分）。发送「兑换 卡密」可开通 VIP 或充值积分。", skill.DailyFreeLimit, skill.CostPoints, customer.Points)), nil
	}

	return "", 0, pickDenyReply(skill.DenyReply, fmt.Sprintf("今日免费次数已用完（每日限 %d 次），发送「兑换 卡密」可开通 VIP 会员享更多额度。", skill.DailyFreeLimit)), nil
}

func (e *Engine) resolveExecutor(skill EffectiveSkill) (Executor, error) {
	switch skill.Type {
	case SkillTypeBuiltin:
		exec, ok := e.builtins.Get(skill.Slug)
		if !ok {
			return nil, fmt.Errorf("builtin skill %q is not registered", skill.Slug)
		}
		return exec, nil
	case SkillTypeHTTP:
		return e.httpExec, nil
	case SkillTypeTemplate:
		return e.templateExec, nil
	default:
		return nil, fmt.Errorf("unsupported skill type %q", skill.Type)
	}
}

func (e *Engine) findEnabledAIChatSkill(skills []EffectiveSkill) (EffectiveSkill, bool) {
	if _, registered := e.builtins.Get(aiChatBuiltinSlug); !registered {
		return EffectiveSkill{}, false
	}
	for _, s := range skills {
		if s.Enabled && s.Type == SkillTypeBuiltin && s.Slug == aiChatBuiltinSlug {
			return s, true
		}
	}
	return EffectiveSkill{}, false
}

func (e *Engine) recordUsageBestEffort(ctx context.Context, log *UsageLog) {
	if log == nil || e.repo == nil {
		return
	}
	_ = e.repo.RecordUsage(context.WithoutCancel(ctx), log)
}

func fallbackReply(bot BotConfig) string {
	if r := strings.TrimSpace(bot.FallbackReply); r != "" {
		return r
	}
	return DefaultFallbackReply
}

func pickDenyReply(custom, fallback string) string {
	if c := strings.TrimSpace(custom); c != "" {
		return c
	}
	return fallback
}

func formatRedeemError(err error) string {
	switch {
	case errors.Is(err, ErrCodeNotFound):
		return "❌ 卡密无效，请核对后重新发送。"
	case errors.Is(err, ErrCodeExpired):
		return "❌ 该卡密已过期。"
	case errors.Is(err, ErrCodeExhausted):
		return "❌ 该卡密已被兑换完。"
	case errors.Is(err, ErrCodeAlreadyUsed):
		return "❌ 您已使用过该卡密，无法重复兑换。"
	case errors.Is(err, ErrCodeWrongBot):
		return "❌ 该卡密不适用于当前机器人。"
	default:
		return "❌ 兑换失败，请稍后重试。"
	}
}

func (e *Engine) recordSampleSafe(ctx context.Context, sample *RouterSample) {
	if e.sampleRecorder == nil || sample == nil {
		return
	}
	defer func() {
		_ = recover()
	}()
	e.sampleRecorder(context.WithoutCancel(ctx), sample)
}

func (e *Engine) rememberTurn(memKey, userInput, assistantReply string) {
	if e.memory == nil {
		return
	}
	e.memory.Append(
		memKey,
		ChatTurn{Role: "user", Content: userInput},
		ChatTurn{Role: "assistant", Content: assistantReply},
	)
}

func buildRouterSample(
	botID, customerID, senderID string,
	routeSource, userInput string,
	history []ChatTurn,
	visibleSummaries []SkillSummary,
	decision RouteDecision,
	execStatus string,
	createdAt int64,
) *RouterSample {
	if history == nil {
		history = []ChatTurn{}
	}
	if visibleSummaries == nil {
		visibleSummaries = []SkillSummary{}
	}
	ctxBytes, err := json.Marshal(history)
	if err != nil {
		ctxBytes = []byte("[]")
	}
	skillsBytes, err := json.Marshal(visibleSummaries)
	if err != nil {
		skillsBytes = []byte("[]")
	}
	return &RouterSample{
		BotID:               botID,
		CustomerID:          customerID,
		SenderID:            senderID,
		RouteSource:         routeSource,
		UserInput:           userInput,
		ContextJSON:         string(ctxBytes),
		AvailableSkillsJSON: string(skillsBytes),
		PredictedAction:     decision.Action,
		PredictedSkillSlug:  decision.SkillSlug,
		PredictedQuery:      decision.Query,
		PredictedJSON:       CanonicalDecisionJSON(decision),
		Confidence:          decision.Confidence,
		ModelName:           decision.Model,
		LatencyMs:           decision.LatencyMs,
		ExecutionStatus:     execStatus,
		CreatedAt:           createdAt,
	}
}

func systemCommandToDecision(cmd SystemCommand) RouteDecision {
	switch cmd.Type {
	case SystemCmdMenu:
		return RouteDecision{
			Action:     RouteActionShowMenu,
			Confidence: 1.0,
		}
	case SystemCmdAccount:
		return RouteDecision{
			Action:     RouteActionShowAccount,
			Confidence: 1.0,
		}
	case SystemCmdRedeem:
		return RouteDecision{
			Action:     RouteActionRedeem,
			Code:       strings.TrimSpace(cmd.Arg),
			Confidence: 1.0,
		}
	default:
		return RouteDecision{}
	}
}

func findSkillBySlug(skills []EffectiveSkill, slug string) (EffectiveSkill, bool) {
	if slug == "" {
		return EffectiveSkill{}, false
	}
	for _, s := range skills {
		if s.Slug == slug {
			return s, true
		}
	}
	return EffectiveSkill{}, false
}

func skillRequiresQueryForAIRoute(s EffectiveSkill) bool {
	if s.RequireQuery != nil {
		return *s.RequireQuery
	}
	if s.Type != SkillTypeHTTP {
		return false
	}
	for _, tr := range s.Triggers {
		if tr.Type == TriggerPrefix {
			return true
		}
	}
	return false
}
