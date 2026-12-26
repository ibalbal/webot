package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestAIControlConnectionTicketAPIAndClaimCannotSelectApprovalMode(t *testing.T) {
	env, bot, _, _ := aiAPIFixture(t)
	request := func(path, body string, authenticated bool, status int) map[string]any {
		t.Helper()
		r, _ := http.NewRequest(http.MethodPost, env.ts.URL+path, strings.NewReader(body))
		if authenticated {
			r.AddCookie(env.cookie)
		}
		r.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var result map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&result)
		if resp.StatusCode != status {
			t.Fatalf("%s: status %d result %#v", path, resp.StatusCode, result)
		}
		return result
	}
	body := `{"bot_id":"` + bot.ID + `","connection_token":true}`
	request("/api/ai-control/pairings", body, false, http.StatusUnauthorized)
	created := request("/api/ai-control/pairings", body, true, http.StatusOK)
	if created["pairing"].(map[string]any)["connection_token"] != true {
		t.Fatal("owner-created quick-connect mode not preserved")
	}
	code := created["code"].(string)
	claimBody := `{"code":"` + code + `","name":"Laptop","fingerprint":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"`
	request("/agent/v1/pairings/claim", claimBody+`,"auto_approve":true}`, false, http.StatusBadRequest)
	claim := request("/agent/v1/pairings/claim", claimBody+`}`, false, http.StatusOK)
	completeBody := `{"pairing_id":"` + claim["pairing_id"].(string) + `","claim_token":"` + claim["claim_token"].(string) + `"}`
	complete := request("/agent/v1/pairings/complete", completeBody, false, http.StatusOK)
	if complete["device_id"] == "" || complete["device_token"] == "" {
		t.Fatal("connection ticket did not return device credentials")
	}
	request("/agent/v1/pairings/complete", completeBody, false, http.StatusGone)
}
