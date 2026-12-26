package api

import (
	"context"
	"encoding/json"
	"io"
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

type mockProvider struct{}

func (m *mockProvider) Name() string                                   { return "mock" }
func (m *mockProvider) Start(context.Context, provider.StartOptions) error { return nil }
func (m *mockProvider) Stop()                                          {}
func (m *mockProvider) Send(context.Context, provider.OutboundMessage) (string, error) {
	return "", nil
}
func (m *mockProvider) SendTyping(context.Context, string, string, bool) error { return nil }
func (m *mockProvider) GetConfig(context.Context, string, string) (*provider.BotConfig, error) {
	return nil, nil
}
func (m *mockProvider) DownloadMedia(_ context.Context, _ *provider.Media) ([]byte, error) {
	return []byte("\x89PNG\r\n\x1a\n" + "fake-image-data"), nil
}
func (m *mockProvider) DownloadVoice(context.Context, *provider.Media, int) ([]byte, error) {
	return nil, nil
}
func (m *mockProvider) Status() string { return "connected" }

type mockObjectStore struct {
	mu   sync.Mutex
	data map[string][]byte
}

func newMockObjectStore() *mockObjectStore {
	return &mockObjectStore{data: make(map[string][]byte)}
}

func (m *mockObjectStore) Put(_ context.Context, key, _ string, data []byte) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[key] = data
	return key, nil
}

func (m *mockObjectStore) Get(_ context.Context, key string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.data[key]
	if !ok {
		return nil, io.EOF
	}
	return d, nil
}

func (m *mockObjectStore) URL(key string) string { return "/media/" + key }

func setupMediaTestEnv(t *testing.T) (*httptest.Server, store.Store, *store.Bot, *http.Cookie) {
	t.Helper()

	dbPath := filepath.Join(t.TempDir(), "test.db")
	s, err := sqlite.Open(dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })

	u, err := s.CreateUserFull("testadmin", "", "Test Admin", "hashed", store.RoleAdmin)
	if err != nil {
		t.Fatalf("CreateUserFull: %v", err)
	}
	_ = s.UpdateUserStatus(u.ID, store.StatusActive)
	sessionToken, err := auth.CreateSession(s, u.ID)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	b, err := s.CreateBot(u.ID, "mediabot", "mock", "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}

	provider.Register("mock", func() provider.Provider { return &mockProvider{} })
	mgr := bot.NewManager(s, nil, nil, "http://localhost")
	if err := mgr.StartBot(context.Background(), b); err != nil {
		t.Fatalf("StartBot: %v", err)
	}
	t.Cleanup(mgr.StopAll)

	objStore := newMockObjectStore()
	_, _ = objStore.Put(context.Background(), b.ID+"/2024-01-01/test.png", "image/png",
		[]byte("\x89PNG\r\n\x1a\n"+"fake-image-data"))

	srv := &Server{
		Store:       s,
		BotManager:  mgr,
		Config:      &config.Config{RPOrigin: "http://localhost"},
		ObjectStore: objStore,
	}

	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	return ts, s, b, &http.Cookie{Name: "session", Value: sessionToken}
}

func doMediaReq(t *testing.T, ts *httptest.Server, path string, cookie *http.Cookie) (*http.Response, error) {
	t.Helper()
	req, err := http.NewRequest("GET", ts.URL+path, nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	return http.DefaultClient.Do(req)
}

func TestChannelMedia_SessionAuth(t *testing.T) {
	ts, _, b, cookie := setupMediaTestEnv(t)

	resp, err := doMediaReq(t, ts, "/api/v1/channels/media?bot="+b.ID+"&eqp=test&aes=test123", cookie)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, string(body))
	}
}

func TestChannelMedia_NoAuth(t *testing.T) {
	ts, _, b, _ := setupMediaTestEnv(t)

	resp, err := doMediaReq(t, ts, "/api/v1/channels/media?bot="+b.ID+"&eqp=test&aes=test123", nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 401, got %d: %s", resp.StatusCode, string(body))
	}
}

func TestMediaProxy_SessionAuthAndOwnership(t *testing.T) {
	ts, s, b, cookie := setupMediaTestEnv(t)

	resp, err := doMediaReq(t, ts, "/api/v1/media/"+b.ID+"/2024-01-01/test.png", cookie)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, string(body))
	}

	// Unauthenticated fails
	resp2, err := doMediaReq(t, ts, "/api/v1/media/"+b.ID+"/2024-01-01/test.png", nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", resp2.StatusCode)
	}

	// Another user cannot read this bot's media
	u2, _ := s.CreateUserFull("other", "", "Other", "hashed", store.RoleMember)
	tok2, _ := auth.CreateSession(s, u2.ID)
	resp3, err := doMediaReq(t, ts, "/api/v1/media/"+b.ID+"/2024-01-01/test.png", &http.Cookie{Name: "session", Value: tok2})
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp3.Body.Close()
	if resp3.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for non-owner, got %d", resp3.StatusCode)
	}
}
