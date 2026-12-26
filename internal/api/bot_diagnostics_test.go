package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openilink/openilink-hub/internal/auth"
)

func TestBotDiagnosticsAreOwnerOnlyAndExcludeQueuePayloads(t *testing.T) {
	s, b, _ := setupBotSendEnv(t)
	status, _, err := s.enqueueBotSendJob(context.Background(), b.ID, "diagnostics-job", sendRequest{To: "alice", Content: "private-notification-body"})
	if err != nil || status != "queued" {
		t.Fatalf("enqueue: status=%s err=%v", status, err)
	}
	if err := s.Store.SetConfig("ai.api_key", "private-ai-secret"); err != nil {
		t.Fatal(err)
	}
	session, err := auth.CreateSession(s.Store, b.UserID)
	if err != nil {
		t.Fatal(err)
	}
	request := func(token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/api/bots/"+b.ID+"/diagnostics", nil)
		if token != "" {
			r.AddCookie(&http.Cookie{Name: "session", Value: token})
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		return w
	}
	w := request(session)
	var result struct {
		QueuesAvailable bool             `json:"queues_available"`
		Sends           map[string]int64 `json:"send_jobs"`
		AI              struct {
			Configured bool `json:"configured"`
		} `json:"ai"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != 200 || !result.QueuesAvailable || result.Sends["queued"] != 1 || !result.AI.Configured {
		t.Fatalf("diagnostics: %d %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("sensitive diagnostics may be cached")
	}
	for _, secret := range []string{"private-notification-body", "private-ai-secret", "key_hash", "fingerprint", "context_token", "lease_until", "\"payload\""} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("diagnostics leaked %s", secret)
		}
	}
	if request("").Code != 401 {
		t.Fatal("unauthenticated diagnostics allowed")
	}
	other, err := s.Store.CreateUser("diagnostics-other", "Other")
	if err != nil {
		t.Fatal(err)
	}
	otherSession, err := auth.CreateSession(s.Store, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if request(otherSession).Code != 404 {
		t.Fatal("another owner read diagnostics")
	}
}
