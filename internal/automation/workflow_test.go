package automation

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/openilink/openilink-hub/internal/store"
)

func workflowChain(nodes ...store.WorkflowNode) store.WorkflowGraph {
	g := store.WorkflowGraph{Name: "通知", Priority: 10, Nodes: nodes}
	for i := 1; i < len(nodes); i++ {
		g.Edges = append(g.Edges, store.WorkflowEdge{From: nodes[i-1].ID, To: nodes[i].ID, Port: "next"})
	}
	return g
}

func orderWorkflow() store.WorkflowGraph {
	g := workflowChain(
		store.WorkflowNode{ID: "start", Type: "message", Match: "prefix", Keyword: "查订单"},
		store.WorkflowNode{ID: "lookup", Type: "http", URL: "https://example.com/lookup"},
		store.WorkflowNode{ID: "check", Type: "condition", Field: "nodes.lookup.data.state", Operator: "eq", Value: "shipped"},
	)
	g.Nodes = append(g.Nodes,
		store.WorkflowNode{ID: "tracking", Type: "reply", Template: "{{query}} 运单号 {{ nodes.lookup.data.tracking }}"},
		store.WorkflowNode{ID: "wait", Type: "reply", Template: "{{query}} 待发货"},
		store.WorkflowNode{ID: "alert", Type: "owner", Template: "查询异常 {{sender_id}}"},
		store.WorkflowNode{ID: "done", Type: "end"},
	)
	g.Edges = append(g.Edges,
		store.WorkflowEdge{From: "check", Port: "yes", To: "tracking"},
		store.WorkflowEdge{From: "check", Port: "no", To: "wait"},
		store.WorkflowEdge{From: "lookup", Port: "error", To: "alert"},
		store.WorkflowEdge{From: "tracking", Port: "next", To: "done"},
		store.WorkflowEdge{From: "wait", Port: "next", To: "done"},
		store.WorkflowEdge{From: "alert", Port: "next", To: "done"},
	)
	return g
}

func TestWorkflowMatchAndDraft(t *testing.T) {
	if err := ValidateWorkflow(nil, false); err == nil {
		t.Fatal("nil draft")
	}
	g := orderWorkflow()
	if err := ValidateWorkflow(&g, true); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode, text, query string
		ok                bool
	}{
		{"any", "  无关  ", "无关", true}, {"any", " ", "", false}, {"any", strings.Repeat("a", 4001), "", false},
		{"prefix", " 查订单   A01  ", "A01", true}, {"prefix", "帮我查订单 A01", "", false},
		{"exact", "查订单", "查订单", true}, {"contains", "帮我查订单 A01", "帮我查订单 A01", true},
	} {
		g.Nodes[0].Match = tc.mode
		if got, ok := MatchWorkflow(g, tc.text); got != tc.query || ok != tc.ok {
			t.Errorf("match %s: %q %v", tc.mode, got, ok)
		}
	}
	g.Nodes[1].URL = ""
	g.Nodes[3].Template = "{{unfinished"
	g.Edges = nil
	if err := ValidateWorkflow(&g, false); err != nil {
		t.Fatal(err)
	}
	if err := ValidateWorkflow(&g, true); err == nil {
		t.Fatal("published incomplete draft")
	}
	g.Nodes[0].Type = "schedule"
	if _, ok := MatchWorkflow(g, "查订单"); ok {
		t.Fatal("matched non-message trigger")
	}
}

func TestWorkflowValidationBeforeAnyEffect(t *testing.T) {
	for name, edit := range map[string]func(g *store.WorkflowGraph){
		"invalid priority": func(g *store.WorkflowGraph) { g.Priority = -1 },
		"invalid ID":       func(g *store.WorkflowGraph) { g.Nodes[1].ID = "bad.id" },
		"duplicate ID":     func(g *store.WorkflowGraph) { g.Nodes[1].ID = "start" },
		"duplicate trigger": func(g *store.WorkflowGraph) {
			g.Nodes = append(g.Nodes, store.WorkflowNode{ID: "other", Type: "webhook"})
		},
		"no trigger":            func(g *store.WorkflowGraph) { g.Nodes[0].Type = "set"; g.Nodes[0].Template = "t" },
		"unreachable":           func(g *store.WorkflowGraph) { g.Nodes = append(g.Nodes, store.WorkflowNode{ID: "unused", Type: "end"}) },
		"cycle":                 func(g *store.WorkflowGraph) { g.Edges[5].To = "lookup" },
		"multiple destinations": func(g *store.WorkflowGraph) { g.Edges = append(g.Edges, g.Edges[0]) },
		"missing branch":        func(g *store.WorkflowGraph) { g.Edges = slices.Delete(g.Edges, 3, 4) },
		"unknown port":          func(g *store.WorkflowGraph) { g.Edges[0].Port = "error" },
		"back to trigger":       func(g *store.WorkflowGraph) { g.Edges[5].To = "start" },
		"bad keyword":           func(g *store.WorkflowGraph) { g.Nodes[0].Keyword = " " },
		"bad URL":               func(g *store.WorkflowGraph) { g.Nodes[1].URL = "https://localhost/private-secret" },
		"raw secret":            func(g *store.WorkflowGraph) { g.Nodes[1].Secret = "private-secret" },
		"missing endpoint":      func(g *store.WorkflowGraph) { g.Nodes[1].URL = "" },
		"non-message reply":     func(g *store.WorkflowGraph) { g.Nodes[0].Type = "webhook" },
		"bad comparison":        func(g *store.WorkflowGraph) { g.Nodes[2].Operator = "gt"; g.Nodes[2].Value = "1e1000000" },
		"unknown path":          func(g *store.WorkflowGraph) { g.Nodes[2].Field = "nodes.unknown.key" },
		"forward reference":     func(g *store.WorkflowGraph) { g.Nodes[1].Template = "{{nodes.lookup.data.tracking}}" },
		"failed response":       func(g *store.WorkflowGraph) { g.Nodes[5].Template = "{{nodes.lookup.data.state}}" },
		"partial availability at join": func(g *store.WorkflowGraph) {
			g.Nodes[6].Type = "owner"
			g.Nodes[6].Template = "{{nodes.lookup.data.state}}"
		},
		"unknown variable":       func(g *store.WorkflowGraph) { g.Nodes[4].Template = "{{private-secret}}" },
		"malformed token":        func(g *store.WorkflowGraph) { g.Nodes[4].Template = "{{query}}}" },
		"wrong trigger variable": func(g *store.WorkflowGraph) { g.Nodes[4].Template = "{{payload.data}}" },
		"oversize":               func(g *store.WorkflowGraph) { g.Nodes = append(g.Nodes, make([]store.WorkflowNode, 32)...) },
	} {
		t.Run(name, func(t *testing.T) {
			g := orderWorkflow()
			edit(&g)
			res := RunWorkflow(t.Context(), g, WorkflowInput{}, WorkflowHooks{Trace: func(store.WorkflowStep) error { t.Fatal("traced invalid graph"); return nil }})
			if res.Status != "failed" || len(res.Steps) != 0 || res.Detail == "" || strings.Contains(res.Detail, "private-secret") {
				t.Fatalf("unsafe result: %+v", res)
			}
		})
	}
}

func TestWorkflowBranchesAndTrace(t *testing.T) {
	in := WorkflowInput{Text: "查订单 A01", Sender: "alice", Query: "A01"}
	for _, tc := range []struct {
		name, state, port, target, text string
		code                            int
	}{
		{"shipped", "shipped", "yes", "reply", "A01 运单号 90071992547409931", 200},
		{"pending", "pending", "no", "reply", "A01 待发货", 200},
		{"lookup error", "", "error", "owner", "查询异常 alice", 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := orderWorkflow()
			var calls, sends int
			var trace []store.WorkflowStep
			hooks := WorkflowHooks{
				Call: func(_ context.Context, n store.WorkflowNode, q string) (map[string]any, int, error) {
					calls++
					if n.ID != "lookup" || q != "A01" {
						t.Fatal("wrong input")
					}
					return map[string]any{"data": map[string]any{"state": tc.state, "tracking": json.Number("90071992547409931")}}, tc.code, nil
				},
				Send: func(_ context.Context, n store.WorkflowNode, text string) (string, error) {
					sends++
					if n.Type != tc.target || text != tc.text {
						t.Fatalf("got %q -> %s", text, n.Type)
					}
					return "job", nil
				},
				Trace: func(s store.WorkflowStep) error { trace = append(trace, s); return nil },
			}
			r := RunWorkflow(t.Context(), g, in, hooks)
			if r.Status != "succeeded" || calls != 1 || sends != 1 || !reflect.DeepEqual(trace, r.Steps) {
				t.Fatalf("bad trace: %+v", r)
			}
			if s := trace[len(trace)-2]; s.JobID != "job" || s.Status != "queued" || s.Content != tc.text || s.Port != "next" {
				t.Fatalf("send: %+v", s)
			}
			if trace[len(trace)-1].NodeID != "done" || trace[1].HTTPStatus != tc.code || trace[1].Input["query"] != "A01" {
				t.Fatal("wrong path")
			}
			if tc.port == "error" {
				if trace[1].Port != "error" || trace[1].Status != "failed" || trace[1].Output != nil {
					t.Fatal("unsafe or missing error path")
				}
			} else if trace[2].Port != tc.port || trace[2].Input["actual"] != tc.state {
				t.Fatal("wrong branch")
			}
		})
	}
}

func TestWorkflowValuesDelayAndMultipleActions(t *testing.T) {
	g := workflowChain(
		store.WorkflowNode{ID: "start", Type: "message", Match: "any"},
		store.WorkflowNode{ID: "set", Type: "set", Template: "访客 {{query}}"},
		store.WorkflowNode{ID: "ai", Type: "ai", Template: "分类 {{nodes.set.value}}"},
		store.WorkflowNode{ID: "skill", Type: "skill", SkillID: "lookup", Template: "{{nodes.ai.value}}"},
		store.WorkflowNode{ID: "send", Type: "reply", Template: "{{nodes.skill.value}}"},
		store.WorkflowNode{ID: "wait", Type: "delay", Seconds: 3},
		store.WorkflowNode{ID: "notify", Type: "owner", Template: "{{text}}"},
	)
	var events []string
	hooks := WorkflowHooks{
		Call: func(_ context.Context, n store.WorkflowNode, q string) (map[string]any, int, error) {
			events = append(events, n.Type+" "+q)
			if n.Type == "ai" {
				return map[string]any{"value": "order"}, 0, nil
			}
			return map[string]any{"value": "{{sender_id}}"}, 0, nil
		},
		Send: func(_ context.Context, n store.WorkflowNode, s string) (string, error) {
			events = append(events, n.Type+" "+s)
			return "", nil
		},
		Wait: func(_ context.Context, secs int) error {
			if secs != 3 {
				t.Fatal("unexpected delay")
			}
			events = append(events, "wait")
			return nil
		},
	}
	r := RunWorkflow(t.Context(), g, WorkflowInput{Text: "原文", Query: "A1", Sender: "alice"}, hooks)
	if r.Status != "succeeded" || !slices.Equal(events, []string{"ai 分类 访客 A1", "skill order", "reply {{sender_id}}", "wait", "owner 原文"}) {
		t.Fatalf("actions %v; result %+v", events, r)
	}
	if r.Steps[4].Status != "succeeded" {
		t.Fatal("preview should not claim a real queue entry")
	}
}

func TestWorkflowOtherTriggersAndLimits(t *testing.T) {
	hooks := WorkflowHooks{Send: func(_ context.Context, _ store.WorkflowNode, text string) (string, error) {
		if text != "提醒" {
			t.Fatalf("unexpected notification %q", text)
		}
		return "", nil
	}}
	trigger := store.WorkflowNode{ID: "start", Type: "webhook"}
	owner := store.WorkflowNode{ID: "send", Type: "owner", Template: "{{payload.data.content}}"}
	g := workflowChain(trigger, owner)
	input := WorkflowInput{Payload: map[string]any{"data": map[string]any{"content": "提醒"}}}
	if r := RunWorkflow(t.Context(), g, input, hooks); r.Status != "succeeded" {
		t.Fatal(r.Detail)
	}
	for _, bad := range []string{"{{sender_id}}", "{{nodes.start.value}}"} {
		g.Nodes[1].Template = bad
		if err := ValidateWorkflow(&g, true); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	trigger = store.WorkflowNode{ID: "start", Type: "schedule", At: "08:30", Timezone: "Asia/Kuala_Lumpur"}
	owner.Template = "提醒"
	g = workflowChain(trigger, owner)
	if r := RunWorkflow(t.Context(), g, WorkflowInput{}, hooks); r.Status != "succeeded" {
		t.Fatal(r.Detail)
	}
	for _, bad := range []struct{ at, zone string }{{"8:30", "UTC"}, {"25:01", "UTC"}, {"00:01", "Local"}, {"01:22", "Invalid/Zone"}} {
		g.Nodes[0].At, g.Nodes[0].Timezone = bad.at, bad.zone
		if err := ValidateWorkflow(&g, true); err == nil {
			t.Fatalf("accepted invalid schedule %v", bad)
		}
	}
	g = workflowChain(trigger, store.WorkflowNode{ID: "u", Type: "delay", Seconds: 60}, store.WorkflowNode{ID: "v", Type: "delay", Seconds: 60}, owner)
	if err := ValidateWorkflow(&g, true); err != nil {
		t.Fatal(err)
	}
	g.Nodes[1].Seconds = 61
	if err := ValidateWorkflow(&g, true); err == nil {
		t.Fatal("allowed >60 seconds delay")
	}
	g.Nodes[1].Seconds = 60
	g.Nodes[3] = store.WorkflowNode{ID: "w", Type: "delay", Seconds: 1}
	if err := ValidateWorkflow(&g, true); err == nil || !strings.Contains(err.Error(), "120") {
		t.Fatal("allowed >120 seconds delay", err)
	}
}

func TestWorkflowFailuresStopFurtherEffects(t *testing.T) {
	g := orderWorkflow()
	in := WorkflowInput{Text: "查订单 A01", Query: "A01"}
	hooks := WorkflowHooks{Send: func(context.Context, store.WorkflowNode, string) (string, error) {
		t.Fatal("unexpected send")
		return "", nil
	}}
	hooks.Call = func(context.Context, store.WorkflowNode, string) (map[string]any, int, error) {
		return map[string]any{"data": map[string]any{"state": "shipped"}}, 200, nil
	}
	if r := RunWorkflow(t.Context(), g, in, hooks); r.Status != "failed" || r.Steps[len(r.Steps)-1].NodeID != "tracking" {
		t.Fatalf("missing variable: %+v", r)
	}
	hooks.Call = func(context.Context, store.WorkflowNode, string) (map[string]any, int, error) {
		return nil, 0, context.Canceled
	}
	if r := RunWorkflow(t.Context(), g, in, hooks); r.Status != "unknown" || len(r.Steps) != 2 {
		t.Fatalf("cancel: %+v", r)
	}
	hooks.Trace = func(store.WorkflowStep) error { return errors.New("private-db-error") }
	if r := RunWorkflow(t.Context(), g, in, hooks); r.Status != "unknown" || len(r.Steps) != 1 || strings.Contains(r.Detail, "private-db-error") {
		t.Fatalf("trace failure: %+v", r)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r := RunWorkflow(ctx, g, in, hooks); r.Status != "unknown" || len(r.Steps) != 0 {
		t.Fatalf("cancel before trigger: %+v", r)
	}
}
