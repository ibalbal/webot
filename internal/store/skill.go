package store

import (
	"encoding/json"
	"errors"
)

var (
	ErrInsufficientPoints = errors.New("insufficient points")
	ErrInvalidCode        = errors.New("invalid redemption code")
	ErrCodeExpired        = errors.New("redemption code expired")
	ErrCodeExhausted      = errors.New("redemption code already used up")
	ErrCodeBotMismatch    = errors.New("redemption code not valid for this bot")
)

// Skill is either a shared builtin or a custom definition scoped to one owner.
type Skill struct {
	ID             string          `json:"id"`
	Slug           string          `json:"slug"`
	Name           string          `json:"name"`
	Category       string          `json:"category"`
	Description    string          `json:"description"`
	UsageHint      string          `json:"usage_hint"`
	Triggers       []string        `json:"triggers"`
	SkillType      string          `json:"skill_type"`
	Config         json.RawMessage `json:"config"`
	AccessLevel    string          `json:"access_level"`
	DailyFreeLimit int             `json:"daily_free_limit"`
	VIPDailyLimit  int             `json:"vip_daily_limit"`
	CostPoints     int             `json:"cost_points"`
	DenyReply      string          `json:"deny_reply"`
	RequireQuery   bool            `json:"require_query"`
	SortOrder      int             `json:"sort_order"`
	Enabled        bool            `json:"enabled"`
	ShowInMenu     bool            `json:"show_in_menu"`
	CreatedAt      int64           `json:"created_at"`
	UpdatedAt      int64           `json:"updated_at"`
}

// BotSkill stores per-bot overrides for a skill. Nil pointer fields inherit from Skill.
type BotSkill struct {
	BotID          string `json:"bot_id"`
	SkillID        string `json:"skill_id"`
	Enabled        *bool  `json:"enabled,omitempty"`
	ShowInMenu     *bool  `json:"show_in_menu,omitempty"`
	SortOrder      *int   `json:"sort_order,omitempty"`
	DailyFreeLimit *int   `json:"daily_free_limit,omitempty"`
	VIPDailyLimit  *int   `json:"vip_daily_limit,omitempty"`
	CostPoints     *int   `json:"cost_points,omitempty"`
	UpdatedAt      int64  `json:"updated_at"`
}

// EffectiveBotSkill is a Skill merged with any per-bot BotSkill overrides.
type EffectiveBotSkill struct {
	Skill
	BotID       string `json:"bot_id"`
	HasOverride bool   `json:"has_override"`
}

// BotCustomer represents an end-user who interacts with a specific bot.
type BotCustomer struct {
	ID           string `json:"id"`
	BotID        string `json:"bot_id"`
	SenderID     string `json:"sender_id"`
	Remark       string `json:"remark"`
	Plan         string `json:"plan"`
	VIPExpiresAt int64  `json:"vip_expires_at"`
	Points       int    `json:"points"`
	Blocked      bool   `json:"blocked"`
	FirstSeenAt  int64  `json:"first_seen_at"`
	LastActiveAt int64  `json:"last_active_at"`
}

// IsVIP reports whether the customer currently has active VIP status.
func (c *BotCustomer) IsVIP(nowUnix int64) bool {
	if c == nil {
		return false
	}
	if c.VIPExpiresAt > 0 {
		return c.VIPExpiresAt > nowUnix
	}
	return c.Plan == "vip"
}

// CustomerPatch specifies partial updates to a BotCustomer.
type CustomerPatch struct {
	Remark       *string `json:"remark,omitempty"`
	Plan         *string `json:"plan,omitempty"`
	VIPExpiresAt *int64  `json:"vip_expires_at,omitempty"`
	Points       *int    `json:"points,omitempty"`
	PointsDelta  *int    `json:"points_delta,omitempty"`
	Blocked      *bool   `json:"blocked,omitempty"`
}

// RedemptionCode grants VIP days or points when redeemed by a customer.
type RedemptionCode struct {
	ID          string `json:"id"`
	BotID       string `json:"bot_id"`
	Code        string `json:"code"`
	RewardType  string `json:"reward_type"`
	RewardValue int    `json:"reward_value"`
	MaxUses     int    `json:"max_uses"`
	UsedCount   int    `json:"used_count"`
	ExpiresAt   int64  `json:"expires_at"`
	Note        string `json:"note"`
	CreatedAt   int64  `json:"created_at"`
}

// RedemptionResult summarizes the reward applied by RedeemCode.
type RedemptionResult struct {
	Code            string `json:"code"`
	RewardType      string `json:"reward_type"`
	RewardValue     int    `json:"reward_value"`
	NewPlan         string `json:"new_plan"`
	NewVIPExpiresAt int64  `json:"new_vip_expires_at"`
	NewPoints       int    `json:"new_points"`
}

// SkillUsageLog records a single skill invocation attempt.
type SkillUsageLog struct {
	ID           int64  `json:"id"`
	BotID        string `json:"bot_id"`
	CustomerID   string `json:"customer_id"`
	SkillID      string `json:"skill_id"`
	SkillSlug    string `json:"skill_slug"`
	TriggerText  string `json:"trigger_text"`
	Status       string `json:"status"`
	BilledType   string `json:"billed_type"`
	CostPoints   int    `json:"cost_points"`
	LatencyMs    int64  `json:"latency_ms"`
	ErrorMessage string `json:"error_message,omitempty"`
	CreatedAt    int64  `json:"created_at"`
}

// OverviewStats aggregates dashboard metrics for a user.
type OverviewStats struct {
	TotalBots        int   `json:"total_bots"`
	OnlineBots       int   `json:"online_bots"`
	TotalSkills      int   `json:"total_skills"`
	EnabledSkills    int   `json:"enabled_skills"`
	TotalCustomers   int   `json:"total_customers"`
	VIPCustomers     int   `json:"vip_customers"`
	TodayCalls       int64 `json:"today_calls"`
	TodayDenied      int64 `json:"today_denied"`
	TodayPointsSpent int64 `json:"today_points_spent"`
	TodayMessages    int64 `json:"today_messages"`
	TotalMessages    int64 `json:"total_messages"`
}

type SkillStore interface {
	// Skills
	CreateSkill(userID string, sk *Skill) (*Skill, error)
	GetSkill(userID, id string) (*Skill, error)
	GetSkillBySlug(userID, slug string) (*Skill, error)
	ListSkills(userID string) ([]Skill, error)
	UpdateSkill(userID string, sk *Skill) error
	DeleteSkill(userID, id string) error
	SeedBuiltinSkills() error

	// BotSkills
	UpsertBotSkill(bs *BotSkill) error
	ListBotSkills(botID string) ([]BotSkill, error)
	ListEffectiveBotSkills(botID string) ([]EffectiveBotSkill, error)

	// Customers
	UpsertCustomer(botID, senderID string) (*BotCustomer, error)
	GetCustomer(id string) (*BotCustomer, error)
	GetCustomerBySender(botID, senderID string) (*BotCustomer, error)
	ListCustomers(userID, botID, query, plan string, limit, offset int) ([]BotCustomer, int, error)
	UpdateCustomer(id string, patch CustomerPatch) error
	DeductCustomerPoints(customerID string, cost int) error
	RefundCustomerPoints(customerID string, amount int) error

	// RedemptionCodes
	CreateRedemptionCodes(userID string, codes []RedemptionCode) ([]RedemptionCode, error)
	ListRedemptionCodes(userID, botID string, limit, offset int) ([]RedemptionCode, int, error)
	DeleteRedemptionCode(userID, id string) error
	RedeemCode(botID, customerID, code string, nowUnix int64) (*RedemptionResult, error)

	// UsageLogs & Stats
	RecordSkillUsage(log *SkillUsageLog) error
	CountCustomerDailyFreeUsage(botID, customerID, skillID string, dayStartUnix int64) (int, error)
	CountCustomerDailyTotalUsage(botID, customerID, skillID string, dayStartUnix int64) (int, error)
	ListSkillUsageLogs(userID, botID, customerID, skillID string, limit int) ([]SkillUsageLog, error)
	GetOverviewStats(userID string, dayStartUnix int64) (*OverviewStats, error)
}
