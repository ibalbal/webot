package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openilink/openilink-hub/internal/skill"
)

func TestSkillHubEndToEndAPIAndEngine(t *testing.T) {
	env := setupTestEnv(t)
	if err := env.store.SeedBuiltinSkills(); err != nil {
		t.Fatalf("seed builtin skills: %v", err)
	}
	env.server.SetupSkillHub()

	b, err := env.store.CreateBot(env.user.ID, "Skill Bot", "ilink", "bot-ext-1", json.RawMessage(`{"bot_id":"bot-ext-1","ilink_user_id":"wx-owner-1"}`))
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	if err := env.store.UpdateBotAIControlEnabled(b.ID, true); err != nil {
		t.Fatalf("enable ai control: %v", err)
	}
	b, _ = env.store.GetBot(b.ID)

	doJSON := func(method, path, body string, wantCode int) map[string]any {
		t.Helper()
		req, _ := http.NewRequest(method, env.ts.URL+path, strings.NewReader(body))
		req.AddCookie(env.cookie)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		if resp.StatusCode != wantCode {
			t.Fatalf("%s %s: status=%d want=%d body=%#v", method, path, resp.StatusCode, wantCode, out)
		}
		return out
	}

	// 1. Mock external HTTP skill server verifying Protocol v1 & HMAC secret.
	var receivedSig string
	mockSkillSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedSig = r.Header.Get("X-Webot-Signature")
		var payload skill.ExecuteRequest
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			http.Error(w, "bad json", 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if payload.Query == "notfound" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"reply":   "未找到相关内容",
				"consume": false,
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"reply":   "结果：" + payload.Query + " (VIP=" + map[bool]string{true: "是", false: "否"}[payload.User.IsVIP] + ")",
			"consume": true,
		})
	}))
	defer mockSkillSrv.Close()

	// 2. Create HTTP skill via REST API.
	createResp := doJSON("POST", "/api/skills", `{
		"name": "通用资源查询",
		"category": "查询工具",
		"description": "按关键词查询外部服务",
		"usage_hint": "查询 关键词",
		"kind": "http",
		"triggers": [{"mode": "prefix", "pattern": "查询"}],
		"endpoint_url": "`+mockSkillSrv.URL+`",
		"secret": "my-shared-secret",
		"timeout_sec": 5,
		"allow_private_net": true,
		"access_level": "all",
		"daily_free_limit": 1,
		"vip_daily_limit": 0,
		"cost_points": 0,
		"deny_reply": "今日免费额度已用完，请发送「兑换 卡密」升级VIP",
		"enabled": true,
		"show_in_menu": true,
		"sort_order": 10
	}`, http.StatusCreated)
	skillObj := createResp["skill"].(map[string]any)
	httpSkillID := skillObj["id"].(string)

	// 3. Create Template skill via REST API.
	tplResp := doJSON("POST", "/api/skills", `{
		"name": "开通说明",
		"category": "服务帮助",
		"description": "查看会员说明",
		"kind": "template",
		"triggers": [{"mode": "exact", "pattern": "开通"}],
		"template_body": "欢迎体验！当前等级：{{plan}}，剩余积分：{{points}}",
		"access_level": "all",
		"enabled": true,
		"show_in_menu": true,
		"sort_order": 20
	}`, http.StatusCreated)
	tplSkillID := tplResp["skill"].(map[string]any)["id"].(string)

	// 4. Online simulator test (POST /api/skills/{id}/test).
	simRes := doJSON("POST", "/api/skills/"+httpSkillID+"/test", `{"query":"测试词","is_vip":true}`, http.StatusOK)
	if simRes["status"] != "ok" || !strings.Contains(simRes["reply"].(string), "测试词") || !strings.Contains(simRes["reply"].(string), "VIP=是") {
		t.Fatalf("unexpected simulator response: %#v", simRes)
	}
	if !strings.HasPrefix(receivedSig, "sha256=") {
		t.Fatalf("expected X-Webot-Signature hmac header, got %q", receivedSig)
	}

	// Simulator no_charge test.
	simNoCharge := doJSON("POST", "/api/skills/"+httpSkillID+"/test", `{"query":"notfound"}`, http.StatusOK)
	if simNoCharge["status"] != "no_charge" || simNoCharge["consume"] != false {
		t.Fatalf("expected no_charge simulator result, got %#v", simNoCharge)
	}

	// 5. Menu preview: owner sees ai-control (远程电脑控制), free user does NOT.
	freeMenu := doJSON("GET", "/api/bots/"+b.ID+"/menu-preview?role=free", "", http.StatusOK)["menu"].(string)
	ownerMenu := doJSON("GET", "/api/bots/"+b.ID+"/menu-preview?role=owner", "", http.StatusOK)["menu"].(string)
	if strings.Contains(freeMenu, "远程电脑控制") {
		t.Fatalf("free menu must not leak owner-only ai-control skill:\n%s", freeMenu)
	}
	if !strings.Contains(freeMenu, "通用资源查询") || !strings.Contains(freeMenu, "开通说明") {
		t.Fatalf("free menu missing public skills:\n%s", freeMenu)
	}
	if !strings.Contains(ownerMenu, "远程电脑控制") {
		t.Fatalf("owner menu should include ai-control:\n%s", ownerMenu)
	}

	// 6. Batch generate VIP redemption code.
	batchResp := doJSON("POST", "/api/redemption-codes/batch", `{
		"count": 2,
		"prefix": "VIP",
		"bot_id": "`+b.ID+`",
		"reward_type": "vip_days",
		"reward_value": 30,
		"max_uses": 1,
		"note": "测试月卡"
	}`, http.StatusCreated)
	codesList := batchResp["codes"].([]any)
	if len(codesList) != 2 {
		t.Fatalf("expected 2 codes, got %d", len(codesList))
	}
	vipCode := codesList[0].(map[string]any)["code"].(string)

	// 7. Full Skill Engine WeChat interaction flow for a C-end customer.
	eng := env.server.skillEngine()
	botCfg := skill.BotConfig{
		BotID:         b.ID,
		OwnerSenderID: "wx-owner-1",
		FallbackMode:  skill.FallbackMenuHint,
	}
	ctx := context.Background()

	// 7a. Send "菜单"
	rMenu, err := eng.HandleMessage(ctx, skill.InboundMessage{Bot: botCfg, SenderID: "wx-guest-1", Content: "菜单"})
	if err != nil || !rMenu.Handled || !strings.Contains(rMenu.Reply, "通用资源查询") || strings.Contains(rMenu.Reply, "远程电脑控制") {
		t.Fatalf("menu flow failed: err=%v res=%#v", err, rMenu)
	}

	// 7b. Send "查询 notfound" -> consume=false, should NOT use up the 1 free daily quota!
	rNoCharge, err := eng.HandleMessage(ctx, skill.InboundMessage{Bot: botCfg, SenderID: "wx-guest-1", Content: "查询 notfound"})
	if err != nil || !rNoCharge.Handled || rNoCharge.Consumed {
		t.Fatalf("no_charge flow failed: err=%v res=%#v", err, rNoCharge)
	}

	// 7c. Send "查询 第一条" -> uses the 1 free quota.
	rFirst, err := eng.HandleMessage(ctx, skill.InboundMessage{Bot: botCfg, SenderID: "wx-guest-1", Content: "查询 第一条"})
	if err != nil || !rFirst.Handled || !rFirst.Consumed || !strings.Contains(rFirst.Reply, "第一条") {
		t.Fatalf("first query failed: err=%v res=%#v", err, rFirst)
	}

	// 7d. Send "查询 第二条" -> denied (daily_free_limit=1 exhausted).
	rDenied, err := eng.HandleMessage(ctx, skill.InboundMessage{Bot: botCfg, SenderID: "wx-guest-1", Content: "查询 第二条"})
	if err != nil || !rDenied.Handled || rDenied.Kind != skill.ResultKindDenied || !strings.Contains(rDenied.Reply, "升级VIP") {
		t.Fatalf("expected denied after free limit: err=%v res=%#v", err, rDenied)
	}

	// 7e. Redeem VIP code!
	rRedeem, err := eng.HandleMessage(ctx, skill.InboundMessage{Bot: botCfg, SenderID: "wx-guest-1", Content: "兑换 " + vipCode})
	if err != nil || !rRedeem.Handled || rRedeem.Kind != skill.ResultKindSystemRedeem || !strings.Contains(rRedeem.Reply, "成功") {
		t.Fatalf("redeem failed: err=%v res=%#v", err, rRedeem)
	}

	// 7f. Send "查询 第二条" again -> now succeeds as VIP!
	rVIP, err := eng.HandleMessage(ctx, skill.InboundMessage{Bot: botCfg, SenderID: "wx-guest-1", Content: "查询 第二条"})
	if err != nil || !rVIP.Handled || rVIP.BilledType != skill.BilledVIP || !strings.Contains(rVIP.Reply, "VIP=是") {
		t.Fatalf("VIP query failed: err=%v res=%#v", err, rVIP)
	}

	// 7g. Send "开通" template skill.
	rTpl, err := eng.HandleMessage(ctx, skill.InboundMessage{Bot: botCfg, SenderID: "wx-guest-1", Content: "开通"})
	if err != nil || !rTpl.Handled || !strings.Contains(rTpl.Reply, "vip") {
		t.Fatalf("template skill failed: err=%v res=%#v", err, rTpl)
	}

	// 8. Verify Admin Customers, Usage Logs & Overview Stats APIs.
	custResp := doJSON("GET", "/api/customers?bot_id="+b.ID, "", http.StatusOK)
	if custResp["total"].(float64) < 1 {
		t.Fatalf("expected at least 1 customer, got %#v", custResp)
	}
	logsResp := doJSON("GET", "/api/skill-usage?bot_id="+b.ID, "", http.StatusOK)
	if len(logsResp["logs"].([]any)) < 3 {
		t.Fatalf("expected usage logs >= 3, got %#v", logsResp)
	}
	statsResp := doJSON("GET", "/api/overview/stats", "", http.StatusOK)
	if statsResp["bots_total"].(float64) < 1 || statsResp["customers_vip"].(float64) < 1 || statsResp["today_calls"].(float64) < 2 {
		t.Fatalf("unexpected overview stats: %#v", statsResp)
	}

	// 9. Builtin skill cannot be deleted; custom template skill can be deleted.
	allSkills := doJSON("GET", "/api/skills", "", http.StatusOK)["skills"].([]any)
	var builtinID string
	for _, raw := range allSkills {
		m := raw.(map[string]any)
		if m["kind"] == "builtin" {
			builtinID = m["id"].(string)
			break
		}
	}
	if builtinID == "" {
		t.Fatal("expected seeded builtin skill")
	}
	doJSON("DELETE", "/api/skills/"+builtinID, "", http.StatusBadRequest)
	doJSON("DELETE", "/api/skills/"+tplSkillID, "", http.StatusOK)

	// 10. Verify POST /api/ai-control/connect-token produces valid wb1.<base64url> token.
	ct := doJSON("POST", "/api/ai-control/connect-token", `{"bot_id":"`+b.ID+`"}`, http.StatusOK)
	tok := ct["token"].(string)
	if !strings.HasPrefix(tok, "wb1.") {
		t.Fatalf("expected wb1. token, got %q", tok)
	}
	rawPayload, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(tok, "wb1."))
	if err != nil {
		t.Fatalf("decode wb1 token: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(rawPayload, &parsed); err != nil {
		t.Fatalf("parse wb1 payload: %v", err)
	}
	if parsed["v"].(float64) != 1 || parsed["code"] == "" || parsed["server"] == "" {
		t.Fatalf("unexpected wb1 payload: %#v", parsed)
	}
	if !strings.Contains(ct["command"].(string), tok) {
		t.Fatalf("command missing token: %#v", ct["command"])
	}
}
