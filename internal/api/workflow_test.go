package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/bot"
	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/store"
)

func workflowTestJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func workflowTestDecode[T any](t *testing.T, data any) T {
	t.Helper()
	var dst T
	if err := json.Unmarshal([]byte(workflowTestJSON(t, data)), &dst); err != nil {
		t.Fatal(err)
	}
	return dst
}

func workflowTestDraft() store.WorkflowGraph {
	return store.WorkflowGraph{Name: "查询物流", Priority: 10, Nodes: []store.WorkflowNode{
		{ID: "msg", Type: "message", Label: "私聊", Match: "prefix", Keyword: "查订单"},
		{ID: "lookup", Type: "http", Label: "查询订单", URL: "https://example.com/order", Secret: "private-payload"},
		{ID: "check", Type: "condition", Label: "是否发货", Field: "nodes.lookup.state", Operator: "eq", Value: "shipped"},
		{ID: "track", Type: "http", Label: "查物流", URL: "https://example.com/track", Template: "{{nodes.lookup.tracking}}"},
		{ID: "reply", Type: "reply", Label: "回复", Template: "{{query}} 的运单 {{nodes.lookup.tracking}} {{nodes.track.status}}"},
		{ID: "other", Type: "reply", Label: "未发货", Template: "暂未发货"},
		{ID: "fallback", Type: "reply", Label: "服务异常", Template: "请稍后再试"},
	}, Edges: []store.WorkflowEdge{
		{From: "msg", To: "lookup", Port: "next"}, {From: "lookup", To: "check", Port: "next"}, {From: "lookup", To: "fallback", Port: "error"},
		{From: "check", To: "track", Port: "yes"}, {From: "check", To: "other", Port: "no"}, {From: "track", To: "reply", Port: "next"}, {From: "track", To: "fallback", Port: "error"},
	}}
}

func workflowTestPublish(t *testing.T, c sendAPIClient, path string, g store.WorkflowGraph) store.Workflow {
	t.Helper()
	f := workflowTestDecode[store.Workflow](t, c.request(t, "POST", path, workflowTestJSON(t, map[string]any{"graph": g}), "", 200))
	if f.Revision != 1 || f.Enabled || f.Published != nil || f.Version != 0 {
		t.Fatal("draft was not isolated from live state")
	}
	live := workflowTestDecode[store.Workflow](t, c.request(t, "POST", path+"/"+f.ID+"/publish", `{"revision":1}`, "", 200))
	if !live.Enabled || live.Version != 1 || live.Revision != 2 || live.Published == nil {
		t.Fatal("first publication did not activate version one")
	}
	return live
}

func TestWorkflowManagementVersionsAndCredentials(t *testing.T) {
	s, b, _ := setupBotSendEnv(t)
	owner := sendAPIOwner(t, s, b.UserID)
	another, err := s.Store.CreateUser("flow-other", "Other")
	if err != nil {
		t.Fatal(err)
	}
	other := sendAPIOwner(t, s, another.ID)
	path := "/api/bots/" + b.ID + "/workflows"
	graph := workflowTestDraft()
	bad := workflowTestDraft()
	bad.Nodes[1].URL = "https://127.0.0.1/x"
	owner.request(t, "POST", path, workflowTestJSON(t, map[string]any{"graph": bad}), "", 400)
	draft := owner.request(t, "POST", path, `{"graph":{"name":"未完成","nodes":[{"id":"m","type":"message","match":"any"}],"edges":[]}}`, "", 200)
	owner.request(t, "POST", path+"/"+draft["id"].(string)+"/publish", `{"revision":1}`, "", 400)
	f := workflowTestPublish(t, owner, path, graph)
	target := path + "/" + f.ID
	for _, check := range []struct{ method, suffix string }{
		{"GET", ""}, {"GET", "/messages"}, {"GET", "/runs"}, {"GET", "/skills"}, {"POST", ""}, {"POST", "/preview"},
		{"GET", "/" + f.ID + "/versions"}, {"POST", "/" + f.ID + "/publish"}, {"POST", "/" + f.ID + "/restore"}, {"POST", "/" + f.ID + "/token"},
		{"PUT", "/" + f.ID}, {"PATCH", "/" + f.ID}, {"DELETE", "/" + f.ID},
	} {
		other.request(t, check.method, path+check.suffix, `{"revision":2}`, "", 404)
	}
	owner.issue(t, "POST", b.ID).request(t, "GET", path, "", "", 401)
	owner.request(t, "POST", target+"/token", `{"revision":2}`, "", 400)
	owner.request(t, "GET", path, "", "", 200)
	if !f.Draft.Nodes[1].HasSecret || f.Draft.Nodes[1].Secret != "" || !f.Published.Nodes[1].HasSecret {
		t.Fatal("credential metadata incorrect")
	}
	graph.Name = "草稿第二版"
	graph.Nodes[1].URL = "https://example.com/moved"
	graph.Nodes[1].Secret = ""
	save := func(rev int, want int) map[string]any {
		return owner.request(t, "PUT", target, workflowTestJSON(t, map[string]any{"graph": graph, "revision": rev}), "", want)
	}
	save(2, 400)
	graph.Nodes[1].ClearSecret = true
	edit := workflowTestDecode[store.Workflow](t, save(2, 200))
	if edit.Revision != 3 || edit.Version != 1 || edit.Published.Name != "查询物流" || edit.Draft.Name != "草稿第二版" || edit.Draft.Nodes[1].HasSecret {
		t.Fatal("editing a draft changed the live version")
	}
	before, err := s.Store.(store.WorkflowStore).GetWorkflow(b.UserID, b.ID, f.ID)
	if err != nil || before.LiveSecrets["lookup"] != "private-payload" || len(before.Secrets) > 0 {
		t.Fatal("published credentials changed before publish")
	}
	save(2, 409)
	owner.request(t, "POST", target+"/publish", `{"revision":2}`, "", 409)
	owner.request(t, "POST", target+"/publish", `{"revision":3}`, "", 200)
	versions := workflowTestDecode[[]store.WorkflowVersion](t, owner.request(t, "GET", target+"/versions", "", "", 200)["items"])
	if len(versions) != 2 || versions[0].Version != 2 || versions[1].Graph.Name != "查询物流" || versions[1].Graph.Nodes[1].Secret != "" {
		t.Fatal("immutable history missing or credential exposed")
	}
	owner.request(t, "POST", target+"/restore", `{"revision":4,"version":99}`, "", 404)
	restored := workflowTestDecode[store.Workflow](t, owner.request(t, "POST", target+"/restore", `{"revision":4,"version":1}`, "", 200))
	if restored.Version != 2 || restored.Published.Name != "草稿第二版" || restored.Draft.Name != "查询物流" || restored.Draft.Nodes[1].HasSecret {
		t.Fatal("restore changed online version or revived an old token")
	}
	owner.request(t, "PATCH", target, `{"revision":5,"enabled":false}`, "", 200)
	owner.request(t, "DELETE", target, `{"revision":5}`, "", 409)
	owner.request(t, "DELETE", target, `{"revision":6}`, "", 200)
	if got := owner.request(t, "GET", path, "", "", 200)["items"].([]any); len(got) != 1 {
		t.Fatal("deleted workflow still listed")
	}
}

func TestWorkflowSimulatesBranchesWithoutEffects(t *testing.T) {
	s, b, p := setupBotSendEnv(t)
	owner := sendAPIOwner(t, s, b.UserID)
	path := "/api/bots/" + b.ID + "/workflows"
	g := workflowTestDraft()
	simulate := func(input, mocks string, want int) map[string]any {
		return owner.request(t, "POST", path+"/preview", workflowTestJSON(t, map[string]any{"graph": g, "sample": map[string]any{"text": input, "response_json": mocks}}), "", want)
	}
	simulate("查订单 TEST", "{}", 400)
	g.Nodes[1].Secret = ""
	g.Nodes[1].URL = "" // templates can be tried before the real integration is configured
	for _, tc := range []struct{ text, mocks, status, last, content string }{
		{"查订单 TEST", `{"lookup":{"state":"shipped","tracking":99999999999999999999},"track":{"status":"运输中"}}`, "succeeded", "reply", "TEST 的运单 99999999999999999999 运输中"},
		{"查订单 TEST", `{"lookup":{"state":"pending"}}`, "succeeded", "other", "暂未发货"},
		{"查订单 TEST", `{"lookup":{"_error":true}}`, "succeeded", "fallback", "请稍后再试"},
		{"菜单", "{}", "skipped", "", ""}, {"其他消息", "{}", "skipped", "", ""},
	} {
		res := simulate(tc.text, tc.mocks, 200)
		steps := workflowTestDecode[[]store.WorkflowStep](t, res["steps"])
		if res["status"] != tc.status {
			t.Fatalf("unexpected preview state %v", res)
		}
		if tc.last == "" {
			if len(steps) != 0 {
				t.Fatal("unmatched message went through graph")
			}
			continue
		}
		if len(steps) == 0 || steps[len(steps)-1].NodeID != tc.last || steps[len(steps)-1].Content != tc.content || steps[len(steps)-1].JobID != "" {
			t.Fatalf("unexpected preview output: %+v", steps)
		}
	}
	simulate("查订单 TEST", "[]", 400)
	for _, suffix := range []string{"", "/runs"} {
		if items := owner.request(t, "GET", path+suffix, "", "", 200)["items"].([]any); len(items) > 0 {
			t.Fatal("simulation persisted a workflow or run")
		}
	}
	if _, err := s.Store.(store.WorkflowStore).ClaimWorkflowRun(time.Now().Unix()); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("simulation enqueued work")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.messages) != 0 {
		t.Fatal("simulation sent a message")
	}
}

func TestWorkflowInboundExecutionDebugAndReplay(t *testing.T) {
	s, db, cookie, _, u, _ := newRouterTestServer(t)
	s.BotManager = bot.NewManager(s.Store, nil, nil, "http://localhost")
	t.Cleanup(s.BotManager.StopAll)
	s.SetupSkillHub()
	p := &ruleProvider{}
	name := "flow-" + t.Name()
	provider.Register(name, func() provider.Provider { return p })
	b, err := db.CreateBot(u.ID, "Workflow", name, "flow1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.BotManager.StartBot(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	owner := sendAPIClient{handler: s.Handler(), session: cookie.Value}
	path := "/api/bots/" + b.ID + "/workflows"
	owner.request(t, "POST", "/api/bots/"+b.ID+"/rules", `{"name":"兜底","priority":1,"match":"contains","keyword":"订单","then":{"target":"reply","template":"不应执行"}}`, "", 200)
	f := workflowTestPublish(t, owner, path, workflowTestDraft())
	in := provider.InboundMessage{ExternalID: "7654", Sender: "alice", ContextToken: "alice-ctx", Items: []provider.MessageItem{{Type: "text", Text: "查订单 A1038"}}}
	p.inbound(in)
	p.inbound(in)
	run, err := db.ClaimWorkflowRun(time.Now().Unix())
	if err != nil || run.WorkflowID != f.ID || run.MessageID == 0 || run.Version != 1 || run.Trigger != "message" {
		t.Fatalf("expected one pending message workflow, got %v", err)
	}
	if matched, err := db.HasRuleRun(b.ID, run.MessageID); err != nil || matched {
		t.Fatal("a workflow and a simple rule processed the same message")
	}
	var calls int
	client := &http.Client{Transport: webhookTransport(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		calls++
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["run_id"] != run.ID || body["bot_id"] != b.ID || body["workflow_id"] != f.ID ||
			body["sender_id"] != "alice" || body["text"] != "查订单 A1038" || body["message_id"] != fmt.Sprint(run.MessageID) || r.Method != "POST" {
			t.Error("unexpected HTTP node payload")
		}
		node, target, auth, query := "lookup", "/order", "Bearer private-payload", "A1038"
		response := `{"state":"shipped","tracking":"SF123","private":"server-private"}`
		if calls == 2 {
			node, target, auth, query = "track", "/track", "", "SF123"
			response = `{"status":"运输中"}`
		}
		if body["node_id"] != node || body["query"] != query || r.URL.String() != "https://example.com"+target ||
			r.Header.Get("Idempotency-Key") != run.ID+":"+node || r.Header.Get("Authorization") != auth {
			t.Errorf("incorrect HTTP target, credentials, query or key for %s", node)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
	})}
	if err := s.executeWorkflow(t.Context(), client, db, run); err != nil {
		t.Fatal(err)
	}
	assertPrivate := func(v any) {
		t.Helper()
		raw := workflowTestJSON(t, v)
		for _, private := range []string{"A1038", "alice", "SF123", "server-private", "运输中", "private-payload"} {
			if strings.Contains(raw, private) {
				t.Fatal("private message or HTTP data leaked through debug history or replay")
			}
		}
	}
	getRun := func() store.WorkflowRun {
		t.Helper()
		res := owner.request(t, "GET", path+"/runs?workflow="+f.ID, "", "", 200)
		assertPrivate(res)
		runs := workflowTestDecode[[]store.WorkflowRun](t, res["items"])
		if len(runs) != 1 || runs[0].ID != run.ID || len(runs[0].Steps) != 5 {
			t.Fatalf("unexpected execution count or trace: %+v", runs)
		}
		return runs[0]
	}
	queued := getRun()
	last := queued.Steps[4]
	if queued.Status != "queued" || last.JobID == "" || last.Status != "queued" || last.NodeID != "reply" || queued.Steps[2].Port != "yes" {
		t.Fatalf("unexpected workflow queue outcome: %+v", queued)
	}
	startTestSendWorker(t, s)
	awaitJob(t, db, last.JobID, "accepted")
	if got := getRun(); got.Status != "succeeded" || got.Steps[4].Status != "accepted" {
		t.Fatalf("provider acceptance not reflected in workflow outcome: %+v", got)
	}
	messages := func(suffix string) []store.DebugMessage {
		t.Helper()
		res := owner.request(t, "GET", path+"/messages"+suffix, "", "", 200)
		assertPrivate(res)
		return workflowTestDecode[[]store.DebugMessage](t, res["items"])
	}
	history := messages("")
	if len(history) != 1 || history[0].MessageID != run.MessageID || history[0].Route != "workflow" || !history[0].Replayable ||
		history[0].Version != 1 || history[0].RunID != run.ID || history[0].Status != "succeeded" || history[0].WorkflowID != f.ID ||
		len(history[0].Steps) != 6 || history[0].Steps[0].NodeID != "received" || history[0].Steps[5].Status != "accepted" {
		t.Fatalf("unexpected inbound trace: %+v", history)
	}
	if len(messages("?before="+fmt.Sprint(run.MessageID))) != 0 {
		t.Fatal("history cursor returned an already seen message")
	}
	replay := func(base string, id int64, want int) map[string]any {
		t.Helper()
		sample := map[string]any{"message_id": id, "response_json": `{"lookup":{"state":"shipped","tracking":"SF123"},"track":{"status":"运输中"}}`}
		res := owner.request(t, "POST", base+"/preview", workflowTestJSON(t, map[string]any{"graph": f.Draft, "sample": sample}), "", want)
		assertPrivate(res)
		return res
	}
	res := replay(path, run.MessageID, 200)
	steps := workflowTestDecode[[]store.WorkflowStep](t, res["steps"])
	if res["status"] != "succeeded" || len(steps) != 5 || steps[4].NodeID != "reply" || steps[4].JobID != "" {
		t.Fatal("history replay missed the expected branch or sent a message")
	}
	otherBot, err := db.CreateBot(u.ID, "Other", name, "flow2", nil)
	if err != nil {
		t.Fatal(err)
	}
	replay("/api/bots/"+otherBot.ID+"/workflows", run.MessageID, 404)
	getRun()
	p.mu.Lock()
	delivered := len(p.messages) == 1 && p.messages[0].Recipient == "alice" && p.messages[0].Text == "A1038 的运单 SF123 运输中"
	p.mu.Unlock()
	if calls != 2 || !delivered {
		t.Fatal("duplicate execution or incorrect workflow delivery")
	}
	in.ExternalID, in.Items = "7655", []provider.MessageItem{{Type: "text", Text: "菜单"}}
	p.inbound(in)
	history = messages("")
	if len(history) != 2 || history[0].Route != "system" || history[0].Replayable {
		t.Fatalf("system command must not be replayable: %+v", history)
	}
	replay(path, history[0].MessageID, 404)
}

func workflowTestNotification(trigger store.WorkflowNode, template string) store.WorkflowGraph {
	return store.WorkflowGraph{
		Name:  "通知号主",
		Nodes: []store.WorkflowNode{trigger, {ID: "alert", Type: "owner", Template: template}},
		Edges: []store.WorkflowEdge{{From: trigger.ID, Port: "next", To: "alert"}},
	}
}

// The ilink fixtures have a local binding only. Inspect the durable queue without starting a provider.
func workflowAssertNotification(t *testing.T, s *Server, run *store.WorkflowRun, content string) {
	t.Helper()
	repo := s.Store.(store.WorkflowStore)
	if err := s.executeWorkflow(t.Context(), nil, repo, run); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetWorkflowRun(run.UserID, run.BotID, run.ID)
	if err != nil || got.Status != "succeeded" || len(got.Steps) != 2 || got.Steps[1].Status != "queued" {
		t.Fatalf("expected a queued owner notification: %v %+v", err, got)
	}
	if strings.Contains(workflowTestJSON(t, got), content) {
		t.Fatal("notification body exposed in workflow trace")
	}
	job, err := s.Store.(store.SendJobStore).GetSendJob(got.Steps[1].JobID)
	if err != nil {
		t.Fatal(err)
	}
	var req sendRequest
	if json.Unmarshal(job.Payload, &req) != nil || req.Type != "text" || req.To != "wechat-owner" || req.Content != content {
		t.Fatal("queued owner notification has wrong destination or content")
	}
}

func TestWorkflowWebhookScopeRotationAndIdempotency(t *testing.T) {
	s, db, cookie, _, u, _ := newRouterTestServer(t)
	b, err := db.CreateBot(u.ID, "Workflow", "ilink", "test-bot", json.RawMessage(`{"ilink_user_id":"wechat-owner"}`))
	if err != nil {
		t.Fatal(err)
	}
	owner := sendAPIClient{handler: s.Handler(), session: cookie.Value}
	path := "/api/bots/" + b.ID + "/workflows"
	g := workflowTestNotification(store.WorkflowNode{ID: "start", Type: "webhook"}, "告警 {{payload.subject}}")
	f := workflowTestPublish(t, owner, path, g)
	target := path + "/" + f.ID
	hook := "/bot/v1/workflows/" + b.ID + "/" + f.ID
	issue := func(revision int) sendAPIClient {
		t.Helper()
		res := owner.request(t, "POST", target+"/token", fmt.Sprintf(`{"revision":%d}`, revision), "", 200)
		token, _ := res["token"].(string)
		meta := workflowTestDecode[store.Workflow](t, res["workflow"])
		if !meta.HasToken || !strings.HasPrefix(token, "wbf_") || len(token) != 47 ||
			strings.Contains(workflowTestJSON(t, owner.request(t, "GET", path, "", "", 200)), token) {
			t.Fatal("workflow credential was not issued once and masked thereafter")
		}
		return sendAPIClient{handler: owner.handler, token: token}
	}
	caller := issue(2)
	owner.request(t, "POST", hook, "{}", "", 401)
	owner.issue(t, "POST", b.ID).request(t, "POST", hook, "{}", "", 401)
	caller.request(t, "POST", sendAPIPath, sendTestBody, "", 401)
	caller.request(t, "GET", path, "", "", 401)
	other := workflowTestPublish(t, owner, path, g)
	caller.request(t, "POST", "/bot/v1/workflows/"+b.ID+"/"+other.ID, "{}", "", 401)
	for _, invalid := range []string{"", "null", "[]", "{}{}", `{"field":"` + strings.Repeat("x", 256<<10) + `"}`} {
		caller.request(t, "POST", hook, invalid, "", 400)
	}
	caller.request(t, "POST", hook, "{}", strings.Repeat("x", 201), 400)
	const payload = `{"subject":"internal-only-incident","to":"different-recipient"}`
	first := caller.request(t, "POST", hook, payload, "dedup-event-A", 202)
	again := caller.request(t, "POST", hook, payload, "dedup-event-A", 202)
	if first["duplicate"] != false || again["duplicate"] != true || again["run_id"] != first["run_id"] {
		t.Fatal("webhook retry did not return the original receipt")
	}
	run, err := db.ClaimWorkflowRun(time.Now().Unix())
	if err != nil || run.ID != first["run_id"] || run.Trigger != "webhook" || run.WorkflowID != f.ID {
		t.Fatalf("missing webhook run: %v", err)
	}
	workflowAssertNotification(t, s, run, "告警 internal-only-incident")
	runs, err := db.ListWorkflowRuns(u.ID, b.ID, "")
	if err != nil || len(runs) != 1 || strings.Contains(workflowTestJSON(t, runs), "internal-only-incident") {
		t.Fatal("webhook created extra runs or exposed a private payload")
	}
	current := issue(3)
	caller.request(t, "POST", hook, "{}", "", 401)
	owner.request(t, "PATCH", target, `{"revision":4,"enabled":false}`, "", 200)
	current.request(t, "POST", hook, "{}", "", 409)
	owner.request(t, "PATCH", target, `{"revision":5,"enabled":true}`, "", 200)
	revoked := owner.request(t, "POST", target+"/token", `{"revision":6,"revoke":true}`, "", 200)
	if revoked["token"] != "" || workflowTestDecode[store.Workflow](t, revoked["workflow"]).HasToken {
		t.Fatal("workflow token still marked active after revocation")
	}
	current.request(t, "POST", hook, "{}", "", 401)
}

type workflowTestClock struct{ at time.Time }

func (c workflowTestClock) Now() time.Time { return c.at }

func TestWorkflowScheduleAndMissedWindow(t *testing.T) {
	s, db, cookie, _, u, _ := newRouterTestServer(t)
	b, err := db.CreateBot(u.ID, "Workflow", "ilink", "test-bot", json.RawMessage(`{"ilink_user_id":"wechat-owner"}`))
	if err != nil {
		t.Fatal(err)
	}
	owner := sendAPIClient{handler: s.Handler(), session: cookie.Value}
	path := "/api/bots/" + b.ID + "/workflows"
	g := workflowTestNotification(store.WorkflowNode{ID: "start", Type: "schedule", At: "09:20", Timezone: "Asia/Kuala_Lumpur"}, "请查看日报")
	f := workflowTestPublish(t, owner, path, g)
	due := time.Unix(f.NextRunAt, 0)
	if f.NextRunAt == 0 || due.UTC().Format("15:04") != "01:20" {
		t.Fatalf("schedule publication ignored local timezone: %v", due)
	}
	tick := func(at time.Time) {
		t.Helper()
		db.SetClock(workflowTestClock{at})
		if err := s.workflowScheduleTick(db, at); err != nil {
			t.Fatal(err)
		}
	}
	tick(due.Add(-time.Second))
	if runs, err := db.ListWorkflowRuns(u.ID, b.ID, f.ID); err != nil || len(runs) > 0 {
		t.Fatal("schedule fired before its local time")
	}
	tick(due)
	tick(due)
	run, err := db.ClaimWorkflowRun(due.Unix())
	if err != nil || run.Trigger != "schedule" || run.CreatedAt != f.NextRunAt || run.WorkflowID != f.ID {
		t.Fatalf("schedule not triggered at expected time: %v", err)
	}
	workflowAssertNotification(t, s, run, "请查看日报")
	next, err := db.GetWorkflow(u.ID, b.ID, f.ID)
	if err != nil || next.NextRunAt != due.Add(24*time.Hour).Unix() || next.Revision != f.Revision {
		t.Fatal("schedule did not atomically advance to tomorrow")
	}
	tick(due.Add(24*time.Hour + scheduleGrace))
	next, err = db.GetWorkflow(u.ID, b.ID, f.ID)
	if err != nil || next.NextRunAt != due.Add(48*time.Hour).Unix() {
		t.Fatal("overdue occurrence did not advance past the missed window")
	}
	if runs, err := db.ListWorkflowRuns(u.ID, b.ID, f.ID); err != nil || len(runs) != 1 {
		t.Fatalf("duplicate or expired schedule was enqueued: %v", err)
	}
}
