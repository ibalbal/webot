package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/openilink/openilink-hub/internal/auth"
	"github.com/openilink/openilink-hub/internal/bot"
	"github.com/openilink/openilink-hub/internal/config"
	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

type testEnv struct {
	store  *sqlite.DB
	server *Server
	ts     *httptest.Server
	user   *store.User
	cookie *http.Cookie
}

func setupTestEnv(t *testing.T) *testEnv {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	u, err := db.CreateUserFull("testadmin", "", "Test Admin", "hashed", store.RoleSuperAdmin)
	if err != nil {
		t.Fatal(err)
	}
	token, err := auth.CreateSession(db, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	mgr := bot.NewManager(db, nil, nil, "http://localhost")
	t.Cleanup(mgr.StopAll)

	srv := &Server{
		Store:      db,
		BotManager: mgr,
		Config:     &config.Config{RPOrigin: "http://localhost"},
	}
	if err := srv.SetupAIControl(); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	return &testEnv{
		store:  db,
		server: srv,
		ts:     ts,
		user:   u,
		cookie: &http.Cookie{Name: "session", Value: token},
	}
}

type reqOption func(*http.Request)

func withCookie(c *http.Cookie) reqOption {
	return func(r *http.Request) {
		if c != nil {
			r.AddCookie(c)
		}
	}
}

func doJSON(t *testing.T, ts *httptest.Server, method, path string, body any, opts ...reqOption) *http.Response {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	r, err := http.NewRequest(method, ts.URL+path, &buf)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	for _, opt := range opts {
		opt(r)
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func decodeJSON(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

type auditProvider struct {
	mockProvider
	mu       sync.Mutex
	messages []provider.OutboundMessage
	sendFunc func(context.Context, provider.OutboundMessage) (string, error)
}

func (p *auditProvider) Send(ctx context.Context, msg provider.OutboundMessage) (string, error) {
	p.mu.Lock()
	p.messages = append(p.messages, msg)
	fn := p.sendFunc
	p.mu.Unlock()
	if fn != nil {
		return fn(ctx, msg)
	}
	return "audit-client-id", nil
}

func setupBotSendEnv(t *testing.T) (*Server, *store.Bot, *auditProvider) {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "send.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	u, err := db.CreateUser("send-owner", "Owner")
	if err != nil {
		t.Fatal(err)
	}
	provName := "audit-send-" + t.Name()
	p := &auditProvider{}
	provider.Register(provName, func() provider.Provider { return p })

	b, err := db.CreateBot(u.ID, "SendBot", provName, "", json.RawMessage(`{"ilink_user_id":"alice"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SaveMessage(&store.Message{
		BotID: b.ID, Direction: "inbound", FromUserID: "alice",
		ContextToken: "alice-ctx", ItemList: json.RawMessage(`[]`),
	}); err != nil {
		t.Fatal(err)
	}

	mgr := bot.NewManager(db, nil, nil, "http://localhost")
	if err := mgr.StartBot(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.StopAll)

	s := &Server{
		Store:      db,
		BotManager: mgr,
		Config:     &config.Config{RPOrigin: "http://localhost"},
	}
	return s, b, p
}
