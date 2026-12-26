package automation

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/openilink/openilink-hub/internal/store"
)

func sampleRule() store.RuleConfig {
	return store.RuleConfig{
		Name: "查进度", Match: "prefix", Keyword: "进度", Priority: 4,
		URL: "https://example.com/status", Operator: "eq", Field: "data.ready", Value: "true",
		Then:    store.RuleAction{Target: "reply", Template: "{{query}} · {{response.data.details}}"},
		Else:    store.RuleAction{Target: "owner", Template: "{{sender_id}}：{{text}}"},
		OnError: store.RuleAction{Target: "reply", Template: "服务暂不可用"},
	}
}

func TestNormalizeAndMatch(t *testing.T) {
	rule := sampleRule()
	rule.Name = "  进度  "
	rule.Keyword = "  进度  "
	rule.URL = "  "
	rule.Then.Template = "{{text}}"
	if err := Normalize(&rule); err != nil {
		t.Fatal(err)
	}
	if rule.Name != "进度" || rule.Keyword != "进度" || rule.URL != "" || rule.Operator != "success" || rule.Field != "" || rule.Value != "" ||
		rule.Else != (store.RuleAction{Target: "none"}) || rule.OnError != (store.RuleAction{Target: "none"}) {
		t.Fatal("inactive settings retained")
	}
	for _, tc := range []struct {
		mode, keyword, text, query string
		ok                         bool
	}{
		{"exact", "进度", " 进度 ", "进度", true},
		{"exact", "进度", "进度 A", "", false},
		{"exact", "Hello", "hello", "", false},
		{"prefix", "进度", " 进度   A   B ", "A   B", true},
		{"prefix", "进度", "进度", "", true},
		{"prefix", "进度", "查进度 A", "", false},
		{"contains", "进度", " 查进度 A ", "查进度 A", true},
		{"contains", "进度", "查订单", "", false},
		{"contains", "", "任意", "", false},
		{"invalid", "进度", "进度", "", false},
	} {
		rule.Match, rule.Keyword = tc.mode, tc.keyword
		if q, ok := Match(rule, tc.text); q != tc.query || ok != tc.ok {
			t.Errorf("%+v got %q/%v", tc, q, ok)
		}
	}
	got, err := Evaluate(rule, Input{Text: "通知"})
	if err != nil || got != (Result{Branch: "then", Target: "reply", Content: "通知"}) {
		t.Fatalf("local action: %+v / %v", got, err)
	}
}

func TestValidateConfig(t *testing.T) {
	bad := []func(*store.RuleConfig){
		func(c *store.RuleConfig) { c.Name = strings.Repeat("字", 81) },
		func(c *store.RuleConfig) { c.Name = "   " },
		func(c *store.RuleConfig) { c.Keyword = strings.Repeat("字", 101) },
		func(c *store.RuleConfig) { c.Keyword = "  " },
		func(c *store.RuleConfig) { c.Match = "regex" },
		func(c *store.RuleConfig) { c.Priority = 1000 },
		func(c *store.RuleConfig) { c.Priority = -1 },
		func(c *store.RuleConfig) { c.Operator = "eval" },
		func(c *store.RuleConfig) { c.Operator = "lt"; c.Value = "NaN" },
		func(c *store.RuleConfig) { c.Operator = "gt"; c.Value = "1e99999999" },
		func(c *store.RuleConfig) { c.Field = "data..field" },
		func(c *store.RuleConfig) { c.Field = "data[3]" },
		func(c *store.RuleConfig) { c.Then.Target = "none" },
		func(c *store.RuleConfig) { c.Else.Target = "phone" },
		func(c *store.RuleConfig) { c.OnError.Template = "{{response.secret-value}}" },
		func(c *store.RuleConfig) { c.URL = "" },
		func(c *store.RuleConfig) { c.Then.Template = strings.Repeat("字", 4001) },
	}
	for i, change := range bad {
		c := sampleRule()
		change(&c)
		if err := Normalize(&c); err == nil || strings.Contains(err.Error(), "secret-value") {
			t.Errorf("invalid input %d returned %v", i, err)
		}
	}
	endpoints := []string{
		"http://example.com", "https://x:secret-value@example.com", "https://example.com/endpoint#",
		"https://localhost", "https://127.0.0.1", "https://10.0.0.10", "https://[::1]",
		"https://example.com:0", "https://example.com:65536", "https://example.com:", "https://example.com:a", "https:///path", "https://%",
	}
	for i, uri := range endpoints {
		c := sampleRule()
		c.URL = uri
		if err := Normalize(&c); err == nil || strings.Contains(err.Error(), "secret-value") {
			t.Errorf("invalid endpoint %d returned %v", i, err)
		}
	}
	c := sampleRule()
	c.Priority, c.Keyword, c.Name, c.URL = 999, strings.Repeat("字", 100), strings.Repeat("字", 80), "https://example.com:8443/hook"
	if err := Normalize(&c); err != nil {
		t.Fatal(err)
	}
}

func TestBranchesAndTemplate(t *testing.T) {
	c := sampleRule()
	if err := Normalize(&c); err != nil {
		t.Fatal(err)
	}
	in := Input{
		Text: "进度 A", Query: "A", Sender: "alice",
		Response: map[string]any{"data": map[string]any{"ready": true, "details": "{{sender_id}}"}},
	}
	check := func(want Result) {
		t.Helper()
		if got, err := Evaluate(c, in); err != nil || got != want {
			t.Fatalf("got %+v err %v, want %+v", got, err, want)
		}
	}
	check(Result{"then", "reply", "A · {{sender_id}}"})
	in.Response = nil
	in.Text = "{{response.private}}"
	check(Result{"else", "owner", "alice：{{response.private}}"})
	in.Failed = true
	check(Result{"error", "reply", "服务暂不可用"})
	c.OnError = store.RuleAction{}
	c.Operator = "success"
	c.Then.Template = "收到 {{ query }}"
	if err := Normalize(&c); err != nil {
		t.Fatal(err)
	}
	check(Result{"error", "none", ""})
	in.Failed = false
	check(Result{"then", "reply", "收到 A"})
}

func TestConditions(t *testing.T) {
	for _, tc := range []struct {
		actual       any
		op, expected string
		want         bool
	}{
		{nil, "exists", "", false}, {[]any{1}, "exists", "", false}, {map[string]any{}, "neq", "ok", false},
		{false, "exists", "", true}, {0, "exists", "", true}, {"", "exists", "", true},
		{true, "eq", "true", true}, {true, "neq", "no", false}, {false, "neq", "true", true},
		{"ready", "eq", "ready", true}, {"Ready", "eq", "ready", false}, {"ok", "neq", "not ok", true},
		{"已收到", "contains", "收到", true}, {1, "contains", "1", false}, {"100", "gt", "99", false},
		{10.25, "gt", "10.24", true}, {json.Number("-0.001"), "lt", "0", true},
		{json.Number("9007199254740993"), "gt", "9007199254740992", true},
		{json.Number("9007199254740993"), "eq", "9007199254740992", false},
		{json.Number("1.000e+2"), "eq", "100", true}, {json.Number("1e3000000000"), "neq", "1", false},
		{1, "neq", "1.0", false}, {1, "neq", "na", false}, {1, "neq", "2", true},
	} {
		c := sampleRule()
		c.Operator, c.Field, c.Value = tc.op, "data.状态_1", tc.expected
		c.Then.Template = "条件成立"
		if err := Normalize(&c); err != nil {
			t.Fatal(err)
		}
		in := Input{Text: "text", Sender: "sender", Response: map[string]any{"data": map[string]any{"状态_1": tc.actual}}}
		result, err := Evaluate(c, in)
		if err != nil || (result.Branch == "then") != tc.want {
			t.Errorf("%+v got %+v, %v", tc, result, err)
		}
	}
}

func TestUnsafeOrMissingVariables(t *testing.T) {
	for _, tpl := range []string{"", " ", "{{text", "{{}}", "{{text}}}", "{{{text}}}", "{{response}}", "{{response.}}", "{{response.a + b}}", "{{secret-value}}", "{{response.a[0]}}"} {
		c := sampleRule()
		c.Then.Template = tpl
		if err := Normalize(&c); err == nil || strings.Contains(err.Error(), "secret-value") {
			t.Errorf("invalid template accepted or exposed: %v", err)
		}
	}
	c := sampleRule()
	c.Operator = "success"
	c.Then.Template = "X{{response.result}}"
	if err := Normalize(&c); err != nil {
		t.Fatal(err)
	}
	for _, v := range []any{nil, "", "    ", []any{"secret-value"}, map[string]any{"token": "secret-value"}, strings.Repeat("字", 4000)} {
		got, err := Evaluate(c, Input{Response: map[string]any{"result": v}})
		if err == nil || got.Content != "" || got.Branch != "then" || strings.Contains(err.Error(), "secret-value") {
			t.Fatal("missing or unsafe value was not rejected safely")
		}
	}
	in := Input{Response: map[string]any{"result": strings.Repeat("😄", 3999)}}
	if _, err := Evaluate(c, in); err != nil {
		t.Fatal(err)
	}
	c.Then.Template = "{{query}}"
	if _, err := Evaluate(c, Input{}); err == nil {
		t.Fatal("empty query not rejected")
	}
}
