package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/openilink/openilink-hub/internal/storage"
	"github.com/openilink/openilink-hub/internal/store"
)

func TestMessageAndMediaAccountBoundaries(t *testing.T) {
	s, db, other, owner, _, u := newRouterTestServer(t)
	b, err := db.CreateBot(u.ID, "me", "ilink", "device", nil)
	if err != nil {
		t.Fatal(err)
	}
	secret := json.RawMessage(`{"secret":"hidden-value"}`)
	_, err = db.SaveMessage(&store.Message{
		BotID: b.ID, Direction: "inbound", FromUserID: "visitor", ContextToken: "hidden-value",
		MediaKeys: secret, Raw: &secret,
		ItemList: json.RawMessage(`[{"type":"text","text":"hello","media":{"aes_key":"hidden-value"}},{"type":"file","file_name":"notes.txt","url":"hidden-value"}]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	fs, err := storage.NewFS(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	s.ObjectStore = fs
	media, err := fs.Put(t.Context(), b.ID+"/folder/report.txt", "text/plain", []byte("my media"))
	if err != nil {
		t.Fatal(err)
	}
	history := "/api/bots/" + b.ID + "/messages"
	channel := "/api/v1/channels/media?bot=" + b.ID + "&eqp=1&aes=2"
	get := func(cookie *http.Cookie, path string, want int) string {
		t.Helper()
		res := doRouterReq(s, cookie, "GET", path, "")
		if res.Code != want || !strings.Contains(res.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("GET %s = %d, cache %s", path, res.Code, res.Header().Get("Cache-Control"))
		}
		return res.Body.String()
	}
	body := get(owner, history, 200)
	if strings.Contains(body, "hidden-value") || !strings.Contains(body, "hello") || !strings.Contains(body, "notes.txt") {
		t.Fatal("unexpected message history fields")
	}
	if get(owner, media, 200) != "my media" {
		t.Fatal("missing owned media")
	}
	get(other, history, 404)
	get(other, media, 401)
	get(other, channel, 401)
	if err := db.UpdateUserStatus(u.ID, store.StatusDisabled); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{history, media, channel} {
		get(nil, path, 401)
		get(owner, path, 403)
	}
}

func TestResolveBindingRejectsMismatchedAndDisabledAccounts(t *testing.T) {
	s, b, _ := setupBotSendEnv(t)
	other, err := s.Store.CreateUser("binding-other", "Other")
	if err != nil {
		t.Fatal(err)
	}
	original := json.RawMessage(`{"bot_id":"device1","ilink_user_id":"wechat1","bot_token":"initial"}`)
	created, isNew, err := s.resolveBinding(original, b.UserID)
	if err != nil || !isNew {
		t.Fatalf("create: %v", err)
	}
	newDevice := json.RawMessage(`{"bot_id":"device2","ilink_user_id":"wechat1","bot_token":"new"}`)
	unrelated := json.RawMessage(`{"bot_id":"device1","ilink_user_id":"wechat2","bot_token":"unrelated"}`)
	for _, tc := range []struct {
		data json.RawMessage
		user string
	}{
		{unrelated, ""}, {unrelated, b.UserID}, {original, other.ID}, {newDevice, other.ID},
	} {
		if _, _, err = s.resolveBinding(tc.data, tc.user); err == nil {
			t.Fatal("accepted mismatched owner")
		}
	}
	if err := s.Store.UpdateUserStatus(b.UserID, store.StatusDisabled); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.resolveBinding(newDevice, ""); err == nil {
		t.Fatal("allowed disabled account")
	}
	unchanged, err := s.Store.GetBot(created.ID)
	if err != nil || string(unchanged.Credentials) != string(original) {
		t.Fatal("changed credentials without authorization")
	}
	if err := s.Store.UpdateUserStatus(b.UserID, store.StatusActive); err != nil {
		t.Fatal(err)
	}
	next, isNew, err := s.resolveBinding(newDevice, "")
	if err != nil || isNew || next.ID != created.ID || next.UserID != b.UserID || next.ProviderID != "device2" {
		t.Fatalf("rebind: %v", err)
	}
}
