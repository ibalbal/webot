package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/sink"
	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

type settingsTestProvider struct {
	fakeProvider
	onMessage func(provider.InboundMessage)
	sends     atomic.Int64
	lastText  atomic.Value
	recovered <-chan struct{}
}

func (p *settingsTestProvider) awaitRecovery(t *testing.T) {
	t.Helper()
	select {
	case <-p.recovered:
	case <-time.After(3 * time.Second):
		t.Fatal("initial recovery did not finish reading the empty store")
	}
}

type settingsRecoveryStore struct {
	store.Store
	observed chan struct{}
	once     sync.Once
}

func (s *settingsRecoveryStore) GetUnprocessedMessages(botID string, limit int) ([]store.Message, error) {
	messages, err := s.Store.GetUnprocessedMessages(botID, limit)
	s.once.Do(func() { close(s.observed) })
	return messages, err
}

func (p *settingsTestProvider) Start(_ context.Context, options provider.StartOptions) error {
	p.onMessage = options.OnMessage
	return nil
}

func (p *settingsTestProvider) Send(_ context.Context, message provider.OutboundMessage) (string, error) {
	p.sends.Add(1)
	p.lastText.Store(message.Text)
	return "settings-test", nil
}

func settingsTestManager(t *testing.T) (*Manager, *sqlite.DB, *store.Bot, *settingsTestProvider) {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "settings.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	user, err := db.CreateUser("settings-owner", "Settings owner")
	if err != nil {
		t.Fatal(err)
	}
	name := "settings-test-" + t.Name()
	b, err := db.CreateBot(user.ID, "Settings", name, "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetConfig("ai.available_models", `["alpha","beta"]`); err != nil {
		t.Fatal(err)
	}
	observed := &settingsRecoveryStore{Store: db, observed: make(chan struct{})}
	p := &settingsTestProvider{recovered: observed.observed}
	provider.Register(name, func() provider.Provider { return p })
	aiSink := &sink.AI{Store: db}
	m := NewManager(observed, aiSink, nil, "")
	aiSink.BotManager = m
	t.Cleanup(m.StopAll)
	return m, db, b, p
}

func TestStartBotUsesLatestAISettings(t *testing.T) {
	m, _, stale, p := settingsTestManager(t)
	// The caller retains the original record while another request changes it.
	if err := m.UpdateBotAIEnabled(stale.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := m.UpdateBotAIModel(stale.ID, "alpha"); err != nil {
		t.Fatal(err)
	}
	if err := m.StartBot(context.Background(), stale); err != nil {
		t.Fatal(err)
	}
	p.awaitRecovery(t)
	instance, ok := m.GetInstance(stale.ID)
	if !ok || instance.AISettings() != (AISettings{Enabled: true, Model: "alpha"}) {
		t.Fatal("start/restart applied a stale AI settings record")
	}
}

func TestConcurrentAISettingsUpdatesAndInboundDelivery(t *testing.T) {
	m, db, b, p := settingsTestManager(t)
	if err := m.UpdateBotAIEnabled(b.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := m.UpdateBotAIModel(b.ID, "alpha"); err != nil {
		t.Fatal(err)
	}
	if err := m.StartBot(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	p.awaitRecovery(t)
	var sequence atomic.Int64
	inbound := func(text string) {
		p.onMessage(provider.InboundMessage{
			ExternalID: fmt.Sprint(sequence.Add(1)), Sender: "user@test",
			Items: []provider.MessageItem{{Type: "text", Text: text}},
		})
	}
	inbound("/model")
	if p.sends.Load() == 0 {
		t.Fatal("test did not exercise the real inbound AI command pipeline")
	}
	start := make(chan struct{})
	var workers sync.WaitGroup
	workers.Add(6)
	go func() {
		defer workers.Done()
		<-start
		for n := range 40 {
			if err := m.UpdateBotAIEnabled(b.ID, n%2 == 0); err != nil {
				t.Error(err)
			}
		}
	}()
	go func() {
		defer workers.Done()
		<-start
		for n := range 40 {
			if err := m.UpdateBotAIModel(b.ID, []string{"alpha", "beta"}[n%2]); err != nil {
				t.Error(err)
			}
		}
	}()
	for range 4 {
		go func() {
			defer workers.Done()
			<-start
			for n := range 24 {
				// Model commands exercise the older persist-then-sync path too.
				inbound([]string{"/model", "/model alpha", "/model beta"}[n%3])
			}
		}()
	}
	close(start)
	workers.Wait()
	instance, _ := m.GetInstance(b.ID)
	persisted, err := db.GetBot(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := instance.AISettings(); got.Enabled != persisted.AIEnabled || got.Model != persisted.AIModel {
		t.Fatalf("runtime settings differ from persistence after concurrent updates: %+v", got)
	}
	if err := m.UpdateBotAIEnabled(b.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := m.UpdateBotAIModel(b.ID, "beta"); err != nil {
		t.Fatal(err)
	}
	inbound("/model")
	if text, _ := p.lastText.Load().(string); !strings.Contains(text, "✓ beta") {
		t.Fatal("next inbound delivery did not use the hot-updated AI model")
	}
}

func TestDelayedModelCommandDoesNotOverwriteNewerSettings(t *testing.T) {
	m, db, b, p := settingsTestManager(t)
	if err := m.StartBot(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	p.awaitRecovery(t)
	// A command persisted alpha, but its in-memory sync runs after a newer edit.
	if err := db.UpdateBotAIModel(b.ID, "alpha"); err != nil {
		t.Fatal(err)
	}
	if err := m.UpdateBotAIModel(b.ID, "beta"); err != nil {
		t.Fatal(err)
	}
	m.SetBotAIModel(b.ID, "alpha")
	instance, _ := m.GetInstance(b.ID)
	if instance.AISettings().Model != "beta" {
		t.Fatal("delayed model command overwrote a newer persisted model")
	}
}

type settingsFailureStore struct {
	store.Store
	err error
}

func (s settingsFailureStore) UpdateBotAIEnabled(string, bool) error { return s.err }
func (s settingsFailureStore) UpdateBotAIModel(string, string) error { return s.err }

func TestFailedSettingsWriteKeepsRunningSettings(t *testing.T) {
	m, db, b, p := settingsTestManager(t)
	if err := m.StartBot(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	p.awaitRecovery(t)
	instance, _ := m.GetInstance(b.ID)
	previous := instance.AISettings()
	failure := errors.New("test persistence unavailable")
	failed := NewManager(settingsFailureStore{Store: db, err: failure}, nil, nil, "")
	failed.instances[b.ID] = instance
	if err := failed.UpdateBotAIEnabled(b.ID, !previous.Enabled); !errors.Is(err, failure) {
		t.Fatal("AI enable update hid the persistence error", err)
	}
	if err := failed.UpdateBotAIModel(b.ID, "new"); !errors.Is(err, failure) {
		t.Fatal("AI model update hid the persistence error", err)
	}
	if instance.AISettings() != previous {
		t.Fatal("failed persistence still changed the running AI settings")
	}
}
