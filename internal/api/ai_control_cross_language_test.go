package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/aicontrol"
	"github.com/openilink/openilink-hub/internal/auth"
	"github.com/openilink/openilink-hub/internal/config"
	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

// This optional test runs the real Go HTTP/WebSocket API against the built
// TypeScript Runtime and Transport. Only the model and WeChat notifier are fake.
// Run after `cd agent && npm ci && npm run build` with WEBOT_AI_CROSS_TEST=1.
func TestAIControlCrossLanguageRuntime(t *testing.T) {
	if os.Getenv("WEBOT_AI_CROSS_TEST") != "1" {
		t.Skip("set WEBOT_AI_CROSS_TEST=1 after building agent to run the two-runtime integration")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(root, "agent/dist/src/transport.js")); err != nil {
		t.Fatal("build agent before enabling cross-language integration: ", err)
	}
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "cross-language.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	u, err := db.CreateUser("cross-owner", "Cross Owner")
	if err != nil {
		t.Fatal(err)
	}
	other, err := db.CreateUser("cross-other", "Other Owner")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{u.ID, other.ID} {
		if err = db.UpdateUserStatus(id, store.StatusActive); err != nil {
			t.Fatal(err)
		}
	}
	session, err := auth.CreateSession(db, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	otherSession, err := auth.CreateSession(db, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	bot, err := db.CreateBot(u.ID, "Cross Test", "mock", "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if err = db.UpdateBotAIControlEnabled(bot.ID, true); err != nil {
		t.Fatal(err)
	}
	bot, err = db.GetBot(bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := aicontrol.New(db, func(context.Context, aicontrol.Notification) (string, string, error) {
		return "accepted", "fake-wechat-receipt", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Store: db, Config: &config.Config{RPOrigin: "http://localhost"}}
	srv.aiControlOnce.Do(func() { srv.aiControlService = svc })
	production := srv.Handler()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /test/chat", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Source, Text, Sender string
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if request.Sender == "" {
			request.Sender = "wx-cross-owner"
		}
		if err := svc.HandleMessage(bot, request.Sender, "text", request.Text, request.Source, 0); err != nil {
			w.WriteHeader(http.StatusConflict)
			return
		}
		aiJSON(w, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /test/stale-epoch", func(w http.ResponseWriter, r *http.Request) {
		var request struct{ Device, Epoch string }
		_ = json.NewDecoder(r.Body).Decode(&request)
		err := svc.Receive(request.Device, request.Epoch, aicontrol.Envelope{V: 1, Type: "heartbeat", EventID: "obsolete-heartbeat", DeviceID: request.Device, Epoch: request.Epoch, Data: json.RawMessage(`{}`)})
		aiJSON(w, map[string]bool{"rejected": err != nil})
	})
	mux.Handle("/", production)
	ts := httptest.NewServer(mux)
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	workerDone := make(chan struct{})
	go func() { defer close(workerDone); svc.Run(ctx) }()
	defer func() { cancel(); <-workerDone }()
	fixture, _ := json.Marshal(map[string]string{"server": ts.URL, "bot_id": bot.ID, "session": session, "other_session": otherSession, "sender": "wx-cross-owner"})
	cmd := exec.CommandContext(ctx, "node", filepath.Join(root, "tests/ai-control/cross-language.mjs"))
	cmd.Dir = root
	cmd.Stdin = bytes.NewReader(fixture)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("cross-language process: %v\n%s", err, output)
	}
	t.Logf("%s", output)
}
