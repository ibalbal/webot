package aicontrol

import "encoding/json"

const Slug = "ai-control"
const MaxOutput = 48000 // bytes; complete output is bounded for the snapshot.
const MaxTasks = 1000
const MaxState = 16 << 20
const maxApprovals = 4000
const maxTaskApprovals = 8
const maxDeviceRecords = 32 + 256 // Active computers plus bounded seven-day tombstones.

type Capability struct {
	Available           bool `json:"available"`
	SupportsApproval    bool `json:"supports_approval"`
	SupportsAttachments bool `json:"supports_attachments,omitempty"`
}

type Workspace struct {
	Alias  string `json:"alias"`
	Policy string `json:"policy"`
}

type Device struct {
	ID               string                `json:"id"`
	OwnerID          string                `json:"owner_id"`
	BotID            string                `json:"bot_id"`
	Name             string                `json:"name"`
	DefaultEngine    string                `json:"default_engine,omitempty"`
	DefaultWorkspace string                `json:"default_workspace,omitempty"`
	Status           string                `json:"status"`
	DeletedAt        int64                 `json:"deleted_at,omitempty"`
	LastSeen         int64                 `json:"last_seen"`
	Epoch            string                `json:"epoch"`
	Capabilities     map[string]Capability `json:"capabilities"`
	Workspaces       []Workspace           `json:"workspaces"`
}

type Pairing struct {
	ID              string `json:"id"`
	OwnerID         string `json:"owner_id"`
	BotID           string `json:"bot_id"`
	Status          string `json:"status"`
	ExpiresAt       int64  `json:"expires_at"`
	Name            string `json:"name"`
	Fingerprint     string `json:"fingerprint"`
	DeviceID        string `json:"device_id"`
	ConnectionToken bool   `json:"connection_token"`
}

type Grant struct {
	ID           string `json:"id"`
	OwnerID      string `json:"owner_id"`
	BotID        string `json:"bot_id"`
	SenderID     string `json:"sender_id"`
	DeviceID     string `json:"device_id"`
	Workspace    string `json:"workspace"`
	Policy       string `json:"policy"`
	OwnerDefault bool   `json:"owner_default,omitempty"`
}

type Session struct {
	Ordinal    int64  `json:"ordinal"`
	ID         string `json:"id"`
	OwnerID    string `json:"owner_id"`
	BotID      string `json:"bot_id"`
	SenderID   string `json:"sender_id"`
	DeviceID   string `json:"device_id"`
	Engine     string `json:"engine"`
	Workspace  string `json:"workspace"`
	ProviderID string `json:"provider_session_id"`
}

type Task struct {
	Attachments          []Attachment   `json:"attachments,omitempty"`
	SubmittedAttachments []Attachment   `json:"submitted_attachments,omitempty"`
	Artifacts            []Artifact     `json:"artifacts,omitempty"`
	SourceMessageDBID    int64          `json:"source_message_db_id,omitempty"`
	AttachmentSources    map[string]int `json:"attachment_sources,omitempty"`
	InitialProviderID    string         `json:"initial_provider_session_id"`
	ID                   string         `json:"id"`
	OwnerID              string         `json:"owner_id"`
	BotID                string         `json:"bot_id"`
	DeviceID             string         `json:"device_id"`
	SessionID            string         `json:"session_id"`
	SenderID             string         `json:"sender_id"`
	Engine               string         `json:"engine"`
	Workspace            string         `json:"workspace"`
	Policy               string         `json:"policy"`
	Prompt               string         `json:"prompt"`
	Status               string         `json:"status"`
	Output               string         `json:"output"`
	Error                string         `json:"error"`
	CreatedAt            int64          `json:"created_at"`
	UpdatedAt            int64          `json:"updated_at"`
	ExpiresAt            int64          `json:"expires_at"`
	TraceID              string         `json:"trace_id"`
	NotificationStatus   string         `json:"notification_status"`
	NotificationJobID    string         `json:"notification_job_id,omitempty"`
	NotificationID       string         `json:"notification_id,omitempty"`
	NotificationRevision int            `json:"notification_revision,omitempty"`
}

type Approval struct {
	ID        string `json:"id"`
	TaskID    string `json:"task_id"`
	Summary   string `json:"summary"`
	Status    string `json:"status"`
	ExpiresAt int64  `json:"expires_at"`
	Allow     bool   `json:"allow"`
}

type Notification struct {
	ArtifactID string `json:"artifact_id,omitempty"`
	ID         string `json:"id"`
	BotID      string `json:"bot_id"`
	SenderID   string `json:"sender_id"`
	TaskID     string `json:"task_id"`
	Text       string `json:"text"`
	TraceID    string `json:"trace_id"`
	Status     string `json:"status"`
	JobID      string `json:"job_id"`
	CreatedAt  int64  `json:"created_at"`
}

type Receipt struct {
	Seq         int64  `json:"seq,omitempty"`
	At          int64  `json:"at"`
	Fingerprint string `json:"fingerprint"`
}

type Overview struct {
	Devices     []Device  `json:"devices"`
	Grants      []Grant   `json:"grants"`
	Sessions    []Session `json:"sessions"`
	Tasks       []Task    `json:"tasks"`
	Pairings    []Pairing `json:"pairings"`
	Connections int       `json:"connections"`
}

type State struct {
	NextSession   int64                    `json:"next_session"`
	ChatModes     map[string]*ChatMode     `json:"chat_modes,omitempty"`
	ChatMenus     map[string]*ChatMenu     `json:"chat_menus,omitempty"`
	Pairings      map[string]*Pairing      `json:"pairings"`
	Devices       map[string]*Device       `json:"devices"`
	Grants        map[string]*Grant        `json:"grants"`
	Sessions      map[string]*Session      `json:"sessions"`
	Tasks         map[string]*Task         `json:"tasks"`
	Approvals     map[string]*Approval     `json:"approvals"`
	Notifications map[string]*Notification `json:"notifications"`
	Selections    map[string]string        `json:"selections"`
	Inbox         map[string]Receipt       `json:"inbox"`
	Events        map[string]Receipt       `json:"events"`
	DeviceSeq     map[string]int64         `json:"device_seq"`
	TokenHashes   map[string]string        `json:"token_hashes"`
	CodeHashes    map[string]string        `json:"code_hashes"`
	ClaimHashes   map[string]string        `json:"claim_hashes"`
}

func newState() *State {
	return &State{
		Pairings:      map[string]*Pairing{},
		Devices:       map[string]*Device{},
		Grants:        map[string]*Grant{},
		Sessions:      map[string]*Session{},
		Tasks:         map[string]*Task{},
		Approvals:     map[string]*Approval{},
		Notifications: map[string]*Notification{},
		Selections:    map[string]string{},
		Inbox:         map[string]Receipt{},
		Events:        map[string]Receipt{},
		DeviceSeq:     map[string]int64{},
		TokenHashes:   map[string]string{},
		CodeHashes:    map[string]string{},
		ClaimHashes:   map[string]string{},
	}
}

type Envelope struct {
	V         int             `json:"v"`
	Type      string          `json:"type"`
	EventID   string          `json:"event_id"`
	DeviceID  string          `json:"device_id"`
	Epoch     string          `json:"epoch"`
	Seq       int64           `json:"seq"`
	TaskID    string          `json:"task_id,omitempty"`
	SessionID string          `json:"session_id,omitempty"`
	Data      json.RawMessage `json:"data"`
}

func frame(kind, eventID string, data any) Envelope {
	b, _ := json.Marshal(data)
	return Envelope{V: 1, Type: kind, EventID: eventID, Data: b}
}

func terminal(s string) bool {
	switch s {
	case "succeeded", "failed", "canceled", "expired", "unknown":
		return true
	}
	return false
}
