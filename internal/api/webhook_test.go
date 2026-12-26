package api

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/store"
)

const webhookURL = "https://example.com/private-payload?key=private-payload"
const webhookInput = `{"url":"` + webhookURL + `","events":["message.received","send.accepted"]}`

func TestWebhookAPIIsolationAndValidation(t *testing.T) {
	s, b, _ := setupBotSendEnv(t)
	owner := sendAPIOwner(t, s, b.UserID)
	path := "/api/bots/" + b.ID + "/webhooks"
	(sendAPIClient{handler: s.Handler()}).request(t, "GET", path, "", "", 401)
	owner.issue(t, "POST", b.ID).request(t, "POST", path, webhookInput, "", 401)
	for _, url := range []string{"http://example.com", "https://127.0.0.1", "https://[::1]", "https://user:password@example.com", "https://example.com/#fragment", "https://localhost", "https://10.1.0.1", "https://example.com:0", "https://example.com:65536", "https://example.com:"} {
		owner.request(t, "POST", path, strings.Replace(webhookInput, webhookURL, url, 1), "", 400)
	}
	for _, body := range []string{webhookInput + "{}", strings.Replace(webhookInput, "send.accepted", "message.received", 1), strings.Replace(webhookInput, "send.accepted", "unknown", 1), `{"url":"https://example.com","events":[]}`, `{"url":"https://example.com","events":["send.failed"],"secret":"mine"}`} {
		owner.request(t, "POST", path, body, "", 400)
	}
	created := owner.request(t, "POST", path, webhookInput, "", 200)
	id, secret := created["id"].(string), created["secret"].(string)
	if id == "" || len(secret) < 32 || created["bot_id"] != b.ID || created["enabled"] != true || created["url"] != "https://example.com" {
		t.Fatal("expected a one-time secret and masked origin")
	}
	list := owner.request(t, "GET", path, "", "", 200)["items"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["secret"] != nil || list[0].(map[string]any)["url"] != "https://example.com" {
		t.Fatal("unexpected public subscription fields")
	}
	user, err := s.Store.CreateUser("observer", "Observer")
	if err != nil {
		t.Fatal(err)
	}
	other := sendAPIOwner(t, s, user.ID)
	second, err := s.Store.CreateBot(user.ID, "other", b.Provider, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	otherPath := "/api/bots/" + second.ID + "/webhooks"
	other.request(t, "GET", path, "", "", 404)
	other.request(t, "POST", path, webhookInput, "", 404)
	for _, p := range []string{path + "/" + id, otherPath + "/" + id} {
		other.request(t, "GET", p+"/deliveries", "", "", 404)
		other.request(t, "PUT", p, `{"enabled":false}`, "", 404)
		other.request(t, "DELETE", p, "", "", 404)
	}

	entry := path + "/" + id
	owner.request(t, "PUT", entry, `{}`, "", 400)
	owner.request(t, "PUT", entry, `{"enabled":false}`, "", 200)
	owner.request(t, "PUT", entry, `{"enabled":true}`, "", 200)
	for i := 1; i < 10; i++ {
		res := owner.request(t, "POST", path, webhookInput, "", 200)
		if res["secret"] == secret {
			t.Fatal("reused subscription secret")
		}
	}
	owner.request(t, "POST", path, webhookInput, "", 409)
	owner.request(t, "DELETE", entry, "", "", 200)
	owner.request(t, "GET", entry+"/deliveries", "", "", 404)
	owner.request(t, "DELETE", entry, "", "", 404)
	owner.request(t, "POST", path, webhookInput, "", 200)
}

type webhookTransport func(*http.Request) (*http.Response, error)

func (f webhookTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestWebhookSignedDeliveryAndRetry(t *testing.T) {
	s, b, _ := setupBotSendEnv(t)
	owner := sendAPIOwner(t, s, b.UserID)
	path := "/api/bots/" + b.ID + "/webhooks"
	hook := owner.request(t, "POST", path, webhookInput, "", 200)
	secret := hook["secret"].(string)
	entry := path + "/" + hook["id"].(string)
	repo := s.Store.(store.WebhookStore)
	m := &store.Message{BotID: b.ID, Direction: "inbound", FromUserID: "alice", ContextToken: "alice-ctx",
		ItemList: json.RawMessage(`[{"type":"text","text":"private-payload 你好 <>&","ref_msg":{"title":"sensitive"}},{"type":"image","media":{"url":"sensitive","aes_key":"sensitive","file_size":7}}]`)}
	saved, err := s.Store.SaveMessage(m)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	d, err := repo.ClaimWebhook(now)
	if err != nil {
		t.Fatal(err)
	}
	var firstBody []byte
	calls := 0
	client := &http.Client{Transport: webhookTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.Method != "POST" || r.URL.String() != webhookURL || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("X-Webot-Event-Id") != d.EventID {
			t.Fatal("invalid outgoing webhook request")
		}
		stamp := r.Header.Get("X-Webot-Timestamp")
		at, err := strconv.ParseInt(stamp, 10, 64)
		if err != nil || at < now || at > time.Now().Unix() {
			t.Fatal("bad webhook timestamp")
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(append([]byte(stamp+"."), body...))
		if r.Header.Get("X-Webot-Signature") != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
			t.Fatal("invalid signature")
		}
		for _, private := range []string{"sensitive", secret, "alice-ctx"} {
			if bytes.Contains(body, []byte(private)) || strings.Contains(r.Header.Get("Authorization"), private) {
				t.Fatal("leaked sensitive data")
			}
		}
		var event webhookEvent
		if json.Unmarshal(body, &event) != nil || event.BotID != b.ID || event.ID != d.EventID || event.Event != "message.received" || event.CreatedAt != d.CreatedAt {
			t.Fatal("incorrect event envelope")
		}
		var data struct {
			ID     string `json:"message_id"`
			Sender string `json:"sender_id"`
			Items  []struct {
				Text     string
				FileSize int `json:"file_size"`
			} `json:"items"`
		}
		if json.Unmarshal(event.Data, &data) != nil || data.ID != strconv.FormatInt(saved.ID, 10) || data.Sender != "alice" || len(data.Items) != 2 || data.Items[0].Text != "private-payload 你好 <>&" || data.Items[1].FileSize != 7 {
			t.Fatal("unexpected message payload")
		}
		code := 204
		if calls == 1 {
			code = 429
			firstBody = body
		} else if !bytes.Equal(firstBody, body) {
			t.Fatal("retry changed signed payload")
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader("private-payload"))}, nil
	})}
	if err = repo.FinishWebhook(d, now, postWebhook(t.Context(), client, d)); err != nil {
		t.Fatal(err)
	}
	if _, err = repo.ClaimWebhook(now + 9); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("retried early")
	}
	retry, err := repo.ClaimWebhook(now + 10)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.FinishWebhook(retry, now+10, postWebhook(t.Context(), client, retry)); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatal("unexpected callback count")
	}
	list := owner.request(t, "GET", entry+"/deliveries", "", "", 200)["items"].([]any)
	if len(list) != 1 {
		t.Fatal("unexpected history length")
	}
	log := list[0].(map[string]any)
	if log["status"] != "delivered" || log["http_status"] != float64(204) || log["attempts"] != float64(2) || log["event_id"] != d.EventID || log["data"] != nil || log["secret"] != nil || log["url"] != nil {
		t.Fatal("unexpected delivery history")
	}
}

func TestWebhookDurableSendEvents(t *testing.T) {
	s, b, _ := setupBotSendEnv(t)
	owner := sendAPIOwner(t, s, b.UserID)
	client := owner.issue(t, "POST", b.ID)
	root := "/api/bots/" + b.ID
	owner.request(t, "POST", root+"/webhooks", `{"url":"https://example.com/notify","events":["send.accepted","send.failed"]}`, "", 200)
	client.request(t, "POST", sendAPIPath, sendTestBody, "", 200)
	receipt := client.request(t, "POST", sendAPIPath, sendTestBody, "unique-notice", 200)
	client.request(t, "POST", sendAPIPath, sendTestBody, "unique-notice", 200)
	queued := client.request(t, "POST", sendJobsPath, sendTestBody, "pending-notice", 202)
	owner.request(t, "DELETE", root+"/send-token", "", "", 200)
	expected := map[string]string{receipt["job_id"].(string): "send.accepted", queued["job_id"].(string): "send.failed"}
	repo := s.Store.(store.WebhookStore)
	now := time.Now().Unix()
	for len(expected) > 0 {
		d, err := repo.ClaimWebhook(now)
		if err != nil {
			t.Fatal(err)
		}
		var data map[string]any
		if json.Unmarshal(d.Data, &data) != nil || len(data) != 4 || data["job_id"] == nil || expected[data["job_id"].(string)] != d.Event || data["status"] != strings.TrimPrefix(d.Event, "send.") || data["attempts"] == nil || data["http_status"] == nil {
			t.Fatal("unexpected send event metadata")
		}
		delete(expected, data["job_id"].(string))
		if err = repo.FinishWebhook(d, now, 400); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := repo.ClaimWebhook(now + 120); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("untracked or duplicate sends generated events, or a permanent error retried")
	}
}
