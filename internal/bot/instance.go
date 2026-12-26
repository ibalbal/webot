package bot

import (
	"context"
	"sync"

	"github.com/openilink/openilink-hub/internal/provider"
)

// AISettings is a consistent snapshot of one running bot's mutable AI options.
type AISettings struct {
	Enabled bool   `json:"enabled"`
	Model   string `json:"model"`
}

// Instance wraps a provider with its lifecycle.
type Instance struct {
	DBID     string
	UserID   string
	Provider provider.Provider
	cancel   context.CancelFunc

	aiMu       sync.RWMutex
	aiSettings AISettings
}

func NewInstance(dbID string, p provider.Provider) *Instance {
	return &Instance{DBID: dbID, Provider: p}
}

// AISettings returns a value copy; callers never retain the mutable state.
func (i *Instance) AISettings() AISettings {
	i.aiMu.RLock()
	defer i.aiMu.RUnlock()
	return i.aiSettings
}

func (i *Instance) setAISettings(settings AISettings) {
	i.aiMu.Lock()
	i.aiSettings = settings
	i.aiMu.Unlock()
}

func (i *Instance) setAIEnabled(enabled bool) {
	i.aiMu.Lock()
	i.aiSettings.Enabled = enabled
	i.aiMu.Unlock()
}

func (i *Instance) setAIModel(model string) {
	i.aiMu.Lock()
	i.aiSettings.Model = model
	i.aiMu.Unlock()
}

func (i *Instance) Status() string { return i.Provider.Status() }

func (i *Instance) Send(ctx context.Context, msg provider.OutboundMessage) (string, error) {
	return i.Provider.Send(ctx, msg)
}

func (i *Instance) Stop() {
	i.Provider.Stop()
}
