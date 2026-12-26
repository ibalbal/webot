package sqlite_test

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

func TestSendTokenLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokens.db")
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	b, err := db.CreateBot("owner", "test", "test", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.GetSendToken(b.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("new bot has a token: %v", err)
	}
	first := store.SendToken{BotID: b.ID, UserID: b.UserID, Hash: "first-hash", Suffix: "1234", CreatedAt: 1}
	if err := db.PutSendToken(&first, false); err != nil {
		t.Fatal(err)
	}
	next := store.SendToken{BotID: b.ID, UserID: b.UserID, Hash: "next-hash", Suffix: "5678", CreatedAt: 2}
	if err := db.PutSendToken(&next, false); !errors.Is(err, store.ErrSendTokenExists) {
		t.Fatalf("duplicate create: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got, err := reopened.GetSendToken(b.ID); err != nil || *got != first {
		t.Fatalf("wrong token after reopening: %+v, %v", got, err)
	}
	if err := reopened.PutSendToken(&next, true); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.FindSendToken(first.Hash); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("old token survived rotation: %v", err)
	}
	if got, err := reopened.FindSendToken(next.Hash); err != nil || *got != next {
		t.Fatalf("wrong token after rotation: %+v, %v", got, err)
	}
	if err := reopened.DeleteSendToken(b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.FindSendToken(next.Hash); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("revoked token persisted: %v", err)
	}
}

func TestSendTokenBotIsolation(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a, err := db.CreateBot("alice", "a", "test", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateBot("bob", "b", "test", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	token := store.SendToken{BotID: a.ID, UserID: b.UserID, Hash: "alice-hash"}
	if err := db.PutSendToken(&token, false); err == nil {
		t.Fatal("created a token with the wrong owner")
	}
	token.UserID = a.UserID
	if err := db.PutSendToken(&token, true); err != nil {
		t.Fatal(err)
	}
	other := store.SendToken{BotID: b.ID, UserID: b.UserID, Hash: token.Hash}
	if err := db.PutSendToken(&other, false); err == nil {
		t.Fatal("shared a token digest between two bots")
	}
	other.Hash = "bob-hash"
	if err := db.PutSendToken(&other, false); err != nil {
		t.Fatal(err)
	}
	invalid := store.SendToken{BotID: a.ID, UserID: b.UserID, Hash: "wrong-owner"}
	if err := db.PutSendToken(&invalid, true); err == nil {
		t.Fatal("rotated a token with the wrong owner")
	}
	if got, err := db.FindSendToken(token.Hash); err != nil || *got != token {
		t.Fatalf("failed rotation changed token: %+v, %v", got, err)
	}
	if err := db.DeleteBot(a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.GetSendToken(a.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("token survived bot deletion: %v", err)
	}
	if got, err := db.GetSendToken(b.ID); err != nil || *got != other {
		t.Fatalf("deleted another bot's token: %+v, %v", got, err)
	}
}

func TestSendTokenChangesCancelOnlyQueuedJobsForOldToken(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b, err := db.CreateBot("alice", "a", "test", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	token := store.SendToken{BotID: b.ID, UserID: b.UserID, Hash: "first"}
	if err := db.PutSendToken(&token, false); err != nil {
		t.Fatal(err)
	}
	queue := func(id, scope string) {
		t.Helper()
		_, created, err := db.ReserveSendJob(&store.SendJob{
			ID: id, BotID: b.ID, InstallationID: scope, KeyHash: id, Fingerprint: id,
			Payload: []byte(`{"content":"private"}`), CreatedAt: 1, AvailableAt: 1, ExpiresAt: 999,
		})
		if err != nil || !created {
			t.Fatalf("reserve %s: %v", id, err)
		}
	}
	check := func(id, status string) {
		t.Helper()
		j, err := db.GetSendJob(id)
		if err != nil || j.Status != status {
			t.Fatalf("expected %s to be %s, got %+v, %v", id, status, j, err)
		}
		if status == "failed" && (j.HTTPStatus != 403 || j.UpdatedAt <= 1 || string(j.Payload) != "{}" ||
			string(j.Response) != `{"ok":false,"error":"send token revoked"}`) {
			t.Fatalf("unexpected revoked receipt: %+v", j)
		}
	}
	queue("old", "http:first")
	queue("active", "http:first")
	queue("other-source", b.ID)
	if ok, err := db.ClaimSendJob("active", "worker", 2, 30); err != nil || !ok {
		t.Fatal("claim", err)
	}
	if ok, err := db.MarkSendJobSending("active", "worker", 3); err != nil || !ok {
		t.Fatal("mark sending", err)
	}
	invalid := store.SendToken{BotID: b.ID, UserID: "wrong-owner", Hash: "new"}
	if err := db.PutSendToken(&invalid, true); err == nil {
		t.Fatal("invalid rotation was accepted")
	}
	check("old", "queued")
	token.Hash = "second"
	if err := db.PutSendToken(&token, true); err != nil {
		t.Fatal(err)
	}
	check("old", "failed")
	queue("new", "http:second")
	if err := db.DeleteSendToken(b.ID); err != nil {
		t.Fatal(err)
	}
	check("new", "failed")
	check("active", "sending")
	check("other-source", "queued")
}
