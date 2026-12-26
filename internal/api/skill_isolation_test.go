package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/openilink/openilink-hub/internal/store"
)

func TestPrivateSkillScopeAndSecretLifecycle(t *testing.T) {
	s, db, adminCookie, memberCookie, admin, member := newRouterTestServer(t)
	if err := db.SeedBuiltinSkills(); err != nil {
		t.Fatal(err)
	}
	a, err := db.CreateBot(admin.ID, "admin", "ilink", "admin", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateBot(member.ID, "member", "ilink", "member", nil)
	if err != nil {
		t.Fatal(err)
	}
	request := func(cookie *http.Cookie, method, path, body string, status int) string {
		t.Helper()
		w := doRouterReq(s, cookie, method, path, body)
		raw := w.Body.String()
		if w.Code != status {
			t.Fatalf("%s %s: got status %d, want %d", method, path, w.Code, status)
		}
		if strings.Contains(raw, "private-signing-key") || strings.Contains(raw, `"secret":`) {
			t.Fatalf("%s %s returned a credential", method, path)
		}
		return raw
	}
	const input = `{"name":"member-only","slug":"orders","kind":"http","endpoint_url":"https://member.example/api","secret":"private-signing-key"}`
	raw := request(memberCookie, "POST", "/api/skills", input, 201)
	var result struct {
		Skill apiSkillDTO `json:"skill"`
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil || !result.Skill.HasSecret || !result.Skill.CanEdit || result.Skill.ID == "" {
		t.Fatalf("create response is missing skill metadata: %v", err)
	}
	id := result.Skill.ID
	path := "/api/skills/" + id
	request(memberCookie, "POST", "/api/skills", input, 409)
	request(adminCookie, "POST", "/api/skills", `{"name":"admin-only","slug":"orders","kind":"template","template_body":"admin-private"}`, 201)
	for _, tc := range []struct {
		cookie                *http.Cookie
		user, bot, want, omit string
	}{
		{adminCookie, admin.ID, a.ID, "admin-only", "member-only"},
		{memberCookie, member.ID, b.ID, "member-only", "admin-only"},
	} {
		for _, url := range []string{"/api/skills", "/api/bots/" + tc.bot + "/skills"} {
			got := request(tc.cookie, "GET", url, "", 200)
			if !strings.Contains(got, tc.want) || strings.Contains(got, tc.omit) {
				t.Fatalf("unexpected skill visibility in %s", url)
			}
		}
		bySlug, err := db.GetSkillBySlug(tc.user, "orders")
		if err != nil || bySlug.Name != tc.want {
			t.Fatalf("slug resolution for %q: %v", tc.want, err)
		}
	}
	// A server administrator cannot read, simulate, change or bind a member's skill.
	request(adminCookie, "PUT", path, `{"name":"changed"}`, 404)
	request(adminCookie, "POST", path+"/test", `{"query":"test"}`, 404)
	request(adminCookie, "DELETE", path, "", 404)
	request(adminCookie, "PUT", "/api/bots/"+a.ID+"/skills/"+id, `{"enabled":true}`, 404)
	request(memberCookie, "POST", path+"/test", `{"bot_id":"`+a.ID+`"}`, 403)
	if err := db.UpsertBotSkill(&store.BotSkill{BotID: a.ID, SkillID: id}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("cross-owner override: %v", err)
	}
	if err := db.UpdateSkill(admin.ID, &store.Skill{ID: id, Slug: "orders", SkillType: "template"}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("cross-owner update: %v", err)
	}
	if err := db.DeleteSkill(admin.ID, id); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("cross-owner delete: %v", err)
	}
	checkStored := func(url, key string) {
		t.Helper()
		sk, err := db.GetSkill(member.ID, id)
		if err != nil {
			t.Fatal(err)
		}
		cfg := parseStoredConfig(sk.Config)
		if cfg.Secret != key || cfg.URL != url {
			t.Error("unexpected stored URL or signing key")
		}
	}
	for _, body := range []string{`{"name":"changed"}`, `{"secret":""}`, `{"secret":null}`} {
		request(memberCookie, "PUT", path, body, 200)
		checkStored("https://member.example/api", "private-signing-key")
	}
	request(memberCookie, "PUT", path, `{"endpoint_url":"https://second.example"}`, 400)
	request(memberCookie, "PUT", path, `{"secret":"new-private-signing-key","clear_secret":true}`, 400)
	request(memberCookie, "PUT", path, `{"allow_private_net":true}`, 403)
	checkStored("https://member.example/api", "private-signing-key")
	// The earlier backend also supported private headers in stored configurations.
	// Replacing the signing key must not forward these headers to a new address.
	if _, err := db.Exec(`UPDATE skills SET config_json=json_set(config_json, '$.headers.Authorization', 'private-signing-key') WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	request(memberCookie, "GET", "/api/skills", "", 200)
	request(memberCookie, "PUT", path, `{"secret":"new-private-signing-key","endpoint_url":"https://second.example"}`, 200)
	checkStored("https://second.example", "new-private-signing-key")
	if sk, err := db.GetSkill(member.ID, id); err != nil || len(parseStoredConfig(sk.Config).Headers) != 0 {
		t.Fatalf("custom headers retained across destination change: %v", err)
	}
	raw = request(memberCookie, "PUT", path, `{"clear_secret":true,"endpoint_url":"https://last.example"}`, 200)
	if !strings.Contains(raw, `"has_secret":false`) {
		t.Error("cleared key reported as present")
	}
	checkStored("https://last.example", "")
}

func TestBuiltinAndPrivateEndpointPermissions(t *testing.T) {
	s, db, adminCookie, memberCookie, admin, member := newRouterTestServer(t)
	if err := db.SeedBuiltinSkills(); err != nil {
		t.Fatal(err)
	}
	a, err := db.CreateBot(admin.ID, "admin", "ilink", "admin", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateBot(member.ID, "member", "ilink", "member", nil)
	if err != nil {
		t.Fatal(err)
	}
	const privateInput = `{"name":"internal","kind":"http","endpoint_url":"http://127.0.0.1","allow_private_net":true}`
	for _, tc := range []struct {
		cookie             *http.Cookie
		method, path, body string
		want               int
	}{
		{memberCookie, "PUT", "/api/skills/builtin-ai-chat", `{"enabled":false}`, 403},
		{memberCookie, "PUT", "/api/bots/" + b.ID + "/skills/builtin-ai-chat", `{"enabled":false}`, 200},
		{memberCookie, "POST", "/api/skills", privateInput, 403},
		{memberCookie, "POST", "/api/skills", `{"name":"custom","kind":"template","slug":"ai-control","template_body":"x"}`, 400},
		{adminCookie, "PUT", "/api/skills/builtin-ai-chat", `{"name":"shared name"}`, 200},
		{adminCookie, "PUT", "/api/skills/builtin-ai-chat", `{"kind":"template","template_body":"x"}`, 400},
		{adminCookie, "POST", "/api/skills", privateInput, 201},
	} {
		if w := doRouterReq(s, tc.cookie, tc.method, tc.path, tc.body); w.Code != tc.want {
			t.Fatalf("%s %s: %d wanted %d", tc.method, tc.path, w.Code, tc.want)
		}
	}
	adapter := &skillStoreAdapter{store: db}
	verify := func(allowed bool) {
		t.Helper()
		all, err := adapter.ListBotEffectiveSkills(t.Context(), a.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, sk := range all {
			if sk.HTTPConfig != nil {
				if sk.HTTPConfig.AllowPrivateNet != allowed {
					t.Fatalf("unexpected allow_private_net for %q", sk.Name)
				}
				return
			}
		}
		t.Fatal("missing HTTP skill")
	}
	verify(true)
	if err := db.UpdateUserRole(admin.ID, store.RoleMember); err != nil {
		t.Fatal(err)
	}
	verify(false)
	if err := db.UpdateUserRole(admin.ID, store.RoleSuperAdmin); err != nil {
		t.Fatal(err)
	}
	verify(true)
	if err := db.UpdateUserStatus(admin.ID, store.StatusDisabled); err != nil {
		t.Fatal(err)
	}
	verify(false)
	builtin, err := db.GetSkill(member.ID, "builtin-ai-chat")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateSkill(admin.ID, builtin); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("disabled administrator changed a shared skill: %v", err)
	}
}

func TestSkillActivityRestrictedToOwnedBots(t *testing.T) {
	s, db, adminCookie, _, _, member := newRouterTestServer(t)
	b, err := db.CreateBot(member.ID, "private", "ilink", "private", nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := db.UpsertCustomer(b.ID, "member-customer")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.RecordSkillUsage(&store.SkillUsageLog{BotID: b.ID, CustomerID: c.ID, Status: "denied", TriggerText: "member-query"}); err != nil {
		t.Fatal(err)
	}
	codes, err := db.CreateRedemptionCodes(member.ID, []store.RedemptionCode{{Code: "MEMBER-CODE", RewardType: "points", RewardValue: 1}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, want string }{
		{"/api/customers", `"total":0`}, {"/api/skill-usage", `"logs":[]`}, {"/api/redemption-codes", `"total":0`}, {"/api/overview/stats", `"today_denied":0`},
	} {
		w := doRouterReq(s, adminCookie, "GET", tc.path, "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), tc.want) || strings.Contains(strings.ToLower(w.Body.String()), "member-") {
			t.Errorf("unexpected visibility for %s: %s", tc.path, w.Body.String())
		}
	}
	if w := doRouterReq(s, adminCookie, "PUT", "/api/customers/"+c.ID, `{"remark":"updated"}`); w.Code != 403 {
		t.Fatalf("customer update: %d", w.Code)
	}
	if w := doRouterReq(s, adminCookie, "DELETE", "/api/redemption-codes/"+codes[0].ID, ""); w.Code != 404 {
		t.Fatalf("code delete: %d", w.Code)
	}
}
