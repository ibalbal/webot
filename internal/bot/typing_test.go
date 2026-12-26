package bot

import (
	"context"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/provider"
)

type typingEvent struct {
	active bool
	at     time.Time
}
type typingProvider struct {
	provider.Provider
	events chan typingEvent
}

func (p *typingProvider) GetConfig(context.Context, string, string) (*provider.BotConfig, error) {
	return &provider.BotConfig{TypingTicket: "test-ticket"}, nil
}
func (p *typingProvider) SendTyping(_ context.Context, _, _ string, active bool) error {
	p.events <- typingEvent{active, time.Now()}
	return nil
}

func TestTypingMinimumDurationAndOverlappingMessageOwnership(t *testing.T) {
	p := &typingProvider{events: make(chan typingEvent, 8)}
	m := &Manager{}
	inst := NewInstance("bot", p)
	msg := provider.InboundMessage{Sender: "sender", ContextToken: "context"}
	done := m.startTyping(inst, msg)
	first := <-p.events
	if !first.active {
		t.Fatal("typing did not start")
	}
	started := time.Now()
	done()
	done()
	if time.Since(started) > 100*time.Millisecond {
		t.Fatal("minimum duration blocked delivery")
	}
	time.Sleep(700 * time.Millisecond)
	second := m.startTyping(inst, msg)
	secondAt := time.Now()
	select {
	case e := <-p.events:
		t.Fatalf("overlapping message toggled indicator: %#v", e)
	default:
	}
	// The first message's original timer must not cancel the second message.
	select {
	case e := <-p.events:
		t.Fatalf("premature cancel: %#v", e)
	case <-time.After(850 * time.Millisecond):
	}
	second()
	select {
	case e := <-p.events:
		if e.active || e.at.Sub(first.at) < minimumTypingDuration || e.at.Sub(secondAt) < minimumTypingDuration {
			t.Fatalf("typing cancelled before minimum duration: %#v", e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("typing not cancelled")
	}
	select {
	case e := <-p.events:
		t.Fatalf("duplicate cancel: %#v", e)
	case <-time.After(30 * time.Millisecond):
	}
}
