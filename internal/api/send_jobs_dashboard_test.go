package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/openilink/openilink-hub/internal/auth"
	"github.com/openilink/openilink-hub/internal/store"
)

func TestSendJobDashboardPaginationAndIsolation(t *testing.T) {
	s, b, _ := setupBotSendEnv(t)
	for _, key := range []string{"one", "two", "three"} {
		status, _, err := s.enqueueBotSendJob(context.Background(), b.ID, key, sendRequest{To: "alice", Content: "private-payload"})
		if err != nil || status != "queued" {
			t.Fatalf("enqueue %s: status=%s err=%v", key, status, err)
		}
	}
	session, err := auth.CreateSession(s.Store, b.UserID)
	if err != nil {
		t.Fatal(err)
	}
	get := func(path, session string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		if session != "" {
			r.AddCookie(&http.Cookie{Name: "session", Value: session})
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		return w
	}
	path := "/api/bots/" + b.ID + "/send-jobs"
	w := get(path+"?limit=2&status=queued", session)
	var page struct {
		Items []map[string]any `json:"items"`
		Next  string           `json:"next_cursor"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || w.Code != 200 || len(page.Items) != 2 || page.Next == "" {
		t.Fatalf("page: %d %s", w.Code, w.Body.String())
	}
	firstIDs := map[string]bool{}
	for _, item := range page.Items {
		firstIDs[item["id"].(string)] = true
	}
	for _, secret := range []string{"private-payload", "key_hash", "fingerprint", "lease_until", "owner", "\"payload\""} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("dashboard leaked %s", secret)
		}
	}
	w = get(path+"?limit=2&status=queued&cursor="+url.QueryEscape(page.Next), session)
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || len(page.Items) != 1 || page.Next != "" || firstIDs[page.Items[0]["id"].(string)] {
		t.Fatalf("pagination repeated or lost tasks: %s", w.Body.String())
	}
	w = get(path+"?status=accepted", session)
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || w.Code != 200 || len(page.Items) != 0 {
		t.Fatal("status filter ignored")
	}
	for _, query := range []string{"?limit=0", "?limit=101", "?limit=nope", "?status=bogus", "?cursor=bogus"} {
		if w := get(path+query, session); w.Code != 400 {
			t.Fatalf("invalid query accepted: %s %d", query, w.Code)
		}
	}
	if w := get(path, ""); w.Code != 401 {
		t.Fatal("dashboard allowed unauthenticated access")
	}
	other, err := s.Store.CreateUser("unrelated-owner", "Unrelated")
	if err != nil {
		t.Fatal(err)
	}
	otherSession, err := auth.CreateSession(s.Store, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if w := get(path, otherSession); w.Code != 404 {
		t.Fatal("other user read bot tasks")
	}
	jobs, err := s.Store.(store.SendJobStore).ListSendJobs(b.ID, "", 0, "", 10)
	if err != nil || len(jobs) != 3 {
		t.Fatal(err)
	}
	for _, job := range jobs {
		if string(job.Payload) != "{}" {
			t.Fatal("listing loaded private payload")
		}
	}
}
