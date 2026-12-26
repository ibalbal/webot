package store

// AIConfig holds resolved LLM chat completion settings.
type AIConfig struct {
	Enabled       bool              `json:"enabled"`
	Source        string            `json:"source,omitempty"`
	BaseURL       string            `json:"base_url,omitempty"`
	APIKey        string            `json:"api_key,omitempty"`
	Model         string            `json:"model,omitempty"`
	SystemPrompt  string            `json:"system_prompt,omitempty"`
	MaxHistory    int               `json:"max_history,omitempty"`
	HideThinking  bool              `json:"hide_thinking,omitempty"`
	StripMarkdown bool              `json:"strip_markdown,omitempty"`
	CustomHeaders map[string]string `json:"custom_headers,omitempty"`
}

// RouterConfig holds dedicated AI Intent Router model settings.
type RouterConfig struct {
	Enabled      bool   `json:"enabled"`
	BaseURL      string `json:"base_url"`
	APIKey       string `json:"api_key"`
	Model        string `json:"model"`
	TimeoutMs    int    `json:"timeout_ms"`
	SystemPrompt string `json:"system_prompt"`
}

const (
	RouterConfigPrefix          = "router."
	RouterConfigKeyEnabled      = "router.enabled"
	RouterConfigKeyBaseURL      = "router.base_url"
	RouterConfigKeyAPIKey       = "router.api_key"
	RouterConfigKeyModel        = "router.model"
	RouterConfigKeyTimeoutMs    = "router.timeout_ms"
	RouterConfigKeySystemPrompt = "router.system_prompt"
)

type ConfigStore interface {
	GetConfig(key string) (string, error)
	SetConfig(key, value string) error
	DeleteConfig(key string) error
	ListConfigByPrefix(prefix string) (map[string]string, error)
	GetRouterConfig() (*RouterConfig, error)
	SetRouterConfig(cfg *RouterConfig) error
	DeleteRouterConfig() error
}

// AtomicConfigStore applies a configuration change as one indivisible write.
// Handlers must not fall back to individual writes if this is unavailable.
type AtomicConfigStore interface {
	UpdateConfig(values map[string]string, deleteKeys []string) error
}
