package bot

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/openilink/openilink-hub/internal/messaging"
	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

type guardedTestProvider struct {
	fakeProvider
	msg   provider.OutboundMessage
	calls int
}

func (p *guardedTestProvider) Send(_ context.Context, msg provider.OutboundMessage) (string, error) {
	p.msg = msg
	p.calls++
	return "client", nil
}

func TestManagerGuardsDirectAndInstanceSends(t *testing.T) {
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	u, err := db.CreateUser("guard-test", "Guard")
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateBot(u.ID, "guarded", "ilink", "", json.RawMessage(`{"ilink_user_id":"alice"}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, sender := range []string{"alice", "bob"} {
		result, err := db.SaveMessage(&store.Message{BotID: b.ID, Direction: "inbound", FromUserID: sender, ContextToken: sender + "-context", ItemList: json.RawMessage(`[]`)})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.MarkProcessed(result.ID); err != nil {
			t.Fatal(err)
		}
	}
	p := &guardedTestProvider{}
	previous, exists := provider.Get("ilink")
	if exists {
		defer provider.Register("ilink", previous)
	}
	provider.Register("ilink", func() provider.Provider { return p })
	m := NewManager(db, nil, nil, "")
	defer m.StopAll()
	if err := m.StartBot(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	inst, ok := m.GetInstance(b.ID)
	if !ok {
		t.Fatal("instance not started")
	}
	if _, err := inst.Send(context.Background(), provider.OutboundMessage{Text: "test", ContextToken: "bob-context"}); err != nil {
		t.Fatal(err)
	}
	if p.msg.Recipient != "alice" || p.msg.ContextToken != "alice-context" {
		t.Fatal("manager failed to install common policy")
	}
	_, err = inst.Provider.Send(context.Background(), provider.OutboundMessage{Recipient: "stranger", Text: "direct", ContextToken: "forged"})
	if !errors.Is(err, messaging.ErrContextRequired) || !errors.Is(err, provider.ErrSendNotStarted) || p.calls != 1 {
		t.Fatal("direct provider send bypassed policy", err)
	}
}
