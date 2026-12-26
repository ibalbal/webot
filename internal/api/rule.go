package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/openilink/openilink-hub/internal/auth"
	"github.com/openilink/openilink-hub/internal/automation"
	"github.com/openilink/openilink-hub/internal/store"
)

func (s *Server) registerRuleRoutes(mux *http.ServeMux) {
	const root = "/api/bots/{id}/rules"
	for _, pattern := range []string{
		"GET " + root, "POST " + root, "POST " + root + "/preview", "GET " + root + "/{ruleID}/runs",
		"PUT " + root + "/{ruleID}", "PATCH " + root + "/{ruleID}", "DELETE " + root + "/{ruleID}",
	} {
		mux.HandleFunc(pattern, s.handleRule)
	}
}

type ruleInput struct {
	store.RuleConfig
	Enabled     *bool  `json:"enabled"`
	Revision    int64  `json:"revision"`
	Secret      string `json:"secret"`
	ClearSecret bool   `json:"clear_secret"`
}

func decodeRule(w http.ResponseWriter, r *http.Request, dst any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 384<<10))
	d.DisallowUnknownFields()
	d.UseNumber()
	if d.Decode(dst) != nil || d.Decode(new(any)) != io.EOF {
		jsonError(w, "请检查规则字段和 JSON 格式，请求不能超过 384 KiB", 400)
		return false
	}
	return true
}

func ruleError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		jsonError(w, "找不到该规则", 404)
	case errors.Is(err, store.ErrRuleConflict):
		jsonError(w, "规则已变更，请刷新列表后重试", 409)
	default:
		jsonError(w, "无法读写规则，请稍后重试", 500)
	}
}

func (in *ruleInput) apply(rule *store.Rule) error {
	if err := automation.Normalize(&in.RuleConfig); err != nil {
		return err
	}
	secret := strings.TrimSpace(in.Secret)
	if len(secret) > 4096 || strings.IndexFunc(secret, func(r rune) bool { return r < '!' || r > '~' }) >= 0 {
		return errors.New("Bearer 令牌请使用不含空格的可打印 ASCII 字符，最多 4096 个字符")
	}
	if in.ClearSecret && secret != "" {
		return errors.New("不能同时更换和清除令牌")
	}
	if in.URL == "" && secret != "" {
		return errors.New("未调用接口时无需设置令牌")
	}
	if rule.Secret != "" && rule.URL != in.URL && secret == "" && !in.ClearSecret {
		return errors.New("更换接口地址时，请重新输入令牌或明确清除原令牌")
	}
	if in.ClearSecret || secret != "" || in.URL == "" {
		rule.Secret = secret
	}
	rule.HasSecret = rule.Secret != ""
	rule.RuleConfig = in.RuleConfig
	if in.Enabled != nil {
		rule.Enabled = *in.Enabled
	}
	return nil
}

func (s *Server) handleRule(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromContext(r.Context())
	b, err := s.Store.GetBot(r.PathValue("id"))
	if err != nil || b == nil || b.UserID != userID {
		jsonError(w, "找不到机器人", 404)
		return
	}
	repo, ok := s.Store.(store.RuleStore)
	if !ok {
		jsonError(w, "规则存储不可用", 501)
		return
	}
	id := r.PathValue("ruleID")
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		var items any
		if id == "" {
			items, err = repo.ListRules(userID, b.ID)
		} else {
			items, err = repo.ListRuleRuns(userID, b.ID, id)
		}
		if err != nil {
			ruleError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"items": items})
		return
	}
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/preview") {
		s.previewRule(w, r)
		return
	}
	if r.Method == http.MethodDelete {
		if err = repo.DeleteRule(userID, b.ID, id); err != nil {
			ruleError(w, err)
			return
		}
		jsonOK(w)
		return
	}
	now := time.Now().Unix()
	rule := &store.Rule{ID: uuid.NewString(), BotID: b.ID, UserID: userID, Revision: 1, Enabled: true, CreatedAt: now}
	if id != "" {
		rule, err = repo.GetRule(userID, b.ID, id)
		if err != nil {
			ruleError(w, err)
			return
		}
	}
	if r.Method == http.MethodPatch {
		var patch struct {
			Enabled  *bool `json:"enabled"`
			Revision int64 `json:"revision"`
		}
		if !decodeRule(w, r, &patch) {
			return
		}
		if patch.Enabled == nil {
			jsonError(w, "请选择启用或停用", 400)
			return
		}
		if patch.Revision != rule.Revision {
			ruleError(w, store.ErrRuleConflict)
			return
		}
		if *patch.Enabled == rule.Enabled {
			writeJSON(w, 200, rule)
			return
		}
		rule.Enabled = *patch.Enabled
	} else {
		var in ruleInput
		if !decodeRule(w, r, &in) {
			return
		}
		if id != "" && in.Revision != rule.Revision {
			ruleError(w, store.ErrRuleConflict)
			return
		}
		if err = in.apply(rule); err != nil {
			jsonError(w, err.Error(), 400)
			return
		}
	}
	rule.UpdatedAt = now
	if id == "" {
		err = repo.CreateRule(rule)
	} else {
		err = repo.UpdateRule(rule)
	}
	if err != nil {
		ruleError(w, err)
		return
	}
	writeJSON(w, 200, rule)
}

type rulePreview struct {
	Matched bool   `json:"matched"`
	Query   string `json:"query"`
	Branch  string `json:"branch"`
	Target  string `json:"target"`
	Content string `json:"content"`
	Reason  string `json:"reason"`
}

// Evaluate only the submitted draft and synthetic data. Do not look up saved
// credentials, reserve a run, call the endpoint, or enqueue a notification.
func (s *Server) previewRule(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Rule   store.RuleConfig `json:"rule"`
		Sample struct {
			Text     string         `json:"text"`
			Sender   string         `json:"sender_id"`
			Response map[string]any `json:"response"`
			Failed   bool           `json:"failed"`
		} `json:"sample"`
	}
	if !decodeRule(w, r, &in) {
		return
	}
	if err := automation.Normalize(&in.Rule); err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	sample := in.Sample
	sample.Text = strings.TrimSpace(sample.Text)
	if sample.Text == "" || utf8.RuneCountInString(sample.Text) > 4000 || len(sample.Sender) > 512 {
		jsonError(w, "请提供 1 至 4000 字的模拟消息和有效的访客 ID", 400)
		return
	}
	if sample.Sender == "" {
		sample.Sender = "test-sender"
	}
	var out rulePreview
	if _, system := s.skillEngine().Router().MatchSystemCommand(sample.Text); system || reservedRuleText(sample.Text) {
		out.Reason = "系统命令和控制指令不会进入自动化规则"
	} else if out.Query, out.Matched = automation.Match(in.Rule, sample.Text); !out.Matched {
		out.Reason = "消息未匹配当前触发条件"
	} else {
		result, err := automation.Evaluate(in.Rule, automation.Input{Text: sample.Text, Sender: sample.Sender, Query: out.Query, Response: sample.Response, Failed: in.Rule.URL != "" && sample.Failed})
		if err != nil {
			jsonError(w, err.Error(), 400)
			return
		}
		out.Branch, out.Target, out.Content = result.Branch, result.Target, result.Content
	}
	writeJSON(w, 200, out)
}
