package bot

import (
	"log/slog"

	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/store"
)

// AIControlHandler is satisfied by *aicontrol.Service without creating a package cycle.
type AIControlHandler interface {
	ChatRoute(botID, sender, content string) bool
	HandleMessage(bot *store.Bot, sender, msgType, content, externalID string, sourceMsgDBID int64) error
}

// SetAIControlHandler is configured before starting bots.
func (m *Manager) SetAIControlHandler(h AIControlHandler) {
	m.mu.Lock()
	m.aiControlHandler = h
	m.mu.Unlock()
}

// ChatRoute reports whether a private inbound message should be handled by AI control
// (either an explicit /webot command or an active captured chat environment).
func (m *Manager) ChatRoute(botID, sender, content string) bool {
	m.mu.RLock()
	h := m.aiControlHandler
	m.mu.RUnlock()
	if h == nil {
		return false
	}
	return h.ChatRoute(botID, sender, content)
}

// HandleMessage delivers a private message directly to the configured AI control handler.
func (m *Manager) HandleMessage(b *store.Bot, sender, msgType, content, externalID string, sourceMsgDBID int64) error {
	m.mu.RLock()
	h := m.aiControlHandler
	m.mu.RUnlock()
	if h == nil {
		return nil
	}
	return h.HandleMessage(b, sender, msgType, content, externalID, sourceMsgDBID)
}

// tryDeliverAIControlChat intercepts private messages when AI control owns the
// conversation (/webot command or active captured chat session).
func (m *Manager) tryDeliverAIControlChat(inst *Instance, msg provider.InboundMessage, p parsedMessage) bool {
	if msg.GroupID != "" || msg.Sender == "" || msg.ExternalID == "" {
		return false
	}
	if !m.ChatRoute(inst.DBID, msg.Sender, p.content) {
		return false
	}
	b, err := m.store.GetBot(inst.DBID)
	if err != nil || b == nil || !b.AIControlEnabled {
		return true
	}
	if err := m.HandleMessage(b, msg.Sender, p.msgType, p.content, msg.ExternalID, p.sourceMessageDBID); err != nil {
		slog.Warn("ai control handle message failed", "bot", inst.DBID, "err", err)
	}
	return true
}
