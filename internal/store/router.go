package store

const (
	RouterLabelUnreviewed = "unreviewed"
	RouterLabelVerified   = "verified"
	RouterLabelCorrected  = "corrected"
	RouterLabelRejected   = "rejected"

	RouterSourceAI       = "ai_router"
	RouterSourceFastPath = "fast_path"
)

// RouterSample captures a single intent-routing decision for auditing and fine-tuning export.
type RouterSample struct {
	ID                  int64   `json:"id"`
	BotID               string  `json:"bot_id"`
	CustomerID          string  `json:"customer_id"`
	SenderID            string  `json:"sender_id"`
	RouteSource         string  `json:"route_source"`
	UserInput           string  `json:"user_input"`
	ContextJSON         string  `json:"context_json"`
	AvailableSkillsJSON string  `json:"available_skills_json"`
	PredictedAction     string  `json:"predicted_action"`
	PredictedSkillSlug  string  `json:"predicted_skill_slug"`
	PredictedQuery      string  `json:"predicted_query"`
	PredictedJSON       string  `json:"predicted_json"`
	Confidence          float64 `json:"confidence"`
	ModelName           string  `json:"model_name"`
	LatencyMs           int64   `json:"latency_ms"`
	ExecutionStatus     string  `json:"execution_status"`
	LabelStatus         string  `json:"label_status"`
	CorrectedJSON       string  `json:"corrected_json"`
	CreatedAt           int64   `json:"created_at"`
}

// RouterSampleFilter filters paginated router sample queries.
type RouterSampleFilter struct {
	BotID           string
	BotIDs          []string
	RouteSource     string
	LabelStatus     string
	ExecutionStatus string
	Limit           int
	Offset          int
}

// RouterSampleStats summarizes review progress for router samples.
type RouterSampleStats struct {
	Total      int `json:"total"`
	Verified   int `json:"verified"`
	Corrected  int `json:"corrected"`
	Unreviewed int `json:"unreviewed"`
	Rejected   int `json:"rejected"`
}

// RouterSampleStore manages persisted intent-routing samples.
type RouterSampleStore interface {
	RecordRouterSample(s *RouterSample) (int64, error)
	GetRouterSample(id int64) (*RouterSample, error)
	ListRouterSamples(filter RouterSampleFilter) ([]RouterSample, int, error)
	UpdateRouterSampleLabel(id int64, labelStatus, correctedJSON string) error
	DeleteRouterSample(id int64) error
	GetRouterSampleStats(botID string) (*RouterSampleStats, error)
	ListExportableRouterSamples(botID string, onlyGood, includeFastPath bool, limit int) ([]RouterSample, error)
}
