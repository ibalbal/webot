package skill

import (
	"context"
	"errors"
	"maps"
)

const (
	// ProtocolVersionV1 is the current HTTP Skill execution protocol version.
	ProtocolVersionV1 = "1"

	// Skill types.
	SkillTypeBuiltin  = "builtin"
	SkillTypeHTTP     = "http"
	SkillTypeTemplate = "template"

	// Trigger rule types.
	TriggerSlash  = "slash"
	TriggerExact  = "exact"
	TriggerPrefix = "prefix"
	TriggerRegex  = "regex"

	// Access levels.
	AccessOwner = "owner"
	AccessAll   = "all"
	AccessVIP   = "vip"

	// Bot fallback modes when no system command or skill matches.
	FallbackMenuHint = "menu_hint"
	FallbackAIChat   = "ai_chat"
	FallbackAIRouter = "ai_router"
	FallbackSilent   = "silent"

	// Route sources for observability and training sample attribution.
	RouteSourceFastPath = "fast_path"
	RouteSourceAIRouter = "ai_router"
	RouteSourceFallback = "fallback"

	// RouteDecision actions.
	RouteActionCallSkill   = "call_skill"
	RouteActionShowMenu    = "show_menu"
	RouteActionShowAccount = "show_account"
	RouteActionRedeem      = "redeem"
	RouteActionClarify     = "clarify"
	RouteActionChat        = "chat"

	// RouterSample execution statuses (in addition to UsageStatusOK/NoCharge/Denied/Error).
	SampleStatusChat    = "chat"
	SampleStatusClarify = "clarify"
	SampleStatusSystem  = "system"

	// Customer plans.
	PlanFree = "free"
	PlanVIP  = "vip"

	// Redemption code types.
	CodeTypeVIPDays = "vip_days"
	CodeTypePoints  = "points"

	// Usage billing types.
	BilledOwner  = "owner"
	BilledVIP    = "vip"
	BilledFree   = "free"
	BilledPoints = "points"

	// Usage log statuses.
	UsageStatusOK       = "ok"
	UsageStatusError    = "error"
	UsageStatusNoCharge = "no_charge"
	UsageStatusDenied   = "denied"

	// HandleResult kinds.
	ResultKindSystemMenu    = "system_menu"
	ResultKindSystemAccount = "system_account"
	ResultKindSystemRedeem  = "system_redeem"
	ResultKindSkill         = "skill"
	ResultKindUsageHint     = "usage_hint"
	ResultKindClarify       = "clarify"
	ResultKindAIChat        = "ai_chat"
	ResultKindDenied        = "denied"
	ResultKindBlocked       = "blocked"
	ResultKindFallback      = "fallback"
	ResultKindError         = "error"
	ResultKindSilent        = "silent"
)

// Sentinel errors returned by Repository.RedeemCode so Engine can render
// user-friendly localized messages without leaking storage internals.
var (
	ErrCodeNotFound    = errors.New("redemption code not found")
	ErrCodeExpired     = errors.New("redemption code expired")
	ErrCodeExhausted   = errors.New("redemption code exhausted")
	ErrCodeAlreadyUsed = errors.New("redemption code already used by customer")
	ErrCodeWrongBot    = errors.New("redemption code not valid for this bot")
)

// TriggerRule defines one matching rule for a skill.
type TriggerRule struct {
	Type  string `json:"type"`  // "slash" | "exact" | "prefix" | "regex"
	Value string `json:"value"`
}

// HTTPConfig defines how an HTTP skill invokes an external endpoint.
type HTTPConfig struct {
	URL             string            `json:"url"`
	Secret          string            `json:"secret,omitempty"`
	Headers         map[string]string `json:"headers,omitempty"`
	TimeoutSec      int               `json:"timeout_sec,omitempty"`
	AllowPrivateNet bool              `json:"allow_private_net,omitempty"`
	ExtraConfig     map[string]any    `json:"extra_config,omitempty"`
}

// TemplateConfig defines the static/interpolated reply template for a template skill.
type TemplateConfig struct {
	Body string `json:"body"`
}

// Skill represents a global skill definition in the Skill Hub.
type Skill struct {
	ID             string          `json:"id"`
	Slug           string          `json:"slug"`
	Name           string          `json:"name"`
	Description    string          `json:"description,omitempty"`
	Category       string          `json:"category,omitempty"`
	Type           string          `json:"type"` // "builtin" | "http" | "template"
	Triggers       []TriggerRule   `json:"triggers"`
	UsageHint      string          `json:"usage_hint,omitempty"`
	RequireQuery   *bool           `json:"require_query,omitempty"` // nil defaults to true for prefix HTTP skills
	AccessLevel    string          `json:"access_level"`            // "owner" | "all" | "vip"
	DailyFreeLimit int             `json:"daily_free_limit"`        // 0 = unlimited for free users (when access_level == "all")
	VIPDailyLimit  int             `json:"vip_daily_limit"`         // 0 = unlimited for VIP users
	CostPoints     int             `json:"cost_points"`             // 0 = points pay-per-use disabled
	DenyReply      string          `json:"deny_reply,omitempty"`
	ShowInMenu     bool            `json:"show_in_menu"`
	SortOrder      int             `json:"sort_order"`
	Enabled        bool            `json:"enabled"`
	HTTPConfig     *HTTPConfig     `json:"http_config,omitempty"`
	TemplateConfig *TemplateConfig `json:"template_config,omitempty"`
	ExtraConfig    map[string]any  `json:"extra_config,omitempty"`
	CreatedAt      int64           `json:"created_at,omitempty"`
	UpdatedAt      int64           `json:"updated_at,omitempty"`
}

// BotSkill represents per-bot skill enablement and optional field overrides.
type BotSkill struct {
	BotID          string         `json:"bot_id"`
	SkillID        string         `json:"skill_id"`
	Enabled        bool           `json:"enabled"`
	AccessLevel    *string        `json:"access_level,omitempty"`
	DailyFreeLimit *int           `json:"daily_free_limit,omitempty"`
	VIPDailyLimit  *int           `json:"vip_daily_limit,omitempty"`
	CostPoints     *int           `json:"cost_points,omitempty"`
	ShowInMenu     *bool          `json:"show_in_menu,omitempty"`
	SortOrder      *int           `json:"sort_order,omitempty"`
	DenyReply      *string        `json:"deny_reply,omitempty"`
	ExtraConfig    map[string]any `json:"extra_config,omitempty"`
	CreatedAt      int64          `json:"created_at,omitempty"`
	UpdatedAt      int64          `json:"updated_at,omitempty"`
}

// EffectiveSkill is a global Skill merged with per-bot overrides.
type EffectiveSkill struct {
	Skill
	BotID string `json:"bot_id,omitempty"`
}

// MergeEffectiveSkill combines a global Skill with an optional per-bot BotSkill override.
func MergeEffectiveSkill(base Skill, override *BotSkill) EffectiveSkill {
	eff := EffectiveSkill{
		Skill: base,
	}
	if base.ExtraConfig != nil {
		eff.ExtraConfig = maps.Clone(base.ExtraConfig)
	}
	if override == nil {
		return eff
	}
	eff.BotID = override.BotID
	eff.Enabled = base.Enabled && override.Enabled
	if override.AccessLevel != nil && *override.AccessLevel != "" {
		eff.AccessLevel = *override.AccessLevel
	}
	if override.DailyFreeLimit != nil {
		eff.DailyFreeLimit = *override.DailyFreeLimit
	}
	if override.VIPDailyLimit != nil {
		eff.VIPDailyLimit = *override.VIPDailyLimit
	}
	if override.CostPoints != nil {
		eff.CostPoints = *override.CostPoints
	}
	if override.ShowInMenu != nil {
		eff.ShowInMenu = *override.ShowInMenu
	}
	if override.SortOrder != nil {
		eff.SortOrder = *override.SortOrder
	}
	if override.DenyReply != nil {
		eff.DenyReply = *override.DenyReply
	}
	if len(override.ExtraConfig) > 0 {
		if eff.ExtraConfig == nil {
			eff.ExtraConfig = make(map[string]any, len(override.ExtraConfig))
		}
		maps.Copy(eff.ExtraConfig, override.ExtraConfig)
	}
	return eff
}

// ShouldRequireQuery reports whether an empty query on triggerType should return
// UsageHint immediately without invoking or charging the skill.
func (s EffectiveSkill) ShouldRequireQuery(triggerType string) bool {
	if s.RequireQuery != nil {
		return *s.RequireQuery
	}
	return triggerType == TriggerPrefix && s.Type == SkillTypeHTTP
}

// MergedExtraConfig returns a combined ExtraConfig map where skill/bot-level
// ExtraConfig overrides HTTPConfig.ExtraConfig.
func (s EffectiveSkill) MergedExtraConfig() map[string]any {
	var out map[string]any
	if s.HTTPConfig != nil && len(s.HTTPConfig.ExtraConfig) > 0 {
		out = maps.Clone(s.HTTPConfig.ExtraConfig)
	}
	if len(s.ExtraConfig) > 0 {
		if out == nil {
			out = make(map[string]any, len(s.ExtraConfig))
		}
		maps.Copy(out, s.ExtraConfig)
	}
	return out
}

// Customer represents an end-user interacting with a bot.
type Customer struct {
	ID           string `json:"id"`
	BotID        string `json:"bot_id"`
	SenderID     string `json:"sender_id"`
	Nickname     string `json:"nickname,omitempty"`
	Plan         string `json:"plan"`           // "free" | "vip"
	VIPExpiresAt int64  `json:"vip_expires_at"` // Unix seconds; 0 means permanent when Plan == "vip"
	Points       int    `json:"points"`
	Blocked      bool   `json:"blocked"`
	Note         string `json:"note,omitempty"`
	CreatedAt    int64  `json:"created_at,omitempty"`
	UpdatedAt    int64  `json:"updated_at,omitempty"`
}

// IsVIP reports whether the customer has an active VIP membership at nowUnix.
func (c *Customer) IsVIP(nowUnix int64) bool {
	if c == nil || c.Plan != PlanVIP {
		return false
	}
	return c.VIPExpiresAt == 0 || c.VIPExpiresAt > nowUnix
}

// RedemptionCode represents a redeemable VIP or points voucher.
type RedemptionCode struct {
	Code      string `json:"code"`
	BotID     string `json:"bot_id,omitempty"` // empty = valid across all bots
	Type      string `json:"type"`             // "vip_days" | "points"
	Value     int    `json:"value"`            // number of days or points
	MaxUses   int    `json:"max_uses"`
	UsedCount int    `json:"used_count"`
	ExpiresAt int64  `json:"expires_at,omitempty"` // 0 = never expires
	Note      string `json:"note,omitempty"`
	CreatedAt int64  `json:"created_at,omitempty"`
}

// RedemptionResult describes the outcome of a successful code redemption.
type RedemptionResult struct {
	Code         string `json:"code"`
	Type         string `json:"type"` // "vip_days" | "points"
	Value        int    `json:"value"`
	NewPlan      string `json:"new_plan"`
	VIPExpiresAt int64  `json:"vip_expires_at"`
	NewPoints    int    `json:"new_points"`
}

// UsageLog records a skill invocation attempt and billing result.
type UsageLog struct {
	ID         string `json:"id,omitempty"`
	BotID      string `json:"bot_id"`
	CustomerID string `json:"customer_id"`
	SenderID   string `json:"sender_id"`
	SkillID    string `json:"skill_id"`
	SkillSlug  string `json:"skill_slug"`
	Trigger    string `json:"trigger,omitempty"`
	Query      string `json:"query,omitempty"`
	BilledType string `json:"billed_type"` // "owner" | "vip" | "free" | "points" | ""
	CostPoints int    `json:"cost_points"`
	Status     string `json:"status"` // "ok" | "error" | "no_charge" | "denied"
	ErrorMsg   string `json:"error_msg,omitempty"`
	LatencyMs  int64  `json:"latency_ms"`
	CreatedAt  int64  `json:"created_at"`
}

// ExecuteUser carries caller identity and entitlement snapshot in Protocol v1.
type ExecuteUser struct {
	CustomerID   string `json:"customer_id"`
	SenderID     string `json:"sender_id"`
	IsOwner      bool   `json:"is_owner"`
	Plan         string `json:"plan"`
	IsVIP        bool   `json:"is_vip"`
	Points       int    `json:"points"`
	VIPExpiresAt int64  `json:"vip_expires_at,omitempty"`
}

// ExecuteRequest is the Protocol v1 payload passed to executors (builtin, http, template).
type ExecuteRequest struct {
	ProtocolVersion string         `json:"protocol_version"`
	RequestID       string         `json:"request_id"`
	BotID           string         `json:"bot_id"`
	SkillSlug       string         `json:"skill_slug"`
	Trigger         string         `json:"trigger"`
	Query           string         `json:"query"`
	RawContent      string         `json:"raw_content"`
	MsgType         string         `json:"msg_type"`
	MediaURLs       []string       `json:"media_urls,omitempty"`
	User            ExecuteUser    `json:"user"`
	ExtraConfig     map[string]any `json:"extra_config,omitempty"`
}

// ExecuteResponse is the Protocol v1 result returned by an executor.
type ExecuteResponse struct {
	Reply        string         `json:"reply"`
	Consume      bool           `json:"consume"`
	EnterSession bool           `json:"enter_session,omitempty"`
	ExitSession  bool           `json:"exit_session,omitempty"`
	Metadata     map[string]any `json:"metadata,omitempty"`
}

// Executor runs a single skill invocation.
type Executor interface {
	Execute(ctx context.Context, req ExecuteRequest, skill EffectiveSkill) (ExecuteResponse, error)
}

// ExecutorFunc adapts an ordinary function to the Executor interface.
type ExecutorFunc func(ctx context.Context, req ExecuteRequest, skill EffectiveSkill) (ExecuteResponse, error)

// Execute calls f(ctx, req, skill).
func (f ExecutorFunc) Execute(ctx context.Context, req ExecuteRequest, skill EffectiveSkill) (ExecuteResponse, error) {
	return f(ctx, req, skill)
}

// Repository abstracts all persistence operations needed by the Skill Engine.
// Implementations must ensure DeductCustomerPoints and RedeemCode are atomic.
type Repository interface {
	UpsertCustomer(ctx context.Context, botID, senderID string) (*Customer, error)
	ListBotEffectiveSkills(ctx context.Context, botID string) ([]EffectiveSkill, error)
	// CountCustomerDailyFreeUsage counts successful (status="ok", billed_type="free") usages since dayStartUnix.
	CountCustomerDailyFreeUsage(ctx context.Context, botID, customerID, skillID string, dayStartUnix int64) (int, error)
	// CountCustomerDailyTotalUsage counts successful (status="ok") usages since dayStartUnix.
	CountCustomerDailyTotalUsage(ctx context.Context, botID, customerID, skillID string, dayStartUnix int64) (int, error)
	// DeductCustomerPoints atomically deducts cost if points >= cost, returning true if deducted.
	DeductCustomerPoints(ctx context.Context, customerID string, cost int) (bool, error)
	RefundCustomerPoints(ctx context.Context, customerID string, amount int) error
	RecordUsage(ctx context.Context, log *UsageLog) error
	RedeemCode(ctx context.Context, botID, customerID, code string, nowUnix int64) (*RedemptionResult, error)
}

// BotConfig provides bot-level settings for handling an inbound message.
type BotConfig struct {
	BotID         string `json:"bot_id"`
	OwnerSenderID string `json:"owner_sender_id,omitempty"`
	MenuHeader    string `json:"menu_header,omitempty"`
	MenuFooter    string `json:"menu_footer,omitempty"`
	FallbackMode  string `json:"fallback_mode,omitempty"` // "menu_hint" | "ai_chat" | "ai_router" | "silent"
	FallbackReply string `json:"fallback_reply,omitempty"`
}

// InboundMessage is the input to Engine.HandleMessage.
type InboundMessage struct {
	Bot       BotConfig `json:"bot"`
	SenderID  string    `json:"sender_id"`
	Content   string    `json:"content"`
	MsgType   string    `json:"msg_type,omitempty"`
	MediaURLs []string  `json:"media_urls,omitempty"`
	RequestID string    `json:"request_id,omitempty"`
}

// HandleResult is the outcome of Engine.HandleMessage.
type HandleResult struct {
	Handled      bool           `json:"handled"`
	Reply        string         `json:"reply,omitempty"`
	Kind         string         `json:"kind,omitempty"`
	SkillSlug    string         `json:"skill_slug,omitempty"`
	BilledType   string         `json:"billed_type,omitempty"`
	CostPoints   int            `json:"cost_points,omitempty"`
	Consumed     bool           `json:"consumed,omitempty"`
	EnterSession bool           `json:"enter_session,omitempty"`
	ExitSession  bool           `json:"exit_session,omitempty"`
	Metadata     map[string]any `json:"metadata,omitempty"`
	RouteSource  string         `json:"route_source,omitempty"`
	Confidence   float64        `json:"confidence,omitempty"`
}

// RouterConfig configures the OpenAI-compatible lightweight AI intent router.
type RouterConfig struct {
	Enabled      bool   `json:"enabled"`
	BaseURL      string `json:"base_url"`
	APIKey       string `json:"api_key"`
	Model        string `json:"model"`
	TimeoutMs    int    `json:"timeout_ms"`
	SystemPrompt string `json:"system_prompt,omitempty"`
}

// ChatTurn represents a single conversational turn for short-term slot-filling memory.
type ChatTurn struct {
	Role    string `json:"role"` // "user" | "assistant"
	Content string `json:"content"`
}

// SkillSummary is lightweight tool metadata passed to the AI router and snapshotted in training samples.
type SkillSummary struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Category    string   `json:"category,omitempty"`
	Description string   `json:"description,omitempty"`
	UsageHint   string   `json:"usage_hint,omitempty"`
	AccessLevel string   `json:"access_level,omitempty"`
	Triggers    []string `json:"triggers,omitempty"`
}

// RouteRequest is the input passed to AIRouter.Route.
type RouteRequest struct {
	BotID           string         `json:"bot_id,omitempty"`
	SenderID        string         `json:"sender_id,omitempty"`
	UserInput       string         `json:"user_input"`
	History         []ChatTurn     `json:"history,omitempty"`
	AvailableSkills []SkillSummary `json:"available_skills,omitempty"`
	IsOwner         bool           `json:"is_owner,omitempty"`
	IsVIP           bool           `json:"is_vip,omitempty"`
	Points          int            `json:"points,omitempty"`
	MenuHeader      string         `json:"menu_header,omitempty"`
}

// RouteDecision is the structured intent routing decision produced by AIRouter or fast path.
type RouteDecision struct {
	Action     string  `json:"action"` // "call_skill" | "show_menu" | "show_account" | "redeem" | "clarify" | "chat"
	SkillSlug  string  `json:"skill_slug,omitempty"`
	Query      string  `json:"query,omitempty"`
	Code       string  `json:"code,omitempty"`
	Reply      string  `json:"reply,omitempty"`
	Confidence float64 `json:"confidence,omitempty"`
	Model      string  `json:"model,omitempty"`
	LatencyMs  int64   `json:"latency_ms,omitempty"`
}

// RouterSample captures a single routing event and execution outcome for dataset collection and LoRA fine-tuning.
type RouterSample struct {
	BotID               string  `json:"bot_id"`
	CustomerID          string  `json:"customer_id"`
	SenderID            string  `json:"sender_id"`
	RouteSource         string  `json:"route_source"` // fast_path | ai_router | fallback
	UserInput           string  `json:"user_input"`
	ContextJSON         string  `json:"context_json"`          // JSON of []ChatTurn
	AvailableSkillsJSON string  `json:"available_skills_json"` // JSON of []SkillSummary
	PredictedAction     string  `json:"predicted_action"`
	PredictedSkillSlug  string  `json:"predicted_skill_slug,omitempty"`
	PredictedQuery      string  `json:"predicted_query,omitempty"`
	PredictedJSON       string  `json:"predicted_json"` // canonical JSON decision
	Confidence          float64 `json:"confidence,omitempty"`
	ModelName           string  `json:"model_name,omitempty"`
	LatencyMs           int64   `json:"latency_ms,omitempty"`
	ExecutionStatus     string  `json:"execution_status"` // ok | no_charge | denied | error | chat | clarify | system
	CreatedAt           int64   `json:"created_at"`
}

// AIRouter classifies natural-language user messages into structured RouteDecisions.
type AIRouter interface {
	Route(ctx context.Context, req RouteRequest) (RouteDecision, error)
}

// SampleRecorder persists or records RouterSamples produced during message handling.
type SampleRecorder func(ctx context.Context, sample *RouterSample)

// TestRequest is the input to Engine.TestSkill for live admin testing.
type TestRequest struct {
	BotID      string   `json:"bot_id,omitempty"`
	SenderID   string   `json:"sender_id,omitempty"`
	IsOwner    bool     `json:"is_owner,omitempty"`
	Plan       string   `json:"plan,omitempty"`
	IsVIP      bool     `json:"is_vip,omitempty"`
	Points     int      `json:"points,omitempty"`
	Trigger    string   `json:"trigger,omitempty"`
	Query      string   `json:"query,omitempty"`
	RawContent string   `json:"raw_content,omitempty"`
	MsgType    string   `json:"msg_type,omitempty"`
	MediaURLs  []string `json:"media_urls,omitempty"`
}

// TestResult is the outcome of Engine.TestSkill.
type TestResult struct {
	OK        bool            `json:"ok"`
	Response  ExecuteResponse `json:"response"`
	Error     string          `json:"error,omitempty"`
	LatencyMs int64           `json:"latency_ms"`
}
