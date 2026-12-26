package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/bot"
	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/store"
)

const orderDraft = `{"name":"订单查询","priority":10,"match":"prefix","keyword":"查订单",
"url":"https://example.com/orders","field":"data.state","operator":"eq","value":"shipped",
"then":{"target":"reply","template":"{{query}} 已发货 {{response.data.tracking}}"},
"else":{"target":"reply","template":"{{query}} 未发货"},
"on_error":{"target":"owner","template":"查询失败 {{sender_id}}"}}`

func TestRuleManagementIsolationAndRevision(t *testing.T) {
	s, b, _ := setupBotSendEnv(t)
	owner := sendAPIOwner(t, s, b.UserID)
	another, err := s.Store.CreateUser("another-owner", "Another")
	if err != nil {
		t.Fatal(err)
	}
	other := sendAPIOwner(t, s, another.ID)
	path := "/api/bots/" + b.ID + "/rules"
	invalid := strings.Replace(orderDraft, "https://example.com", "https://127.0.0.1", 1)
	owner.request(t, "POST", path, invalid, "", 400)
	owner.request(t, "POST", path, orderDraft+"{}", "", 400)
	owner.request(t, "POST", path, strings.Replace(orderDraft, "{{query}}", "{{unknown}}", 1), "", 400)
	draft := strings.Replace(orderDraft, "{", `{"secret":"private-payload",`, 1)
	res := owner.request(t, "POST", path, draft, "", 200)
	id := res["id"].(string)
	rulePath := path + "/" + id
	if res["revision"] != float64(1) || res["has_secret"] != true || res["enabled"] != true || res["secret"] != nil {
		t.Fatal("unexpected rule fields")
	}
	owner.request(t, "GET", path, "", "", 200)
	for _, tc := range []struct{ method, endpoint string }{
		{"POST", path}, {"GET", path}, {"POST", path + "/preview"}, {"GET", rulePath + "/runs"},
		{"PUT", rulePath}, {"PATCH", rulePath}, {"DELETE", rulePath},
	} {
		other.request(t, tc.method, tc.endpoint, draft, "", 404)
	}
	owner.issue(t, "POST", b.ID).request(t, "GET", path, "", "", 401)
	repo := s.Store.(store.RuleStore)
	update := strings.Replace(orderDraft, "{", `{"revision":1,`, 1)
	moved := strings.Replace(update, "/orders", "/unrelated", 1)
	owner.request(t, "PUT", rulePath, moved, "", 400)
	owner.request(t, "PUT", rulePath, `{"revision":1,"name":"静态回复","match":"exact","keyword":"查订单","then":{"target":"reply","template":"请提供订单号"}}`, "", 400)
	owner.request(t, "PUT", rulePath, update, "", 200)
	rule, err := repo.GetRule(b.UserID, b.ID, id)
	if err != nil || rule.Secret != "private-payload" || rule.Revision != 2 {
		t.Fatal("edit lost stored secret")
	}
	owner.request(t, "PUT", rulePath, update, "", 409)
	owner.request(t, "PATCH", rulePath, `{"enabled":false,"revision":1}`, "", 409)
	clear := strings.Replace(moved, `"revision":1`, `"revision":2,"clear_secret":true`, 1)
	if owner.request(t, "PUT", rulePath, clear, "", 200)["has_secret"] != false {
		t.Fatal("secret was not cleared")
	}
	if owner.request(t, "PATCH", rulePath, `{"enabled":false,"revision":3}`, "", 200)["enabled"] != false {
		t.Fatal("pause ignored")
	}
	owner.request(t, "DELETE", rulePath, "", "", 200)
	owner.request(t, "GET", rulePath+"/runs", "", "", 404)
}

func TestRuleStaticAndReflectedToken(t *testing.T) {
	s, b, _ := setupBotSendEnv(t)
	owner := sendAPIOwner(t, s, b.UserID)
	path := "/api/bots/" + b.ID + "/rules"
	repo, jobs := s.Store.(store.RuleStore), s.Store.(store.SendJobStore)
	in := bot.InboundContext{Bot: b, MsgType: "text", Message: provider.InboundMessage{Sender: "alice"}}
	execute := func(config, text string, messageID int64, client *http.Client) store.RuleRun {
		t.Helper()
		id := owner.request(t, "POST", path, config, "", 200)["id"].(string)
		in.Content, in.SourceMessageDBID = text, messageID
		if !s.queueMessageRule(in) {
			t.Fatal("rule did not match")
		}
		run, err := repo.ClaimRuleRun(time.Now().Unix())
		if err != nil {
			t.Fatal(err)
		}
		if err := s.executeRuleRun(t.Context(), client, repo, jobs, run); err != nil {
			t.Fatal(err)
		}
		items, err := repo.ListRuleRuns(b.UserID, b.ID, id)
		if err != nil || len(items) != 1 {
			t.Fatalf("missing receipt: %v", err)
		}
		return items[0]
	}
	// No HTTP client is necessary for a static reply.
	static := execute(`{"name":"引导","match":"exact","keyword":"帮助一下","then":{"target":"reply","template":"你好 {{sender_id}}"}}`, "帮助一下", 101, nil)
	if static.Status != "queued" || static.Branch != "then" || static.HTTPStatus != 0 {
		t.Fatalf("unexpected static reply: %+v", static)
	}
	config := strings.Replace(orderDraft, "{", `{"secret":"private-token",`, 1)
	client := &http.Client{Transport: webhookTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":{"state":"shipped","tracking":"Bearer private-token"}}`))}, nil
	})}
	failed := execute(config, "查订单 A1", 102, client)
	if failed.Status != "failed" || failed.JobID != "" || !strings.Contains(failed.Detail, "令牌") || strings.Contains(failed.Detail, "private-token") {
		t.Fatal("reflected bearer token was not safely rejected")
	}
}

func TestRulePreviewHasNoSideEffects(t *testing.T) {
	s, b, p := setupBotSendEnv(t)
	owner := sendAPIOwner(t, s, b.UserID)
	path := "/api/bots/" + b.ID + "/rules"
	for _, tc := range []struct{ sample, branch, content string }{
		{`{"text":"菜单"}`, "", ""},
		{`{"text":"无关"}`, "", ""},
		{`{"text":"查订单 A1","response":{"data":{"state":"shipped","tracking":99999999999999999999}}}`, "then", "A1 已发货 99999999999999999999"},
		{`{"text":"查订单 A1","response":{"data":{"state":"pending"}}}`, "else", "A1 未发货"},
		{`{"text":"查订单 A1","sender_id":"alice","failed":true}`, "error", "查询失败 alice"},
	} {
		res := owner.request(t, "POST", path+"/preview", `{"rule":`+orderDraft+`,"sample":`+tc.sample+`}`, "", 200)
		if res["branch"] != tc.branch || res["content"] != tc.content || res["matched"] != (tc.branch != "") {
			t.Fatalf("unexpected preview: %v", res)
		}
	}
	if len(owner.request(t, "GET", path, "", "", 200)["items"].([]any)) > 0 {
		t.Fatal("preview created rule")
	}
	if _, err := s.Store.(store.RuleStore).ClaimRuleRun(time.Now().Unix()); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("preview enqueued a run")
	}
	if len(p.messages) != 0 {
		t.Fatal("preview sent a message")
	}
}

type ruleProvider struct {
	auditProvider
	inbound func(provider.InboundMessage)
}

func (p *ruleProvider) Start(_ context.Context, opt provider.StartOptions) error {
	p.inbound = opt.OnMessage
	return nil
}

func TestRulePrivateInboundThroughWorkerAndQueue(t *testing.T) {
	s, _, cookie, _, u, _ := newRouterTestServer(t)
	s.BotManager = bot.NewManager(s.Store, nil, nil, "http://localhost")
	t.Cleanup(s.BotManager.StopAll)
	s.SetupSkillHub()
	p := &ruleProvider{}
	name := "rules-" + t.Name()
	provider.Register(name, func() provider.Provider { return p })
	b, err := s.Store.CreateBot(u.ID, "Rules", name, "r1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.BotManager.StartBot(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	owner := sendAPIClient{handler: s.Handler(), session: cookie.Value}
	path := "/api/bots/" + b.ID + "/rules"
	// The older, overlapping rule has lower priority.
	other := owner.request(t, "POST", path, `{"name":"兜底","keyword":"订单","match":"contains","priority":80,"then":{"target":"reply","template":"备用回复"}}`, "", 200)
	created := owner.request(t, "POST", path, strings.Replace(orderDraft, "{", `{"secret":"private-payload",`, 1), "", 200)
	id := created["id"].(string)
	in := provider.InboundMessage{Sender: "alice", ContextToken: "alice-ctx", ExternalID: "321", Items: []provider.MessageItem{{Type: "text", Text: "查订单 A1038"}}}
	p.inbound(in)
	p.inbound(in)
	repo := s.Store.(store.RuleStore)
	runs, err := repo.ListRuleRuns(u.ID, b.ID, id)
	if err != nil || len(runs) != 1 || runs[0].Status != "pending" {
		t.Fatalf("expected one pending run: %v %+v", err, runs)
	}
	if low, err := repo.ListRuleRuns(u.ID, b.ID, other["id"].(string)); err != nil || len(low) != 0 {
		t.Fatal("more than one rule matched")
	}
	runID := runs[0].ID
	var calls atomic.Int32
	client := &http.Client{Transport: webhookTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		defer r.Body.Close()
		var payload map[string]any
		if json.NewDecoder(r.Body).Decode(&payload) != nil || len(payload) != 7 || payload["bot_id"] != b.ID || payload["query"] != "A1038" || payload["sender_id"] != "alice" || payload["text"] != "查订单 A1038" || payload["run_id"] != runID ||
			r.Method != "POST" || r.URL.String() != "https://example.com/orders" || r.Header.Get("Authorization") != "Bearer private-payload" || r.Header.Get("Idempotency-Key") != runID {
			t.Error("unexpected lookup payload or headers")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":{"state":"shipped","tracking":"SF123"}}`))}, nil
	})}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); s.runRuleWorker(ctx, client) }()
	t.Cleanup(func() { cancel(); <-done })
	startTestSendWorker(t, s)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		runs, err = repo.ListRuleRuns(u.ID, b.ID, id)
		if err != nil || len(runs) != 1 {
			t.Fatalf("missing receipt: %v", err)
		}
		if runs[0].Status == "accepted" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	receipt := runs[0]
	if receipt.Status != "accepted" || receipt.HTTPStatus != 200 || receipt.JobID == "" || receipt.Branch != "then" || calls.Load() != 1 {
		t.Fatalf("bad receipt: %+v", receipt)
	}
	raw, _ := json.Marshal(owner.request(t, "GET", path+"/"+id+"/runs", "", "", 200))
	for _, private := range []string{"alice", "A1038", "SF123", "private-payload"} {
		if strings.Contains(string(raw), private) {
			t.Fatal("history exposed private fields")
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.messages) != 1 || p.messages[0].Recipient != "alice" || p.messages[0].Text != "A1038 已发货 SF123" {
		t.Fatalf("unexpected delivery: %+v", p.messages)
	}
}

func TestRuleRoutingGuardsAndFailedLookup(t *testing.T) {
	s, b, _ := setupBotSendEnv(t)
	owner := sendAPIOwner(t, s, b.UserID)
	path := "/api/bots/" + b.ID + "/rules"
	id := owner.request(t, "POST", path, strings.Replace(orderDraft, `"owner"`, `"none"`, 1), "", 200)["id"].(string)
	in := bot.InboundContext{Bot: b, SourceMessageDBID: 55, MsgType: "text", Content: "查订单 A", Message: provider.InboundMessage{Sender: "alice"}}
	group, media := in, in
	group.Message.GroupID = "group"
	media.MsgType = "file"
	if s.queueMessageRule(group) || s.queueMessageRule(media) {
		t.Fatal("matched unsupported message")
	}
	c, err := s.Store.UpsertCustomer(b.ID, "alice")
	if err != nil {
		t.Fatal(err)
	}
	blocked := true
	if err := s.Store.UpdateCustomer(c.ID, store.CustomerPatch{Blocked: &blocked}); err != nil {
		t.Fatal(err)
	}
	if s.queueMessageRule(in) {
		t.Fatal("matched blocked visitor")
	}
	blocked = false
	if err := s.Store.UpdateCustomer(c.ID, store.CustomerPatch{Blocked: &blocked}); err != nil {
		t.Fatal(err)
	}
	if !s.queueMessageRule(in) || !s.queueMessageRule(in) {
		t.Fatal("did not retain ownership of already processed message")
	}
	repo := s.Store.(store.RuleStore)
	run, err := repo.ClaimRuleRun(time.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: webhookTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("private-payload"))}, nil
	})}
	if err := s.executeRuleRun(t.Context(), client, repo, s.Store.(store.SendJobStore), run); err != nil {
		t.Fatal(err)
	}
	items, err := repo.ListRuleRuns(b.UserID, b.ID, id)
	if err != nil || len(items) != 1 || items[0].HTTPStatus != 503 || items[0].Status != "failed" || items[0].Branch != "error" || items[0].JobID != "" || strings.Contains(items[0].Detail, "private-payload") {
		t.Fatalf("unexpected failure: %+v, %v", items, err)
	}
}

func TestRuleErrorNotifiesBoundOwnerOnly(t *testing.T) {
	s, accountBot, _ := setupBotSendEnv(t)
	b, err := s.Store.CreateBot(accountBot.UserID, "Owner", "ilink", "rule-test-id", json.RawMessage(`{"ilink_user_id":"wechat-owner"}`))
	if err != nil {
		t.Fatal(err)
	}
	owner := sendAPIOwner(t, s, b.UserID)
	path := "/api/bots/" + b.ID + "/rules"
	id := owner.request(t, "POST", path, orderDraft, "", 200)["id"].(string)
	in := bot.InboundContext{Bot: b, SourceMessageDBID: 66, MsgType: "text", Content: "查订单 A", Message: provider.InboundMessage{Sender: "visitor"}}
	if !s.queueMessageRule(in) {
		t.Fatal("expected a rule match")
	}
	repo, jobs := s.Store.(store.RuleStore), s.Store.(store.SendJobStore)
	run, err := repo.ClaimRuleRun(time.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: webhookTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("invalid JSON"))}, nil
	})}
	if err := s.executeRuleRun(t.Context(), client, repo, jobs, run); err != nil {
		t.Fatal(err)
	}
	items, err := repo.ListRuleRuns(b.UserID, b.ID, id)
	if err != nil || len(items) != 1 || items[0].Branch != "error" || items[0].Target != "owner" || items[0].Status != "queued" {
		t.Fatalf("missing owner notification: %+v, %v", items, err)
	}
	job, err := jobs.GetSendJob(items[0].JobID)
	if err != nil {
		t.Fatal(err)
	}
	var msg sendRequest
	if err := json.Unmarshal(job.Payload, &msg); err != nil || msg.To != "wechat-owner" || msg.Content != "查询失败 visitor" {
		t.Fatalf("notification addressed incorrectly: %+v, %v", msg, err)
	}
	owner.request(t, "PATCH", path+"/"+id, `{"revision":1,"enabled":false}`, "", 200)
	in.SourceMessageDBID++
	if s.queueMessageRule(in) {
		t.Fatal("paused rule consumed a new message")
	}
	job, err = jobs.GetSendJob(job.ID)
	if err != nil || job.Status != "failed" || string(job.Payload) != "{}" {
		t.Fatal("paused rule left an owner notification in the delivery queue")
	}
}
