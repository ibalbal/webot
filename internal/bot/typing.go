package bot

import (
	"context"
	"sync"
	"time"

	"github.com/openilink/openilink-hub/internal/provider"
)

const minimumTypingDuration = 1500 * time.Millisecond
const maximumTypingDuration = 25 * time.Second

type typingSession struct {
	provider          provider.Provider
	recipient, ticket string
	users             int
	notBefore         time.Time
	expiresAt         time.Time
	stop, safety      *time.Timer
}

func (m *Manager) joinTypingLocked(key string, session *typingSession) func() {
	session.users++
	session.notBefore = time.Now().Add(minimumTypingDuration)
	session.expiresAt = time.Now().Add(maximumTypingDuration)
	if session.stop != nil {
		session.stop.Stop()
		session.stop = nil
	}
	if session.safety != nil {
		session.safety.Stop()
	}
	session.safety = time.AfterFunc(maximumTypingDuration, func() { m.finishTyping(key, session, true) })
	var once sync.Once
	return func() {
		once.Do(func() {
			m.typingMu.Lock()
			defer m.typingMu.Unlock()
			if m.typingSessions[key] != session {
				return
			}
			session.users--
			if session.users > 0 {
				return
			}
			wait := time.Until(session.notBefore)
			if wait < 0 {
				wait = 0
			}
			session.stop = time.AfterFunc(wait, func() { m.finishTyping(key, session, false) })
		})
	}
}

func (m *Manager) finishTyping(key string, session *typingSession, force bool) {
	m.typingMu.Lock()
	defer m.typingMu.Unlock()
	if m.typingSessions[key] != session || (!force && session.users > 0) {
		return
	}
	if (!force && time.Now().Before(session.notBefore)) || (force && time.Now().Before(session.expiresAt)) {
		return
	}
	delete(m.typingSessions, key)
	if session.stop != nil {
		session.stop.Stop()
	}
	if session.safety != nil {
		session.safety.Stop()
	}
	// Serialize cancel with a new start so an older completion cannot turn off
	// a newer message's indicator. Network calls have a short bounded timeout.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = session.provider.SendTyping(ctx, session.recipient, session.ticket, false)
}

// Keep the indicator visible for at least 1.5 seconds per latest message,
// without blocking message delivery or cancelling another in-flight message.
func (m *Manager) startTyping(inst *Instance, msg provider.InboundMessage) func() {
	if msg.ContextToken == "" || msg.Sender == "" {
		return func() {}
	}
	key := inst.DBID + "\x00" + msg.Sender
	m.typingMu.Lock()
	if session := m.typingSessions[key]; session != nil {
		done := m.joinTypingLocked(key, session)
		m.typingMu.Unlock()
		return done
	}
	m.typingMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cfg, err := inst.Provider.GetConfig(ctx, msg.Sender, msg.ContextToken)
	if err != nil || cfg == nil || cfg.TypingTicket == "" {
		return func() {}
	}
	m.typingMu.Lock()
	defer m.typingMu.Unlock()
	if session := m.typingSessions[key]; session != nil {
		return m.joinTypingLocked(key, session)
	}
	if err = inst.Provider.SendTyping(ctx, msg.Sender, cfg.TypingTicket, true); err != nil {
		return func() {}
	}
	if m.typingSessions == nil {
		m.typingSessions = map[string]*typingSession{}
	}
	session := &typingSession{provider: inst.Provider, recipient: msg.Sender, ticket: cfg.TypingTicket}
	m.typingSessions[key] = session
	return m.joinTypingLocked(key, session)
}
