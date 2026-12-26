package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// This optional integration exercises the shipped CLI, rather than importing a
// fake connect function. Only provider probes are replaced with failing local
// executables; pairing, device credentials, persistence and WebSocket are real.
func TestAIControlOneCommandConnectCLI(t *testing.T) {
	if os.Getenv("WEBOT_AI_CROSS_TEST") != "1" {
		t.Skip("set WEBOT_AI_CROSS_TEST=1 after building agent to test the actual connect CLI")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(root, "agent/dist/src/cli.js")); err != nil {
		t.Fatal("build agent before enabling the connect CLI integration: ", err)
	}
	env, b, _, _ := aiAPIFixture(t)
	resp := doJSON(t, env.ts, http.MethodPost, "/api/ai-control/pairings", map[string]any{
		"bot_id": b.ID, "connection_token": true,
	}, withCookie(env.cookie))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create owner connection ticket: HTTP %d", resp.StatusCode)
	}
	created := decodeJSON(t, resp)
	pairing := created["pairing"].(map[string]any)
	if pairing["connection_token"] != true {
		t.Fatal("connection ticket mode missing")
	}
	fixture, _ := json.Marshal(map[string]any{
		"server": env.ts.URL, "bot_id": b.ID, "session": env.cookie.Value,
		"code": created["code"], "expires_at": pairing["expires_at"], "pairing_id": pairing["id"],
	})
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", filepath.Join(root, "tests/ai-control/connect-cli.mjs"))
	cmd.Dir = root
	cmd.Stdin = bytes.NewReader(fixture)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("actual connect CLI failed: %v\n%s", err, output)
	}
	t.Logf("%s", output)
}
