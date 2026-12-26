package api

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/openilink/openilink-hub/internal/auth"
	"github.com/openilink/openilink-hub/internal/config"
	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

func newRouterTestServer(t *testing.T) (*Server, *sqlite.DB, *http.Cookie, *http.Cookie, *store.User, *store.User) {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "router.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	admin, err := db.CreateUserFull("router-admin", "", "Admin", "unused-hash", store.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.UpdateUserStatus(admin.ID, store.StatusActive)
	adminToken, err := auth.CreateSession(db, admin.ID)
	if err != nil {
		t.Fatal(err)
	}

	member, err := db.CreateUserFull("router-member", "", "Member", "unused-hash", store.RoleMember)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.UpdateUserStatus(member.ID, store.StatusActive)
	memberToken, err := auth.CreateSession(db, member.ID)
	if err != nil {
		t.Fatal(err)
	}

	srv := &Server{
		Store:  db,
		Config: &config.Config{RPOrigin: "http://localhost"},
	}
	return srv, db,
		&http.Cookie{Name: "session", Value: adminToken},
		&http.Cookie{Name: "session", Value: memberToken},
		admin, member
}

func doRouterReq(s *Server, cookie *http.Cookie, method, target, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	if cookie != nil {
		r.AddCookie(cookie)
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func TestRouterConfigAdminAuthAndCRUD(t *testing.T) {
	s, db, adminCookie, memberCookie, _, _ := newRouterTestServer(t)

	// Unauthenticated -> 401
	if w := doRouterReq(s, nil, http.MethodGet, "/api/admin/config/router", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", w.Code)
	}
	// Non-admin -> 403
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/admin/config/router", ""},
		{http.MethodPut, "/api/admin/config/router", `{"enabled":true}`},
		{http.MethodPost, "/api/admin/config/router/test", `{}`},
		{http.MethodDelete, "/api/admin/config/router", ""},
	} {
		if w := doRouterReq(s, memberCookie, tc.method, tc.path, tc.body); w.Code != http.StatusForbidden {
			t.Fatalf("%s %s for member: expected 403, got %d", tc.method, tc.path, w.Code)
		}
	}

	// Default GET
	w := doRouterReq(s, adminCookie, http.MethodGet, "/api/admin/config/router", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET default router config: %d %s", w.Code, w.Body.String())
	}
	var initial map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &initial); err != nil {
		t.Fatal(err)
	}
	if initial["enabled"] != false || initial["configured"] != false || initial["has_api_key"] != false || initial["timeout_ms"].(float64) != 4000 {
		t.Fatalf("unexpected default config: %#v", initial)
	}

	// Validation rejections leave DB unchanged
	invalidBodies := []string{
		`{"base_url":"https://user:pass@router.example/v1"}`,
		`{"base_url":"https://router.example/v1?k=v"}`,
		`{"base_url":"https://router.example/v1/chat/completions"}`,
		`{"base_url":"ftp://router.example/v1"}`,
		`{"timeout_ms":500}`,
		`{"timeout_ms":20000}`,
		`{"timeout_ms":"notanumber"}`,
		`{"enabled":"maybe"}`,
		`{"model":"bad model name"}`,
		`{"api_key":"sk-***corrupted"}`,
		`{"model":"a"} {"model":"b"}`,
	}
	for _, body := range invalidBodies {
		w := doRouterReq(s, adminCookie, http.MethodPut, "/api/admin/config/router", body)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d: %s", body, w.Code, w.Body.String())
		}
	}

	// Keep unrelated ai.* key intact
	_ = db.SetConfig("ai.model", "gpt-4o")

	// Save valid config with secret key
	w = doRouterReq(s, adminCookie, http.MethodPut, "/api/admin/config/router", `{
		"enabled": true,
		"base_url": "https://router.example/v1",
		"api_key": "sk-router-secret-9999",
		"model": "qwen2.5-1.5b-instruct",
		"timeout_ms": 3500,
		"system_prompt": "Custom prompt"
	}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT router config failed: %d %s", w.Code, w.Body.String())
	}

	// GET masks secret
	w = doRouterReq(s, adminCookie, http.MethodGet, "/api/admin/config/router", "")
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "sk-router-secret-9999") {
		t.Fatalf("GET failed or leaked key: %d %s", w.Code, w.Body.String())
	}
	var got map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if got["enabled"] != true || got["configured"] != true || got["has_api_key"] != true ||
		got["api_key"] != maskSecret("sk-router-secret-9999") || got["timeout_ms"].(float64) != 3500 ||
		got["system_prompt"] != "Custom prompt" {
		t.Fatalf("unexpected saved config: %#v", got)
	}

	// Updating with omitted, empty, or masked api_key preserves saved secret
	masked := maskSecret("sk-router-secret-9999")
	for _, body := range []string{
		`{"model":"qwen2.5-3b-instruct"}`,
		`{"api_key":"","timeout_ms":4500}`,
		`{"api_key":"` + masked + `","timeout_ms":5000}`,
	} {
		w = doRouterReq(s, adminCookie, http.MethodPut, "/api/admin/config/router", body)
		if w.Code != http.StatusOK {
			t.Fatalf("PUT preserve key (%s) failed: %d %s", body, w.Code, w.Body.String())
		}
		rawKey, _ := db.GetConfig(store.RouterConfigKeyAPIKey)
		if rawKey != "sk-router-secret-9999" {
			t.Fatalf("saved api_key was overwritten: got %q", rawKey)
		}
	}

	// DELETE clears router.* atomically without touching ai.model
	w = doRouterReq(s, adminCookie, http.MethodDelete, "/api/admin/config/router", "")
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE router config failed: %d %s", w.Code, w.Body.String())
	}
	leftover, _ := db.ListConfigByPrefix(store.RouterConfigPrefix)
	if len(leftover) != 0 {
		t.Fatalf("expected empty router.* keys after DELETE, got %+v", leftover)
	}
	if aiModel, _ := db.GetConfig("ai.model"); aiModel != "gpt-4o" {
		t.Fatalf("DELETE router config affected ai.model: %q", aiModel)
	}

	// Non-atomic store returns 501
	s.Store = struct{ store.Store }{db}
	w = doRouterReq(s, adminCookie, http.MethodPut, "/api/admin/config/router", `{"enabled":true}`)
	if w.Code != http.StatusNotImplemented {
		t.Fatalf("expected 501 for non-atomic store, got %d", w.Code)
	}
}

func TestRouterConfigTestEndpointSupportsOllamaAndClassifiesErrors(t *testing.T) {
	s, db, adminCookie, _, _, _ := newRouterTestServer(t)

	// Missing base_url or model -> 400 without calling upstream
	calls := 0
	s.AIHTTPClient = &http.Client{Transport: aiRoundTrip(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("should not be called")
	})}
	if w := doRouterReq(s, adminCookie, http.MethodPost, "/api/admin/config/router/test", `{}`); w.Code != http.StatusBadRequest || calls != 0 {
		t.Fatalf("expected 400 with 0 calls, got %d calls=%d", w.Code, calls)
	}

	// Local Ollama (127.0.0.1, no api_key) succeeds and sends max_tokens=16 without Authorization header
	var gotPath, gotAuth string
	var gotPayload map[string]any
	s.AIHTTPClient = &http.Client{Transport: aiRoundTrip(func(r *http.Request) (*http.Response, error) {
		gotPath = r.URL.String()
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotPayload)
		return &http.Response{
			StatusCode: 200,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"OK"}}]}`)),
		}, nil
	})}
	w := doRouterReq(s, adminCookie, http.MethodPost, "/api/admin/config/router/test", `{
		"base_url": "http://127.0.0.1:11434/v1",
		"model": "qwen2.5:1.5b",
		"timeout_ms": 4000
	}`)
	if w.Code != http.StatusOK {
		t.Fatalf("ollama test failed: %d %s", w.Code, w.Body.String())
	}
	var res map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	if res["ok"] != true || res["category"] != "success" {
		t.Fatalf("unexpected ollama test result: %#v", res)
	}
	if gotPath != "http://127.0.0.1:11434/v1/chat/completions" || gotAuth != "" || gotPayload["max_tokens"].(float64) != 16 {
		t.Fatalf("unexpected upstream request: url=%q auth=%q payload=%#v", gotPath, gotAuth, gotPayload)
	}
	// Test must NOT save config
	if cfg, _ := db.GetRouterConfig(); cfg.BaseURL != "" {
		t.Fatalf("test endpoint mutated stored config: %+v", cfg)
	}

	// Failure classifications & secret non-leakage
	_ = db.SetRouterConfig(&store.RouterConfig{
		Enabled:   true,
		BaseURL:   "https://cloud.example/v1",
		APIKey:    "sk-cloud-router-secret",
		Model:     "qwen-turbo",
		TimeoutMs: 4000,
	})
	for _, tc := range []struct {
		name     string
		status   int
		body     string
		err      error
		category string
	}{
		{"auth", 401, `{"error":{"message":"sk-cloud-router-secret"}}`, nil, "authentication"},
		{"model", 404, `secret`, nil, "model"},
		{"upstream", 503, `upstream-secret`, nil, "upstream"},
		{"redirect", 302, ``, nil, "upstream"},
		{"response", 200, `{"choices":[]}`, nil, "response"},
		{"timeout", 0, ``, aiTimeout{}, "timeout"},
		{"network", 0, ``, errors.New("upstream-secret"), "network"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s.AIHTTPClient = &http.Client{Transport: aiRoundTrip(func(r *http.Request) (*http.Response, error) {
				if r.Header.Get("Authorization") != "Bearer sk-cloud-router-secret" {
					t.Errorf("expected bearer auth header, got %q", r.Header.Get("Authorization"))
				}
				if tc.err != nil {
					return nil, tc.err
				}
				hdr := make(http.Header)
				if tc.status == 302 {
					hdr.Set("Location", "https://evil.example/steal")
				}
				return &http.Response{
					StatusCode: tc.status,
					Header:     hdr,
					Body:       io.NopCloser(strings.NewReader(tc.body)),
					Request:    r,
				}, nil
			})}
			w := doRouterReq(s, adminCookie, http.MethodPost, "/api/admin/config/router/test", `{}`)
			if w.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			var out map[string]any
			_ = json.Unmarshal(w.Body.Bytes(), &out)
			if out["ok"] != false || out["category"] != tc.category {
				t.Fatalf("got %#v want category=%s", out, tc.category)
			}
			if strings.Contains(w.Body.String(), "sk-cloud-router-secret") || strings.Contains(w.Body.String(), "upstream-secret") {
				t.Fatalf("leaked secret in test response: %s", w.Body.String())
			}
		})
	}
}

func TestRouterSamplesCRUDPermissionsAndJSONLExport(t *testing.T) {
	s, db, adminCookie, memberCookie, admin, member := newRouterTestServer(t)

	botMember, err := db.CreateBot(member.ID, "Member Bot", "ilink", "p-mem", nil)
	if err != nil {
		t.Fatal(err)
	}
	botAdmin, err := db.CreateBot(admin.ID, "Admin Bot", "ilink", "p-adm", nil)
	if err != nil {
		t.Fatal(err)
	}

	// Verify PUT /api/bots/{id} accepts fallback_mode: "ai_router" cleanly
	wBot := doRouterReq(s, memberCookie, http.MethodPut, "/api/bots/"+botMember.ID, `{"fallback_mode":"ai_router"}`)
	if wBot.Code != http.StatusOK {
		t.Fatalf("PUT /api/bots/{id} fallback_mode=ai_router failed: %d %s", wBot.Code, wBot.Body.String())
	}
	reloadedBot, err := db.GetBot(botMember.ID)
	if err != nil || reloadedBot.FallbackMode != "ai_router" {
		t.Fatalf("expected fallback_mode=ai_router, got %+v err=%v", reloadedBot, err)
	}

	skillsJSON := `[{"slug":"weather","name":"天气查询","description":"查城市天气","usage_hint":"天气 北京","triggers":["天气"]}]`
	ctxJSON := `[{"role":"user","content":"你好"},{"role":"assistant","content":"请问有什么可以帮您？"},{"role":"system","content":"should-be-dropped"}]`

	id1, err := db.RecordRouterSample(&store.RouterSample{
		BotID:               botMember.ID,
		CustomerID:          "cust-secret-id-1",
		SenderID:            "wxid_private_pii_001",
		RouteSource:         store.RouterSourceAI,
		UserInput:           "帮我查北京明天天气",
		ContextJSON:         ctxJSON,
		AvailableSkillsJSON: skillsJSON,
		PredictedAction:     "ai_chat",
		PredictedJSON:       `{"action":"ai_chat","confidence":0.4}`,
		Confidence:          0.4,
		ModelName:           "qwen2.5:1.5b",
		LatencyMs:           210,
		ExecutionStatus:     "ok",
	})
	if err != nil {
		t.Fatal(err)
	}
	id2, err := db.RecordRouterSample(&store.RouterSample{
		BotID:               botMember.ID,
		CustomerID:          "cust-secret-id-2",
		SenderID:            "wxid_private_pii_002",
		RouteSource:         store.RouterSourceFastPath,
		UserInput:           "天气 上海",
		AvailableSkillsJSON: skillsJSON,
		PredictedAction:     "invoke_skill",
		PredictedSkillSlug:  "weather",
		PredictedQuery:      "上海",
		PredictedJSON:       `{"action":"invoke_skill","skill_slug":"weather","query":"上海"}`,
		ExecutionStatus:     "ok",
		LabelStatus:         store.RouterLabelVerified,
	})
	if err != nil {
		t.Fatal(err)
	}
	idAdmin, err := db.RecordRouterSample(&store.RouterSample{
		BotID:           botAdmin.ID,
		SenderID:        "wxid_admin_pii",
		RouteSource:     store.RouterSourceAI,
		UserInput:       "管理员bot消息",
		PredictedAction: "menu",
		PredictedJSON:   `{"action":"menu"}`,
		ExecutionStatus: "ok",
		LabelStatus:     store.RouterLabelVerified,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Member listing without bot_id sees ONLY their own bot's samples
	w := doRouterReq(s, memberCookie, http.MethodGet, "/api/router-samples", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/router-samples member: %d %s", w.Code, w.Body.String())
	}
	var listResp struct {
		Samples []store.RouterSample    `json:"samples"`
		Total   int                     `json:"total"`
		Stats   store.RouterSampleStats `json:"stats"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if listResp.Total != 2 || len(listResp.Samples) != 2 || listResp.Stats.Total != 2 || listResp.Stats.Verified != 1 || listResp.Stats.Unreviewed != 1 {
		t.Fatalf("unexpected member samples response: %+v", listResp)
	}

	// Member cannot access admin's bot or sample
	if w := doRouterReq(s, memberCookie, http.MethodGet, "/api/router-samples?bot_id="+botAdmin.ID, ""); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for other bot list, got %d", w.Code)
	}
	if w := doRouterReq(s, memberCookie, http.MethodPut, "/api/router-samples/"+strconv.FormatInt(idAdmin, 10), `{"label_status":"verified"}`); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for other bot update, got %d", w.Code)
	}
	if w := doRouterReq(s, memberCookie, http.MethodDelete, "/api/router-samples/"+strconv.FormatInt(idAdmin, 10), ""); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for other bot delete, got %d", w.Code)
	}
	if w := doRouterReq(s, memberCookie, http.MethodGet, "/api/router-samples/export?bot_id="+botAdmin.ID, ""); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for other bot export, got %d", w.Code)
	}

	// Shared model administration does not grant access to another user’s samples.
	w = doRouterReq(s, adminCookie, http.MethodGet, "/api/router-samples", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET admin samples failed: %d", w.Code)
	}
	_ = json.Unmarshal(w.Body.Bytes(), &listResp)
	if listResp.Total != 1 || listResp.Stats.Total != 1 || len(listResp.Samples) != 1 || listResp.Samples[0].BotID != botAdmin.ID {
		t.Fatalf("expected only admin-owned samples, got %+v", listResp)
	}

	// PUT /api/router-samples/{id} validation
	id1Str := strconv.FormatInt(id1, 10)
	if w := doRouterReq(s, memberCookie, http.MethodPut, "/api/router-samples/"+id1Str, `{"label_status":"bogus"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid label_status, got %d", w.Code)
	}
	if w := doRouterReq(s, memberCookie, http.MethodPut, "/api/router-samples/"+id1Str, `{"label_status":"corrected","corrected_json":"not-json"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid corrected_json, got %d", w.Code)
	}
	if w := doRouterReq(s, memberCookie, http.MethodPut, "/api/router-samples/"+id1Str, `{"label_status":"corrected"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing corrected_json, got %d", w.Code)
	}

	// Valid correction on id1
	corrected := `{"action":"invoke_skill","skill_slug":"weather","query":"北京明天"}`
	w = doRouterReq(s, memberCookie, http.MethodPut, "/api/router-samples/"+id1Str, `{"label_status":"corrected","corrected_json":`+strconv.Quote(corrected)+`}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT corrected failed: %d %s", w.Code, w.Body.String())
	}
	var updResp struct {
		Sample store.RouterSample `json:"sample"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &updResp); err != nil {
		t.Fatal(err)
	}
	if updResp.Sample.LabelStatus != store.RouterLabelCorrected || updResp.Sample.CorrectedJSON != corrected {
		t.Fatalf("unexpected updated sample: %+v", updResp.Sample)
	}

	// Export JSONL for member (only_good=true, include_fast_path=true)
	w = doRouterReq(s, memberCookie, http.MethodGet, "/api/router-samples/export?bot_id="+botMember.ID+"&only_good=true&include_fast_path=true", "")
	if w.Code != http.StatusOK {
		t.Fatalf("export failed: %d %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/x-ndjson" {
		t.Fatalf("unexpected Content-Type: %q", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, "webot-router-dataset.jsonl") {
		t.Fatalf("unexpected Content-Disposition: %q", cd)
	}
	rawExport := w.Body.String()
	// Ensure zero PII leaked
	for _, pii := range []string{"wxid_private_pii_001", "wxid_private_pii_002", "cust-secret-id-1", "cust-secret-id-2", botMember.ID, "should-be-dropped"} {
		if strings.Contains(rawExport, pii) {
			t.Fatalf("exported JSONL leaked PII or invalid system turn %q:\n%s", pii, rawExport)
		}
	}

	var lines []struct {
		Messages []exportChatMessage `json:"messages"`
	}
	scanner := bufio.NewScanner(strings.NewReader(rawExport))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var item struct {
			Messages []exportChatMessage `json:"messages"`
		}
		if err := json.Unmarshal([]byte(line), &item); err != nil {
			t.Fatalf("invalid JSONL line %q: %v", line, err)
		}
		lines = append(lines, item)
	}
	if len(lines) != 2 {
		t.Fatalf("expected 2 JSONL lines, got %d:\n%s", len(lines), rawExport)
	}

	// Verify corrected sample used corrected_json & included 2 sanitized context turns
	foundCorrected := false
	for _, l := range lines {
		last := l.Messages[len(l.Messages)-1]
		if last.Role == "assistant" && last.Content == corrected {
			foundCorrected = true
			if len(l.Messages) != 5 { // system + 2 context turns + user + assistant
				t.Fatalf("expected 5 messages (with 2 context turns), got %+v", l.Messages)
			}
			if !strings.Contains(l.Messages[0].Content, "weather") || !strings.Contains(l.Messages[0].Content, "天气查询") {
				t.Fatalf("system prompt missing skill descriptor: %s", l.Messages[0].Content)
			}
		}
	}
	if !foundCorrected {
		t.Fatalf("corrected sample not exported with corrected_json:\n%s", rawExport)
	}

	// Export with include_fast_path=false excludes id2
	w = doRouterReq(s, memberCookie, http.MethodGet, "/api/router-samples/export?bot_id="+botMember.ID+"&only_good=true&include_fast_path=false", "")
	if w.Code != http.StatusOK {
		t.Fatalf("export no-fast-path failed: %d", w.Code)
	}
	nonEmptyLines := 0
	for _, l := range strings.Split(strings.TrimSpace(w.Body.String()), "\n") {
		if strings.TrimSpace(l) != "" {
			nonEmptyLines++
		}
	}
	if nonEmptyLines != 1 {
		t.Fatalf("expected 1 line without fast_path, got %d:\n%s", nonEmptyLines, w.Body.String())
	}

	// DELETE /api/router-samples/{id}
	id2Str := strconv.FormatInt(id2, 10)
	if w := doRouterReq(s, memberCookie, http.MethodDelete, "/api/router-samples/"+id2Str, ""); w.Code != http.StatusOK {
		t.Fatalf("DELETE sample failed: %d %s", w.Code, w.Body.String())
	}
	if w := doRouterReq(s, memberCookie, http.MethodDelete, "/api/router-samples/"+id2Str, ""); w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on second delete, got %d", w.Code)
	}
}
