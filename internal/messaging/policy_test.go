package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

type recorder struct {
	provider.Provider
	mu   sync.Mutex
	sent []provider.OutboundMessage
}

func (p *recorder) Status() string { return "connected" }
func (p *recorder) Send(_ context.Context, m provider.OutboundMessage) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sent = append(p.sent, m)
	return "id", nil
}

func TestGuardStopsQuotaExhaustionBeforeProtocolCall(t *testing.T) {
	db, b, _ := policyFixture(t)
	if ok, err := db.AcquireSendPermit(context.Background(), b.ID); err != nil || !ok {
		t.Fatal(err)
	}
	if _, err := db.Exec(fmt.Sprintf(`UPDATE bot_send_limits SET tokens=5,updated_at_ms=%d`, time.Now().Add(time.Hour).UnixMilli())); err != nil {
		t.Fatal(err)
	}
	p := &recorder{}
	guard := Guard(p, db, b.ID)
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := guard.Send(context.Background(), provider.OutboundMessage{Text: "limited"})
			if err != nil && (!errors.Is(err, ErrRateLimited) || !errors.Is(err, provider.ErrSendNotStarted)) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if len(p.sent) != 5 {
		t.Fatalf("protocol called %d times beyond shared quota", len(p.sent))
	}
}

func policyFixture(t *testing.T) (*sqlite.DB, *store.Bot, *store.Bot) {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	u, err := db.CreateUser("policy", "Policy")
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateBot(u.ID, "policy", "ilink", "", json.RawMessage(`{"ilink_user_id":"alice"}`))
	if err != nil {
		t.Fatal(err)
	}
	other, err := db.CreateBot(u.ID, "other", "ilink", "", json.RawMessage(`{"ilink_user_id":"alice"}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []store.Message{
		{BotID: b.ID, Direction: "inbound", FromUserID: "alice", ContextToken: "alice-context"},
		{BotID: b.ID, Direction: "inbound", FromUserID: "bob", ContextToken: "bob-context"},
		{BotID: other.ID, Direction: "inbound", FromUserID: "alice", ContextToken: "other-bot-context"},
	} {
		m.ItemList = json.RawMessage(`[]`)
		if _, err := db.SaveMessage(&m); err != nil {
			t.Fatal(err)
		}
	}
	return db, b, other
}

func TestGuardResolvesRecipientInsteadOfTrustingCaller(t *testing.T) {
	db, b, _ := policyFixture(t)
	p := &recorder{}
	guard := Guard(p, db, b.ID)
	for _, recipient := range []string{"", "alice", "bob"} {
		if _, err := guard.Send(context.Background(), provider.OutboundMessage{Recipient: recipient, Text: "test", ContextToken: "forged-or-stale"}); err != nil {
			t.Fatal(err)
		}
		want := recipient
		if want == "" {
			want = "alice"
		}
		m := p.sent[len(p.sent)-1]
		if m.Recipient != want || m.ContextToken != want+"-context" {
			t.Fatal("guard borrowed another user's context")
		}
	}
	if _, err := guard.Send(context.Background(), provider.OutboundMessage{Recipient: "stranger", Text: "test", ContextToken: "supplied"}); !errors.Is(err, ErrContextRequired) {
		t.Fatal("unknown recipient bypassed policy", err)
	}
	if len(p.sent) != 3 {
		t.Fatal("rejected message reached provider")
	}
}

func TestExpiredContextCannotBorrowFreshOtherUser(t *testing.T) {
	db, b, _ := policyFixture(t)
	if _, err := db.Exec(`UPDATE messages SET created_at=? WHERE bot_id=? AND from_user_id='alice'`, time.Now().Add(-25*time.Hour).Unix(), b.ID); err != nil {
		t.Fatal(err)
	}
	p := &recorder{}
	guard := Guard(p, db, b.ID)
	if _, err := guard.Send(context.Background(), provider.OutboundMessage{Text: "default alice", ContextToken: "bob-context"}); !errors.Is(err, ErrContextRequired) {
		t.Fatal("expired recipient used another token", err)
	}
	if len(p.sent) != 0 {
		t.Fatal("expired message sent")
	}
}

type failingContextStore struct{ store.Store }

func (failingContextStore) GetRecipientContextToken(string, string, time.Duration) (string, error) {
	return "", errors.New("database unavailable")
}

func TestPolicyRejectsStoreFailureAndInvalidMessages(t *testing.T) {
	db, b, _ := policyFixture(t)
	_, err := ResolveOutbound(context.Background(), failingContextStore{db}, b.ID, "connected", provider.OutboundMessage{Text: "test"})
	if !errors.Is(err, ErrStore) {
		t.Fatal("store failure ignored", err)
	}
	for _, tc := range []struct {
		m      provider.OutboundMessage
		status string
		want   error
	}{
		{provider.OutboundMessage{Text: "test"}, "disconnected", ErrNotConnected},
		{provider.OutboundMessage{Text: "test"}, "session_expired", ErrSessionExpired},
		{provider.OutboundMessage{Text: "  "}, "connected", ErrInvalidMessage},
		{provider.OutboundMessage{Data: []byte("media")}, "connected", ErrInvalidMessage},
		{provider.OutboundMessage{Data: make([]byte, MaxMediaBytes+1), FileName: "large.bin"}, "connected", ErrMediaTooLarge},
	} {
		if _, err := ResolveOutbound(context.Background(), db, b.ID, tc.status, tc.m); !errors.Is(err, tc.want) {
			t.Fatalf("policy: err=%v want=%v", err, tc.want)
		}
	}
}
