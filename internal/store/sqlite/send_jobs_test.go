package sqlite_test

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

func TestSendJobsSurviveDatabaseReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restart.db")
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	u, err := db.CreateUser("restart-user", "Restart")
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateBot(u.ID, "restart", "test", "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	for _, id := range []string{"pending", "preparing", "sending"} {
		_, created, err := db.ReserveSendJob(&store.SendJob{
			ID: id, InstallationID: b.ID, BotID: b.ID, KeyHash: id, Fingerprint: id,
			Payload: json.RawMessage(`{"content":"saved"}`), CreatedAt: now, AvailableAt: now, ExpiresAt: now + 86400,
		})
		if err != nil || !created {
			t.Fatal("reserve failed", err)
		}
	}
	if ok, err := db.ClaimSendJob("preparing", "old-worker", now, now+10); err != nil || !ok {
		t.Fatal("claim failed", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.RecoverSendJobs(now + 11); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"pending", "preparing"} {
		j, err := db.GetSendJob(id)
		if err != nil || j.Status != "queued" || string(j.Payload) != `{"content":"saved"}` {
			t.Fatal("unsent job lost on restart")
		}
	}
	if ok, err := db.ClaimSendJob("sending", "new-worker", now+11, now+20); err != nil || !ok {
		t.Fatal("claim failed", err)
	}
	if ok, err := db.MarkSendJobSending("sending", "new-worker", now+12); err != nil || !ok {
		t.Fatal("send transition failed", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.RecoverSendJobs(now + 21); err != nil {
		t.Fatal(err)
	}
	j, err := db.GetSendJob("sending")
	if err != nil || j.Status != "unknown" {
		t.Fatal("crashed delivery was retried")
	}
}
