package sqlite_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestSQLiteSendRateLimiter(t *testing.T) {
	db := openTestDB(t)
	u, err := db.CreateUser("rate-user", "Rate")
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateBot(u.ID, "shared", "ilink", "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	// Pin bucket timestamp into the future so no refill happens during this burst test.
	if ok, err := db.AcquireSendPermit(context.Background(), b.ID); err != nil || !ok {
		t.Fatalf("first permit failed: ok=%v err=%v", ok, err)
	}
	if _, err := db.Exec(`UPDATE bot_send_limits SET tokens=5,updated_at_ms=?`, time.Now().Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		ok, err := db.AcquireSendPermit(context.Background(), b.ID)
		if err != nil || !ok {
			t.Fatalf("burst permit %d failed: ok=%v err=%v", i+1, ok, err)
		}
	}
	ok, err := db.AcquireSendPermit(context.Background(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("expected 6th burst permit to be rate-limited")
	}
}
