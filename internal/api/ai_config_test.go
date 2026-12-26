package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/auth"
	"github.com/openilink/openilink-hub/internal/config"
	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

func aiConfigServer(t *testing.T) (*Server, *sqlite.DB) {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "ai.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return &Server{Store: db, Config: &config.Config{RPOrigin: "http://localhost"}}, db
}

func invokeAI(t *testing.T, handler http.HandlerFunc, raw string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(raw))
	w := httptest.NewRecorder()
	handler(w, r)
	return w
}

func seedAI(t *testing.T, db *sqlite.DB) {
	t.Helper()
	if err := db.UpdateConfig(map[string]string{"ai.api_key": "saved-key-secret-12345", "ai.base_url": "https://models.example/v1", "ai.model": "example-model"}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestAIConfigValidatesEverythingBeforeWriting(t *testing.T) {
	for _, body := range []string{
		`{"base_url":"https://new.example/v1","custom_headers":"{broken"}`,
		`{"base_url":"https://new.example/v1","custom_headers":"[[\"\",\"secret\"]]"}`,
		`{"base_url":"https://new.example/v1","custom_headers":"{\"X-Test\":\"bad\\r\\nInjected\"}"}`,
		`{"base_url":"https://new.example/v1","model":"invalid model"}`,
		`{"base_url":"https://new.example/v1","max_history":"-1"}`,
		`{"base_url":"https://new.example/v1","hide_thinking":"yes"}`,
		`{"base_url":"https://new.example/v1","available_models":"[42]"}`,
		`{"base_url":"https://user:secret@new.example/v1"}`,
		`{"base_url":"https://new.example/v1?key=secret"}`,
		`{"base_url":"https://new.example/v1/chat/completions"}`,
		`{"model":"new"} {"model":"extra"}`,
	} {
		t.Run(body, func(t *testing.T) {
			s, db := aiConfigServer(t)
			seedAI(t, db)
			before, _ := db.ListConfigByPrefix("ai.")
			w := invokeAI(t, s.handleSetAIConfig, body)
			if w.Code != 400 {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			after, _ := db.ListConfigByPrefix("ai.")
			a, _ := json.Marshal(before)
			b, _ := json.Marshal(after)
			if string(a) != string(b) {
				t.Fatal("invalid request partially changed configuration")
			}
		})
	}
}

func TestAIConfigMaskedKeyAndEmptyKeyPreserveSecret(t *testing.T) {
	s, db := aiConfigServer(t)
	seedAI(t, db)
	for _, key := range []string{"", maskSecret("saved-key-secret-12345")} {
		body, _ := json.Marshal(map[string]string{"api_key": key, "model": "new-model", "custom_headers": "[[\"X-Title\",\"webot\"]]"})
		w := invokeAI(t, s.handleSetAIConfig, string(body))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		got, _ := db.GetConfig("ai.api_key")
		if got != "saved-key-secret-12345" {
			t.Fatal("masked or empty key replaced saved secret")
		}
	}
	w := invokeAI(t, s.handleGetAIConfig, "")
	if strings.Contains(w.Body.String(), "saved-key-secret-12345") {
		t.Fatal("config response exposed key")
	}
	w = invokeAI(t, s.handleDeleteAIConfig, "")
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	values, _ := db.ListConfigByPrefix("ai.")
	if len(values) != 0 {
		t.Fatal("reset left AI settings behind")
	}
}

type failingAtomicAIStore struct{ store.Store }

func (f failingAtomicAIStore) UpdateConfig(map[string]string, []string) error {
	return errors.New("database secret should not leak")
}

func TestAIConfigWriteAndResetErrorsAreReported(t *testing.T) {
	s, db := aiConfigServer(t)
	seedAI(t, db)
	s.Store = failingAtomicAIStore{db}
	for _, handler := range []http.HandlerFunc{s.handleSetAIConfig, s.handleDeleteAIConfig} {
		w := invokeAI(t, handler, `{"model":"new-model"}`)
		if w.Code != 500 || strings.Contains(w.Body.String(), "database secret") {
			t.Fatal("write failure hidden or leaked", w.Code, w.Body.String())
		}
		got, _ := db.GetConfig("ai.model")
		if got != "example-model" {
			t.Fatal("failed change affected stored config")
		}
	}
	s.Store = struct{ store.Store }{db}
	w := invokeAI(t, s.handleSetAIConfig, `{"model":"new-model"}`)
	if w.Code != 501 {
		t.Fatal("non-atomic fallback allowed", w.Code)
	}
}

type aiRoundTrip func(*http.Request) (*http.Response, error)

func (f aiRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type aiTimeout struct{}

func (aiTimeout) Error() string   { return "upstream-secret" }
func (aiTimeout) Timeout() bool   { return true }
func (aiTimeout) Temporary() bool { return true }

type partialAIResponse struct{}

func (partialAIResponse) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
func (partialAIResponse) Close() error             { return nil }

type timeoutAIResponse struct{}

func (timeoutAIResponse) Read([]byte) (int, error) { return 0, aiTimeout{} }
func (timeoutAIResponse) Close() error             { return nil }

func TestAIConnectionClassifiesFailuresWithoutLeakingSecrets(t *testing.T) {
	for _, tc := range []struct {
		name           string
		status         int
		body, category string
	}{
		{"success", 200, `{"choices":[{"message":{"content":"OK"}}]}`, "success"},
		{"auth", 401, `{"error":{"message":"saved-key-secret-12345"}}`, "authentication"},
		{"auth-large", 401, strings.Repeat("x", (64<<10)+1), "authentication"},
		{"forbidden", 403, `secret`, "authentication"},
		{"model", 400, `{"error":{"code":"model_not_found","message":"upstream-secret"}}`, "model"},
		{"missing", 404, `secret`, "model"},
		{"quota", 429, `secret`, "upstream"},
		{"unavailable", 503, `secret`, "upstream"},
		{"invalid", 200, `{"choices":[{}]}`, "response"},
		{"malformed", 200, `invalid upstream-secret`, "response"},
		{"large", 200, strings.Repeat("x", (64<<10)+1), "response"},
		{"network", 0, "", "network"},
		{"timeout", 0, "", "timeout"},
		{"incomplete", 200, "", "response"},
		{"body-timeout", 200, "", "timeout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := aiConfigServer(t)
			seedAI(t, db)
			calls := 0
			s.AIHTTPClient = &http.Client{Transport: aiRoundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer saved-key-secret-12345" {
					t.Error("wrong model request")
				}
				deadline, ok := r.Context().Deadline()
				if !ok || time.Until(deadline) > 11*time.Second {
					t.Error("test request has no bounded deadline")
				}
				if tc.name == "timeout" {
					return nil, aiTimeout{}
				}
				if tc.name == "network" {
					return nil, errors.New("upstream-secret")
				}
				var body io.ReadCloser = io.NopCloser(strings.NewReader(tc.body))
				if tc.name == "incomplete" {
					body = partialAIResponse{}
				}
				if tc.name == "body-timeout" {
					body = timeoutAIResponse{}
				}
				return &http.Response{StatusCode: tc.status, Header: make(http.Header), Body: body}, nil
			})}
			masked := maskSecret("saved-key-secret-12345")
			raw, _ := json.Marshal(map[string]string{"api_key": masked})
			w := invokeAI(t, s.handleTestAIConfig, string(raw))
			if w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
			var result struct {
				OK       bool   `json:"ok"`
				Category string `json:"category"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if result.Category != tc.category || result.OK != (tc.category == "success") || calls != 1 {
				t.Fatal("unexpected connection result", w.Body.String(), calls)
			}
			for _, secret := range []string{"saved-key-secret-12345", "upstream-secret"} {
				if strings.Contains(w.Body.String(), secret) {
					t.Fatal("test response leaked a secret")
				}
			}
			got, _ := db.GetConfig("ai.model")
			if got != "example-model" {
				t.Fatal("test modified configuration")
			}
		})
	}
}

func TestAIConnectionNeverFollowsRedirects(t *testing.T) {
	s, db := aiConfigServer(t)
	seedAI(t, db)
	calls := 0
	s.AIHTTPClient = &http.Client{Transport: aiRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"https://other.example/collect"}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})}
	w := invokeAI(t, s.handleTestAIConfig, `{}`)
	if calls != 1 || !strings.Contains(w.Body.String(), `"category":"upstream"`) {
		t.Fatal("redirect followed", calls, w.Body.String())
	}
}

func TestAIConnectionMissingKeyMakesNoRequest(t *testing.T) {
	s, _ := aiConfigServer(t)
	calls := 0
	s.AIHTTPClient = &http.Client{Transport: aiRoundTrip(func(*http.Request) (*http.Response, error) { calls++; return nil, context.Canceled })}
	w := invokeAI(t, s.handleTestAIConfig, `{}`)
	if w.Code != 400 || calls != 0 {
		t.Fatal("missing config called model", w.Code, calls)
	}
	unauthorized := httptest.NewRecorder()
	s.Handler().ServeHTTP(unauthorized, httptest.NewRequest(http.MethodPost, "/api/admin/config/ai/test", strings.NewReader(`{}`)))
	if unauthorized.Code != 401 || calls != 0 {
		t.Fatal("connection test lacks authentication", unauthorized.Code, calls)
	}
}

func TestAIConnectionRequiresAdministrator(t *testing.T) {
	s, db := aiConfigServer(t)
	u, err := db.CreateUserFull("ai-member", "", "Member", "unused-hash", store.RoleMember)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateUserStatus(u.ID, store.StatusActive); err != nil {
		t.Fatal(err)
	}
	token, err := auth.CreateSession(db, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	s.AIHTTPClient = &http.Client{Transport: aiRoundTrip(func(*http.Request) (*http.Response, error) { calls++; return nil, context.Canceled })}
	r := httptest.NewRequest(http.MethodPost, "/api/admin/config/ai/test", strings.NewReader(`{"api_key":"dummy-test-key"}`))
	r.AddCookie(&http.Cookie{Name: "session", Value: token})
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusForbidden || calls != 0 {
		t.Fatalf("member invoked admin model test: status=%d calls=%d", w.Code, calls)
	}
}
