package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestAIControlCredentialLookupDoesNotReplaceOrBringDeviceOnline(t *testing.T) {
	env, in, device, token := aiAPIFixture(t)
	get := func(auth string, query string, want int) map[string]any {
		t.Helper()
		r, _ := http.NewRequest("GET", env.ts.URL+"/agent/v1/device"+query, nil)
		if auth != "" {
			r.Header.Set("Authorization", "Bearer "+auth)
		}
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var body map[string]any
		_ = json.NewDecoder(res.Body).Decode(&body)
		if res.StatusCode != want {
			t.Fatalf("lookup %d want %d %#v", res.StatusCode, want, body)
		}
		return body
	}
	get("", "", 401)
	get("invalid-device-token", "", 401)
	get(token, "?token=not-accepted", 400)
	data := get(token, "", 200)
	if data["device"].(map[string]any)["id"] != device {
		t.Fatal("credential identity mismatch")
	}
	r, _ := http.NewRequest("GET", env.ts.URL+"/api/ai-control/devices?bot_id="+in.ID, nil)
	r.AddCookie(env.cookie)
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var devices struct {
		Devices []struct{ ID, Status, Epoch string }
	}
	if err = json.NewDecoder(res.Body).Decode(&devices); err != nil {
		t.Fatal(err)
	}
	if len(devices.Devices) != 1 || devices.Devices[0].Status != "offline" || devices.Devices[0].Epoch != "" {
		t.Fatal("identity lookup changed connection state")
	}
	r, _ = http.NewRequest("DELETE", env.ts.URL+"/api/ai-control/devices/"+device+"/record", nil)
	r.AddCookie(env.cookie)
	deleted, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	deleted.Body.Close()
	if deleted.StatusCode != 200 {
		t.Fatal(deleted.StatusCode)
	}
	get(token, "", 401)
}
