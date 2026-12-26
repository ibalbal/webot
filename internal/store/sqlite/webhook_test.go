package sqlite_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

func webhookDB(t *testing.T, events ...string) (*sqlite.DB, string, string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "webhooks.db")
	db, err := sqlite.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	u, err := db.CreateUser("observer", "Observer")
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateBot(u.ID, "test", "ilink", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.CreateWebhook(u.ID, &store.Webhook{ID: "hook", BotID: b.ID, URL: "https://example.com/path", Secret: "secret", Events: events}); err != nil {
		t.Fatal(err)
	}
	return db, b.ID, file
}

func TestWebhookMessageSnapshotAndRestart(t *testing.T) {
	db, botID, file := webhookDB(t, "message.received")
	external := int64(12)
	raw := json.RawMessage(`{"data":"sensitive"}`)
	m := store.Message{BotID: botID, Direction: "inbound", FromUserID: "alice", MessageID: &external, Raw: &raw, ContextToken: "sensitive",
		ItemList: json.RawMessage(`[{"type":"text","text":"hello"},{"type":"image","file_name":"cat.png","media":{"file_size":88,"url":"sensitive","aes_key":"sensitive","encrypt_query_param":"sensitive"}}]`)}
	save := func() {
		t.Helper()
		if _, err := db.SaveMessage(&m); err != nil {
			t.Fatal(err)
		}
	}
	save()
	m.ItemList = json.RawMessage(`[{"type":"text","text":"edited"}]`)
	save()
	external++
	m.GroupID = "group"
	save()
	external++
	m.GroupID = ""
	m.ItemList = json.RawMessage(`[{"type":"text","text":"兑换 sensitive"}]`)
	save()
	external++
	m.ItemList = json.RawMessage(`[{"type":"text","text":"private chat"}]`)
	if _, err := db.SaveAIControlState(0, json.RawMessage(`{"chat_modes":{"x":{"bot_id":"`+botID+`","sender_id":"alice"}}}`)); err != nil {
		t.Fatal(err)
	}
	save()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := sqlite.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	now := time.Now().Unix()
	d, err := reopened.ClaimWebhook(now)
	if err != nil {
		t.Fatal(err)
	}
	if d.Event != "message.received" || bytes.Contains(d.Data, []byte("sensitive")) || !bytes.Contains(d.Data, []byte("hello")) || !bytes.Contains(d.Data, []byte(`"file_size":88`)) {
		t.Fatal("unsafe or missing snapshot")
	}
	if _, err = reopened.ClaimWebhook(now); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("unexpected extra delivery: %v", err)
	}
	recovered, err := reopened.ClaimWebhook(now + 31)
	if err != nil || recovered.EventID != d.EventID || recovered.Attempts != 2 {
		t.Fatalf("failed lease recovery: %v", err)
	}
	if err = reopened.FinishWebhook(d, now+32, 200); err != nil {
		t.Fatal(err)
	}
	if err = reopened.FinishWebhook(recovered, now+33, 503); err != nil {
		t.Fatal(err)
	}
	if _, err = reopened.ClaimWebhook(now + 92); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("retry ran early")
	}
	last, err := reopened.ClaimWebhook(now + 93)
	if err != nil || last.Attempts != 3 {
		t.Fatalf("failed retry: %v", err)
	}
	if err = reopened.FinishWebhook(last, now+94, 503); err != nil {
		t.Fatal(err)
	}
	var status, data string
	if err = reopened.QueryRow("SELECT status,data FROM webhook_deliveries WHERE id=?", d.ID).Scan(&status, &data); err != nil || status != "failed" || data != "" {
		t.Fatal("terminal payload was not cleared")
	}
}

func TestWebhookCustomerJobAndOffline(t *testing.T) {
	db, botID, _ := webhookDB(t, "customer.created", "send.unknown", "bot.offline")
	now := time.Now().Unix()
	for range 2 {
		if _, err := db.UpsertCustomer(botID, "alice"); err != nil {
			t.Fatal(err)
		}
		if err := db.UpdateBotStatus(botID, "session_expired"); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := db.ReserveSendJob(&store.SendJob{ID: "job", BotID: botID, InstallationID: botID, KeyHash: "key", Fingerprint: "fp", Payload: json.RawMessage(`{"content":"private"}`), CreatedAt: now, AvailableAt: now, ExpiresAt: now + 120}); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.ClaimSendJob("job", "worker", now, now+30); err != nil || !ok {
		t.Fatal(err)
	}
	if ok, err := db.MarkSendJobSending("job", "worker", now); err != nil || !ok {
		t.Fatal(err)
	}
	if err := db.RecoverSendJobs(now + 31); err != nil {
		t.Fatal(err)
	}
	entries, err := db.WebhookDeliveries(botID, "hook")
	if err != nil || len(entries) != 3 {
		t.Fatalf("got %d events: %v", len(entries), err)
	}
	for i, event := range []string{"send.unknown", "bot.offline", "customer.created"} {
		if entries[i].Event != event {
			t.Fatalf("got %s want %s", entries[i].Event, event)
		}
	}
	if err = db.SetWebhookEnabled(botID, "hook", false); err != nil {
		t.Fatal(err)
	}
	if err = db.SetWebhookEnabled(botID, "hook", true); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ClaimWebhook(now + 40); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("re-enabling replayed cancelled events")
	}
}

func TestWebhookPrivateCommandsAndControlState(t *testing.T) {
	db, botID, _ := webhookDB(t, "message.received")
	save := func(items string) {
		t.Helper()
		r, err := db.SaveMessage(&store.Message{BotID: botID, FromUserID: "alice", Direction: "inbound", ItemList: json.RawMessage(items)})
		if err != nil || !r.Inserted {
			t.Fatalf("inbound message lost: %v", err)
		}
	}
	for _, items := range []string{
		`[{"type":"text","text":"  /ReDeEm secret"}]`,
		`[{"type":"file","file_name":"兑换 secret"}]`,
		`[{"type":"voice","text":"卡密：secret"}]`,
		`[{"type":"text","text":"hello"},{"type":"text","text":"/WEBOT secret"}]`,
		`[{"type":"text","text":"@AI secret"}]`,
	} {
		save(items)
	}
	for version, state := range []string{`{"chat_modes":{"mode":"broken"}}`, `{"chat_modes":"unreadable"}`, `{"chat_modes":{"mode":{"bot_id":"other","sender_id":"alice"}}}`, `{}`} {
		if ok, err := db.SaveAIControlState(int64(version), json.RawMessage(state)); err != nil || !ok {
			t.Fatalf("saving control state: %v", err)
		}
		save(`[{"type":"text","text":"hello"}]`)
	}
	entries, err := db.WebhookDeliveries(botID, "hook")
	if err != nil || len(entries) != 2 {
		t.Fatalf("expected only two non-private messages, got %d: %v", len(entries), err)
	}
}

func TestWebhookOwnershipDisableAndCleanup(t *testing.T) {
	db, botID, _ := webhookDB(t, "customer.created")
	b, err := db.GetBot(botID)
	if err != nil {
		t.Fatal(err)
	}
	other, err := db.CreateUser("other", "Other")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.CreateWebhook(other.ID, &store.Webhook{ID: "other", BotID: botID, URL: "https://example.com/", Events: []string{"customer.created"}}); err == nil {
		t.Fatal("accepted webhook for another owner's bot")
	}
	if _, err = db.UpsertCustomer(botID, "alice"); err != nil {
		t.Fatal(err)
	}
	if err = db.UpdateUserStatus(b.UserID, store.StatusDisabled); err != nil {
		t.Fatal(err)
	}
	if _, err = db.UpsertCustomer(botID, "bob"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	if _, err = db.ClaimWebhook(now); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("disabled owner could send callbacks")
	}
	if err = db.UpdateUserStatus(b.UserID, store.StatusActive); err != nil {
		t.Fatal(err)
	}
	d, err := db.ClaimWebhook(now)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.SetWebhookEnabled(botID, "hook", false); err != nil {
		t.Fatal(err)
	}
	if err = db.FinishWebhook(d, now, 503); err != nil {
		t.Fatal(err)
	}
	entries, err := db.WebhookDeliveries(botID, "hook")
	if err != nil || len(entries) != 1 || entries[0].Status != "cancelled" {
		t.Fatalf("disabled owner captured messages or stale retry overwrote cancellation: %v", err)
	}
	if err = db.SetWebhookEnabled(botID, "hook", true); err != nil {
		t.Fatal(err)
	}
	if _, err = db.UpsertCustomer(botID, "eve"); err != nil {
		t.Fatal(err)
	}
	now = time.Now().Unix()
	if err = db.CleanupWebhooks(now + 86400); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ClaimWebhook(now + 86401); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("expired webhook was claimed")
	}
	var exposed int
	if err = db.QueryRow("SELECT count(*) FROM webhook_deliveries WHERE data!=''").Scan(&exposed); err != nil || exposed != 0 {
		t.Fatal("terminal payloads retained")
	}
	if err = db.CleanupWebhooks(now + 9*86400); err != nil {
		t.Fatal(err)
	}
	if entries, err = db.WebhookDeliveries(botID, "hook"); err != nil || len(entries) != 0 {
		t.Fatal("expired audit data retained")
	}
}
