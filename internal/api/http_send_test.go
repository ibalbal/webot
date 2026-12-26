package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openilink/openilink-hub/internal/auth"
	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

type sendAPIClient struct {
	handler http.Handler
	session string
	token   string
}

func (c sendAPIClient) request(t *testing.T, method, path, body, key string, want int) map[string]any {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if c.session != "" {
		r.AddCookie(&http.Cookie{Name: "session", Value: c.session})
	}
	if c.token != "" {
		r.Header.Set("Authorization", "Bearer "+c.token)
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	c.handler.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s: got HTTP %d, want %d", method, path, w.Code, want)
	}
	for _, private := range []string{c.token, key, "private-payload", "alice-ctx", "key_hash", "token_hash", "fingerprint", "lease_until", `"payload"`} {
		if private != "" && strings.Contains(w.Body.String(), private) {
			t.Fatalf("%s %s exposed a private field", method, path)
		}
	}
	var response map[string]any
	if w.Body.Len() > 0 && w.Code < 400 {
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatalf("%s %s: invalid JSON: %v", method, path, err)
		}
	}
	return response
}

func sendAPIOwner(t *testing.T, s *Server, userID string) sendAPIClient {
	t.Helper()
	session, err := auth.CreateSession(s.Store, userID)
	if err != nil {
		t.Fatal(err)
	}
	return sendAPIClient{handler: s.Handler(), session: session}
}

func (c sendAPIClient) issue(t *testing.T, method, botID string) sendAPIClient {
	t.Helper()
	res := c.request(t, method, "/api/bots/"+botID+"/send-token", "", "", 200)
	token, _ := res["token"].(string)
	if token == "" {
		t.Fatal("missing issued token")
	}
	return sendAPIClient{handler: c.handler, token: token}
}

const (
	sendAPIPath  = "/bot/v1/message/send"
	sendJobsPath = "/bot/v1/message/jobs"
	sendTestBody = `{"content":"private-payload","to":"alice"}`
)

func TestHTTPSendTokenLifecycleAndIsolation(t *testing.T) {
	s, b, p := setupBotSendEnv(t)
	owner := sendAPIOwner(t, s, b.UserID)
	path := "/api/bots/" + b.ID + "/send-token"
	otherUser, err := s.Store.CreateUser("other-sender", "Other")
	if err != nil {
		t.Fatal(err)
	}
	other := sendAPIOwner(t, s, otherUser.ID)
	for _, method := range []string{"GET", "POST", "PUT", "DELETE"} {
		other.request(t, method, path, "", "", 404)
	}
	if owner.request(t, "GET", path, "", "", 200)["enabled"] != false {
		t.Fatal("send token should not be issued implicitly")
	}
	owner.request(t, "POST", sendAPIPath, sendTestBody, "", 401)
	first := owner.issue(t, "POST", b.ID)
	first.request(t, "GET", path, "", "", 401)
	owner.request(t, "POST", path, "", "", 409)
	info := owner.request(t, "GET", path, "", "", 200)
	suffix, _ := info["suffix"].(string)
	if info["enabled"] != true || info["token"] != nil || suffix == "" || suffix == first.token || !strings.HasSuffix(first.token, suffix) {
		t.Fatal("expected enabled status and masked token metadata only")
	}
	current := owner.issue(t, "PUT", b.ID)
	first.request(t, "POST", sendAPIPath, sendTestBody, "", 401)
	current.request(t, "POST", sendAPIPath, sendTestBody, "", 200)
	owner.request(t, "DELETE", path, "", "", 200)
	current.request(t, "POST", sendAPIPath, sendTestBody, "", 401)
	if owner.request(t, "GET", path, "", "", 200)["enabled"] != false || len(p.messages) != 1 {
		t.Fatal("revoked token remained active or unauthorized send reached provider")
	}
}

func TestHTTPSendValidationAndIdempotency(t *testing.T) {
	s, b, p := setupBotSendEnv(t)
	client := sendAPIOwner(t, s, b.UserID).issue(t, "POST", b.ID)
	for _, body := range []string{`{"content":" "}`, `{"type":"bogus","content":"x"}`, sendTestBody + "{}"} {
		client.request(t, "POST", sendAPIPath, body, "", 400)
	}
	client.request(t, "POST", sendJobsPath, sendTestBody, strings.Repeat("k", 129), 400)
	const key = "payment-event-123"
	for _, path := range []string{sendAPIPath, "/bot/v1/messages/send"} {
		res := client.request(t, "POST", path, sendTestBody, key, 200)
		if res["status"] != "accepted" {
			t.Fatal("missing provider acceptance")
		}
	}
	client.request(t, "POST", sendAPIPath, `{"content":"changed","to":"alice"}`, key, 409)
	if len(p.messages) != 1 || p.messages[0].Text != "private-payload" || p.messages[0].Recipient != "alice" {
		t.Fatal("validation or idempotency failed to protect provider call")
	}
}

func TestHTTPSendJobsIsolationAndRevocation(t *testing.T) {
	s, b, p := setupBotSendEnv(t)
	owner := sendAPIOwner(t, s, b.UserID)
	client := owner.issue(t, "POST", b.ID)
	second, err := s.Store.CreateBot(b.UserID, "Second", b.Provider, "", b.Credentials)
	if err != nil {
		t.Fatal(err)
	}
	other := owner.issue(t, "POST", second.ID)
	queued := client.request(t, "POST", sendJobsPath, sendTestBody, "queue-key-123", 202)
	id, _ := queued["job_id"].(string)
	if id == "" || queued["status"] != "queued" {
		t.Fatal("missing queued job receipt")
	}
	path := sendJobsPath + "/" + id
	other.request(t, "GET", path, "", "", 404)
	if client.request(t, "GET", path, "", "", 200)["status"] != "queued" {
		t.Fatal("owner token could not query queued job")
	}
	owner.request(t, "DELETE", "/api/bots/"+b.ID+"/send-token", "", "", 200)
	client.request(t, "GET", path, "", "", 401)
	startTestSendWorker(t, s)
	awaitJob(t, s.Store.(store.SendJobStore), id, "failed")
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.messages) != 0 {
		t.Fatal("worker sent a queued message after revocation")
	}
}

func TestHTTPSendDefaultRecipientAndMedia(t *testing.T) {
	s, b, p := setupBotSendEnv(t)
	// Use iLink's recipient policy with the in-process audit provider.
	if _, err := s.Store.(*sqlite.DB).Exec("UPDATE bots SET provider='ilink' WHERE id=?", b.ID); err != nil {
		t.Fatal(err)
	}
	client := sendAPIOwner(t, s, b.UserID).issue(t, "POST", b.ID)
	client.request(t, "POST", sendAPIPath, `{"content":"private-payload","to":"no-context"}`, "", 409)
	client.request(t, "POST", sendAPIPath, `{"content":"private-payload"}`, "notice-1", 200)
	for _, body := range []string{
		`{"type":"file","base64":"???"}`,
		`{"type":"image","url":"http://127.0.0.1/test"}`,
		`{"type":"image","url":"https://example.com","base64":"aGk="}`,
		`{"type":"text","content":"private-payload","recipient":"not-to"}`,
	} {
		client.request(t, "POST", sendJobsPath, body, "", 400)
	}
	queued := client.request(t, "POST", sendJobsPath, `{"type":"file","base64":"aGk=","filename":"hi.txt"}`, "file-event-001", 202)
	id := queued["job_id"].(string)
	startTestSendWorker(t, s)
	awaitJob(t, s.Store.(store.SendJobStore), id, "accepted")
	res := client.request(t, "GET", sendJobsPath+"/"+id, "", "", 200)
	if res["status"] != "accepted" || res["attempts"] != float64(1) || res["http_status"] != float64(200) {
		t.Fatal("expected completed receipt")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.messages) != 2 || p.messages[0].Recipient != "alice" || p.messages[1].Recipient != "alice" || string(p.messages[1].Data) != "hi" || p.messages[1].FileName != "hi.txt" {
		t.Fatal("wrong recipient or media")
	}
}

func TestHTTPSendDisabledOwnerStopsWorker(t *testing.T) {
	s, b, p := setupBotSendEnv(t)
	client := sendAPIOwner(t, s, b.UserID).issue(t, "POST", b.ID)
	id := client.request(t, "POST", sendJobsPath, sendTestBody, "", 202)["job_id"].(string)
	if err := s.Store.UpdateUserStatus(b.UserID, store.StatusDisabled); err != nil {
		t.Fatal(err)
	}
	client.request(t, "POST", sendAPIPath, sendTestBody, "", 401)
	startTestSendWorker(t, s)
	awaitJob(t, s.Store.(store.SendJobStore), id, "failed")
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.messages) != 0 {
		t.Fatal("disabled owner could still send")
	}
}
