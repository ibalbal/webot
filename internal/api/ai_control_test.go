package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/openilink/openilink-hub/internal/aicontrol"
	"github.com/openilink/openilink-hub/internal/store"
)

func aiAPIFixture(t *testing.T) (*testEnv, *store.Bot, string, string) {
	t.Helper()
	env := setupTestEnv(t)
	b, e := env.store.CreateBot(env.user.ID, "AI test", "mock", "", json.RawMessage(`{}`))
	if e != nil {
		t.Fatal(e)
	}
	if e = env.store.UpdateBotAIControlEnabled(b.ID, true); e != nil {
		t.Fatal(e)
	}
	b, e = env.store.GetBot(b.ID)
	if e != nil {
		t.Fatal(e)
	}
	request := func(path string, body string, code int) map[string]any {
		t.Helper()
		r, _ := http.NewRequest("POST", env.ts.URL+path, strings.NewReader(body))
		r.AddCookie(env.cookie)
		r.Header.Set("Content-Type", "application/json")
		resp, e := http.DefaultClient.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		var v map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&v)
		if resp.StatusCode != code {
			t.Fatalf("%s: %d %#v", path, resp.StatusCode, v)
		}
		return v
	}
	p := request("/api/ai-control/pairings", `{"bot_id":"`+b.ID+`"}`, 200)
	claim := request("/agent/v1/pairings/claim", `{"code":"`+p["code"].(string)+`","name":"Mac","fingerprint":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`, 200)
	request("/agent/v1/pairings/complete", `{"pairing_id":"`+claim["pairing_id"].(string)+`","claim_token":"`+claim["claim_token"].(string)+`"}`, 202)
	pid := claim["pairing_id"].(string)
	request("/api/ai-control/pairings/"+pid+"/approve", `{}`, 200)
	complete := request("/agent/v1/pairings/complete", `{"pairing_id":"`+pid+`","claim_token":"`+claim["claim_token"].(string)+`"}`, 200)
	return env, b, complete["device_id"].(string), complete["device_token"].(string)
}

func TestAIControlNativeBearerWebSocketAndIsolation(t *testing.T) {
	env, b, device, token := aiAPIFixture(t)
	url := "ws" + strings.TrimPrefix(env.ts.URL, "http") + "/agent/v1/connect"
	headers := http.Header{"Authorization": []string{"Bearer " + token}}
	ws, resp, e := websocket.DefaultDialer.Dial(url, headers)
	if e != nil {
		if resp != nil {
			t.Fatalf("dial %v status %d", e, resp.StatusCode)
		}
		t.Fatal(e)
	}
	defer ws.Close()
	var welcome aicontrol.Envelope
	_ = ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	if e = ws.ReadJSON(&welcome); e != nil {
		t.Fatal(e)
	}
	if welcome.Type != "device.welcome" || welcome.DeviceID != device || welcome.Epoch == "" {
		t.Fatalf("welcome %#v", welcome)
	}
	hello := aicontrol.Envelope{V: 1, Type: "device.hello", EventID: "hello-one", DeviceID: device, Epoch: welcome.Epoch, Seq: 1, Data: json.RawMessage(`{"capabilities":{"codex":{"available":true,"supports_approval":true}},"workspaces":[{"alias":"repo","policy":"read-only"}]}`)}
	if e = ws.WriteJSON(hello); e != nil {
		t.Fatal(e)
	}
	var ack aicontrol.Envelope
	if e = ws.ReadJSON(&ack); e != nil {
		t.Fatal(e)
	}
	if ack.Type != "event.ack" {
		t.Fatalf("ACK %#v", ack)
	}
	if e = ws.ReadJSON(&ack); e != nil || ack.Type != "state.sync" {
		t.Fatalf("sync %s %v", ack.Type, e)
	}

	// Verify GET /api/ai-control/overview and POST /api/ai-control/connect-token
	ovResp := doJSON(t, env.ts, http.MethodGet, "/api/ai-control/overview?bot_id="+b.ID, nil, withCookie(env.cookie))
	if ovResp.StatusCode != http.StatusOK {
		t.Fatalf("overview status %d", ovResp.StatusCode)
	}
	ov := decodeJSON(t, ovResp)
	if int(ov["online_connections"].(float64)) != 1 {
		t.Fatalf("expected 1 online connection, got %#v", ov)
	}
	ctResp := doJSON(t, env.ts, http.MethodPost, "/api/ai-control/connect-token", map[string]string{"bot_id": b.ID}, withCookie(env.cookie))
	if ctResp.StatusCode != http.StatusOK {
		t.Fatalf("connect-token status %d", ctResp.StatusCode)
	}
	ct := decodeJSON(t, ctResp)
	if ct["code"] == "" || !strings.HasPrefix(ct["token"].(string), "wb1.") || !strings.Contains(ct["command"].(string), ct["token"].(string)) {
		t.Fatalf("unexpected connect-token response: %#v", ct)
	}

	for _, tc := range []struct {
		url  string
		h    http.Header
		code int
	}{{url, nil, 401}, {url + "?token=" + token, headers, 403}, {url, http.Header{"Authorization": []string{"Bearer " + token}, "Origin": []string{"https://malicious.example"}}, 403}} {
		conn, res, e := websocket.DefaultDialer.Dial(tc.url, tc.h)
		if conn != nil {
			conn.Close()
		}
		if e == nil || res == nil || res.StatusCode != tc.code {
			t.Fatalf("bad handshake: %v %#v", e, res)
		}
	}
	r, _ := http.NewRequest("DELETE", env.ts.URL+"/api/ai-control/devices/"+device, nil)
	r.AddCookie(env.cookie)
	res, e := http.DefaultClient.Do(r)
	if e != nil {
		t.Fatal(e)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatal(res.StatusCode)
	}
	conn, res, e := websocket.DefaultDialer.Dial(url, headers)
	if conn != nil {
		conn.Close()
	}
	if e == nil || res == nil || res.StatusCode != 401 {
		t.Fatal("revoked credential reconnected")
	}
}
