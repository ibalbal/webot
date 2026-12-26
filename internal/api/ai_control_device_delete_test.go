package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/openilink/openilink-hub/internal/aicontrol"
	"github.com/openilink/openilink-hub/internal/auth"
)

func TestAIControlDeleteDeviceRecordRequiresOwnerAndInvalidatesOldCredential(t *testing.T) {
	env, in, device, token := aiAPIFixture(t)
	other, err := env.store.CreateUser("other-device-owner", "Other")
	if err != nil {
		t.Fatal(err)
	}
	otherSession, err := auth.CreateSession(env.store, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path string, cookie *http.Cookie, want int) map[string]any {
		t.Helper()
		r, _ := http.NewRequest(method, env.ts.URL+path, nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var body map[string]any
		_ = json.NewDecoder(res.Body).Decode(&body)
		if res.StatusCode != want {
			t.Fatalf("%s %s got %d want %d %#v", method, path, res.StatusCode, want, body)
		}
		return body
	}
	path := "/api/ai-control/devices/" + device + "/record"
	request("DELETE", path, nil, 401)
	request("DELETE", path, &http.Cookie{Name: "session", Value: otherSession}, 404)
	svc, err := aicontrol.New(env.store, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Authenticate(token); err != nil {
		t.Fatal("unauthorized deletion revoked credential")
	}
	request("DELETE", path, env.cookie, 200)
	request("DELETE", path, env.cookie, 200)
	if _, err = svc.Authenticate(token); !errors.Is(err, aicontrol.ErrDenied) {
		t.Fatal("deleted computer credential stayed valid")
	}
	list := request("GET", "/api/ai-control/devices?bot_id="+in.ID, env.cookie, 200)
	devices, ok := list["devices"].([]any)
	if !ok || len(devices) != 0 {
		t.Fatalf("deleted computer in device list %#v", list)
	}
	r, _ := http.NewRequest("PATCH", env.ts.URL+"/api/ai-control/devices/"+device, strings.NewReader(`{"name":"Restore"}`))
	r.AddCookie(env.cookie)
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 404 {
		t.Fatal("patch restored deleted computer")
	}
}
