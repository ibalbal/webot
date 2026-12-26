package sqlite_test

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

func TestSQLiteBackupRestorePreservesDeliverySafety(t *testing.T) {
	db := openTestDB(t)
	u, err := db.CreateUser("recovery-user", "Recovery")
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateBot(u.ID, "bot", "ilink", "p1", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	_, created, err := db.ReserveSendJob(&store.SendJob{
		ID: "sj-backup", InstallationID: b.ID, BotID: b.ID,
		KeyHash: "k1", Fingerprint: "fp1", Payload: json.RawMessage(`{"content":"hi"}`),
		CreatedAt: now, AvailableAt: now, ExpiresAt: now + 3600,
	})
	if err != nil || !created {
		t.Fatalf("reserve failed: created=%v err=%v", created, err)
	}

	backup := filepath.Join(t.TempDir(), "recovered.db")
	if _, err := db.Exec(`VACUUM main INTO ?`, backup); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateBotDisplayName(b.ID, "after-backup"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM send_jobs WHERE id=?`, "sj-backup"); err != nil {
		t.Fatal(err)
	}

	restored, err := sqlite.Open(backup)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()

	var integrity string
	if err := restored.QueryRow(`PRAGMA quick_check`).Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("restored database is corrupt: %v", err)
	}
	j, err := restored.GetSendJob("sj-backup")
	if err != nil || j.Status != "queued" || string(j.Payload) != `{"content":"hi"}` {
		t.Fatalf("restored job mismatch: %+v err=%v", j, err)
	}
}
