package store

import "errors"

var ErrWorkflowConflict = errors.New("workflow changed or no longer active")
var ErrWorkflowQueueFull = errors.New("bot workflow queue full")

const WorkflowScopePrefix = "flow:"

type WorkflowGraph struct {
	Name     string         `json:"name"`
	Priority int            `json:"priority"`
	Nodes    []WorkflowNode `json:"nodes"`
	Edges    []WorkflowEdge `json:"edges"`
}
type WorkflowNode struct {
	ID          string  `json:"id"`
	Type        string  `json:"type"`
	Label       string  `json:"label"`
	X           float64 `json:"x"`
	Y           float64 `json:"y"`
	Match       string  `json:"match,omitempty"`
	Keyword     string  `json:"keyword,omitempty"`
	URL         string  `json:"url,omitempty"`
	Field       string  `json:"field,omitempty"`
	Operator    string  `json:"operator,omitempty"`
	Value       string  `json:"value,omitempty"`
	Template    string  `json:"template,omitempty"`
	SkillID     string  `json:"skill_id,omitempty"`
	At          string  `json:"at,omitempty"`
	Timezone    string  `json:"timezone,omitempty"`
	Seconds     int     `json:"seconds,omitempty"`
	HasSecret   bool    `json:"has_secret,omitempty"`
	Secret      string  `json:"secret,omitempty"`
	ClearSecret bool    `json:"clear_secret,omitempty"`
}
type WorkflowEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
	Port string `json:"port"`
}
type WorkflowStep struct {
	NodeID     string         `json:"node_id"`
	Type       string         `json:"type"`
	Label      string         `json:"label"`
	Status     string         `json:"status"`
	Detail     string         `json:"detail,omitempty"`
	Port       string         `json:"port,omitempty"`
	JobID      string         `json:"job_id,omitempty"`
	Content    string         `json:"content,omitempty"`
	HTTPStatus int            `json:"http_status,omitempty"`
	DurationMS int64          `json:"duration_ms"`
	Input      map[string]any `json:"input,omitempty"`
	Output     map[string]any `json:"output,omitempty"`
}
type Workflow struct {
	ID          string            `json:"id"`
	UserID      string            `json:"-"`
	BotID       string            `json:"bot_id"`
	Revision    int64             `json:"revision"` // optimistic lock on all edits
	Version     int64             `json:"version"`  // only increments on publish
	Enabled     bool              `json:"enabled"`
	Draft       WorkflowGraph     `json:"draft"`
	Published   *WorkflowGraph    `json:"published,omitempty"`
	Secrets     map[string]string `json:"-"` // keyed by draft node ID
	LiveSecrets map[string]string `json:"-"`
	TokenHash   string            `json:"-"`
	HasToken    bool              `json:"has_token"`
	NextRunAt   int64             `json:"next_run_at"`
	CreatedAt   int64             `json:"created_at"`
	UpdatedAt   int64             `json:"updated_at"`
}
type WorkflowVersion struct {
	Version   int64         `json:"version"`
	Graph     WorkflowGraph `json:"graph"`
	CreatedAt int64         `json:"created_at"`
}
type WorkflowRun struct {
	TokenHash  string         `json:"-"`
	ID         string         `json:"id"`
	UserID     string         `json:"-"`
	BotID      string         `json:"bot_id"`
	WorkflowID string         `json:"workflow_id"`
	Version    int64          `json:"version"`
	Trigger    string         `json:"trigger"` // message/schedule/webhook
	EventKey   string         `json:"-"`       // unique per bot. message:<dbid>, schedule:<flowid>:<time>, webhook:<flowid>:<keyhash>
	MessageID  int64          `json:"message_id,omitempty"`
	Sender     string         `json:"-"`
	Binding    string         `json:"-"`
	Text       string         `json:"-"`
	Payload    string         `json:"-"` // raw webhook JSON, clear with sender/text when execution finished
	Status     string         `json:"status"`
	Detail     string         `json:"detail,omitempty"`
	Steps      []WorkflowStep `json:"steps"`
	CreatedAt  int64          `json:"created_at"`
	UpdatedAt  int64          `json:"updated_at"`
}
type WorkflowStore interface {
	ListWorkflows(userID, botID string) ([]Workflow, error) // include published, order by published priority asc
	GetWorkflow(userID, botID, id string) (*Workflow, error)
	CreateWorkflow(*Workflow) error    // new disabled draft revision 1
	SaveWorkflowDraft(*Workflow) error // CAS revision, updates draft and secrets only
	PublishWorkflow(*Workflow) error   // CAS, draft -> published, increment version, enable, caller supplies NextRunAt
	ToggleWorkflow(*Workflow) error    // CAS, caller supplies Enabled and NextRunAt
	SetWorkflowToken(*Workflow) error  // CAS, TokenHash only
	DeleteWorkflow(userID, botID, id string, revision int64) error
	ListWorkflowVersions(userID, botID, id string) ([]WorkflowVersion, error)
	DueWorkflows(now int64) ([]Workflow, error)                                                             // at most 50 active due schedules, include published
	EnqueueWorkflowRun(run *WorkflowRun, scheduledAt, nextRunAt int64) (id string, created bool, err error) // scheduledAt>0 atomically advance from that due time. Empty run.ID => advance only.
	HasWorkflowMessage(botID string, messageID int64) (bool, error)
	ClaimWorkflowRun(now int64) (*WorkflowRun, error) // pending -> running
	SaveWorkflowRun(*WorkflowRun) error               // update steps, detail, status from running (running/succeeded/failed/unknown/cancelled)
	GetWorkflowRun(userID, botID, id string) (*WorkflowRun, error)
	ListWorkflowRuns(userID, botID, workflowID string) ([]WorkflowRun, error) // workflowID optional, most recent 50
	CleanupWorkflowRuns(now int64) error
}
