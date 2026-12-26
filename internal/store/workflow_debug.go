package store

type DebugMessage struct {
	MessageID  int64          `json:"message_id"`
	CreatedAt  int64          `json:"created_at"`
	Route      string         `json:"route"`
	Status     string         `json:"status"`
	Detail     string         `json:"detail,omitempty"`
	Replayable bool           `json:"replayable"`
	RunID      string         `json:"run_id,omitempty"`
	WorkflowID string         `json:"workflow_id,omitempty"`
	Version    int64          `json:"version,omitempty"`
	Steps      []WorkflowStep `json:"steps"`
	DurationMS int64          `json:"-"`
}
type MessageDebugStore interface {
	RecordMessageRoute(userID, botID string, m DebugMessage) error
	ListDebugMessages(userID, botID string, before int64) ([]DebugMessage, error)
	CanReplayMessage(userID, botID string, id int64) bool
}
