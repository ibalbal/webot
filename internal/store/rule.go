package store

import "errors"

const RuleScopePrefix = "rule:"

var ErrRuleConflict = errors.New("automation rule changed")

type RuleAction struct {
	Target   string `json:"target"` // reply, owner, none
	Template string `json:"template"`
}

type RuleConfig struct {
	Name     string     `json:"name"`
	Priority int        `json:"priority"`
	Match    string     `json:"match"` // exact, prefix, contains
	Keyword  string     `json:"keyword"`
	URL      string     `json:"url"` // optional public HTTPS POST
	Field    string     `json:"field"`
	Operator string     `json:"operator"` // success, eq, neq, contains, gt, lt, exists
	Value    string     `json:"value"`
	Then     RuleAction `json:"then"`
	Else     RuleAction `json:"else"`
	OnError  RuleAction `json:"on_error"`
}

type Rule struct {
	RuleConfig
	ID        string `json:"id"`
	BotID     string `json:"bot_id"`
	UserID    string `json:"-"`
	Enabled   bool   `json:"enabled"`
	Revision  int64  `json:"revision"`
	Secret    string `json:"-"`
	HasSecret bool   `json:"has_secret"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

type RuleRun struct {
	ID         string `json:"id"`
	RuleID     string `json:"rule_id"`
	UserID     string `json:"-"`
	BotID      string `json:"-"`
	Revision   int64  `json:"revision"`
	MessageID  int64  `json:"-"`
	Sender     string `json:"-"`
	Text       string `json:"-"`
	Binding    string `json:"-"`
	Status     string `json:"status"`
	Branch     string `json:"branch"` // then, else, error
	Target     string `json:"target"`
	HTTPStatus int    `json:"http_status"`
	Detail     string `json:"detail"` // safe summary only
	JobID      string `json:"job_id"`
	CreatedAt  int64  `json:"created_at"`
	UpdatedAt  int64  `json:"updated_at"`
}

type RuleStore interface {
	ListRules(userID, botID string) ([]Rule, error)
	GetRule(userID, botID, id string) (*Rule, error)
	CreateRule(*Rule) error
	UpdateRule(*Rule) error
	DeleteRule(userID, botID, id string) error
	ListRuleRuns(userID, botID, id string) ([]RuleRun, error)
	HasRuleRun(botID string, messageID int64) (bool, error)
	EnqueueRuleRun(*RuleRun) error
	ClaimRuleRun(now int64) (*RuleRun, error)
	// Finish with failed/skipped/cancelled, or use "ready" to prepare a send.
	FinishRuleRun(*RuleRun) error
	CleanupRuleRuns(now int64) error
}
