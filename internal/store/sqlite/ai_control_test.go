package sqlite_test

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

func TestAIControlStateReopenAndCAS(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ai_control.db")
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ok, err := db.SaveAIControlState(0, json.RawMessage(`{"marker":"kept"}`))
	if err != nil || !ok {
		t.Fatalf("initial save failed: ok=%v err=%v", ok, err)
	}
	// Stale version fails CAS
	ok, err = db.SaveAIControlState(0, json.RawMessage(`{"marker":"conflict"}`))
	if err != nil || ok {
		t.Fatalf("expected CAS conflict, got ok=%v err=%v", ok, err)
	}
	// Next version succeeds
	ok, err = db.SaveAIControlState(1, json.RawMessage(`{"marker":"v2"}`))
	if err != nil || !ok {
		t.Fatalf("v2 save failed: ok=%v err=%v", ok, err)
	}
	db.Close()

	db, err = sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	v, b, err := db.LoadAIControlState()
	if err != nil || v != 2 || string(b) != `{"marker":"v2"}` {
		t.Fatalf("reopen lost snapshot: v=%d payload=%s err=%v", v, b, err)
	}
}
