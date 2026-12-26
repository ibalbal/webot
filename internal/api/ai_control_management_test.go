package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/openilink/openilink-hub/internal/aicontrol"
)

func TestAIControlManagementAPIAuthenticatesAndValidatesEdits(t *testing.T) {
	env, in, device, _ := aiAPIFixture(t)
	svc, err := aicontrol.New(env.store, nil)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body string, auth bool, want int) map[string]any {
		t.Helper()
		r, _ := http.NewRequest(method, env.ts.URL+path, strings.NewReader(body))
		if auth {
			r.AddCookie(env.cookie)
		}
		r.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var value map[string]any
		_ = json.NewDecoder(res.Body).Decode(&value)
		if res.StatusCode != want {
			t.Fatalf("%s %s got %d want %d %#v", method, path, res.StatusCode, want, value)
		}
		return value
	}
	path := "/api/ai-control/devices/" + device
	request("PATCH", path, `{"name":"New","default_engine":"","default_workspace":""}`, false, 401)
	request("PATCH", path, `{"name":"New","policy":"workspace-write"}`, true, 400)
	request("PATCH", path, `{"name":"New","default_engine":"claude"}`, true, 409)
	request("PATCH", "/api/ai-control/devices/missing", `{"name":"New"}`, true, 404)
	updated := request("PATCH", path, `{"name":"My laptop","default_engine":"","default_workspace":""}`, true, 200)
	if updated["device"].(map[string]any)["name"] != "My laptop" {
		t.Fatal("edit not returned")
	}
	p, code, err := svc.CreateConnectionPairing(env.user.ID, in.ID)
	if err != nil {
		t.Fatal(err)
	}
	request("DELETE", "/api/ai-control/pairings/"+p.ID, "", false, 401)
	request("DELETE", "/api/ai-control/pairings/"+p.ID, "", true, 200)
	if _, _, _, err = svc.Claim(code, "Laptop", strings.Repeat("a", 32)); err != aicontrol.ErrExpired {
		t.Fatalf("deleted bootstrap usable: %v", err)
	}
}
