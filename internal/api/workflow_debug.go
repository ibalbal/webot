package api

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/openilink/openilink-hub/internal/bot"
	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/store"
)

// Persist shape and safe routing metadata, not bodies, prompts, visitor IDs,
// HTTP headers or generated messages. Even nested third-party values are private.
func privateWorkflowStep(step store.WorkflowStep) store.WorkflowStep {
	step.Content = ""
	input := map[string]any{}
	for k := range step.Input {
		switch k {
		case "target", "operator", "field", "at", "timezone", "seconds":
			input[k] = step.Input[k]
		default:
			input[k] = "[已隐藏]"
		}
	}
	step.Input = input
	output := map[string]any{}
	if step.Type == "condition" {
		output["matched"] = step.Output["matched"]
	} else if len(step.Output) > 0 {
		// Keys are untrusted too. Only retain common schema names, never dynamic IDs.
		var keys []string
		for _, k := range []string{"data", "state", "status", "result", "value", "reply", "query", "success", "code", "message", "items"} {
			if _, ok := step.Output[k]; ok {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		if len(keys) > 0 {
			output["fields"] = keys
		}
		output["field_count"] = len(step.Output)
	}
	step.Output = output
	return step
}

func deliverySummary(run store.WorkflowRun) string {
	if run.Status != "succeeded" {
		return run.Status
	}
	summary := "succeeded"
	for _, step := range run.Steps {
		if step.JobID == "" {
			continue
		}
		switch step.Status {
		case "unknown":
			return "unknown"
		case "failed", "cancelled":
			summary = "failed"
		case "queued", "sending", "preparing":
			if summary == "succeeded" {
				summary = "queued"
			}
		}
	}
	return summary
}

func (s *Server) recordMessageRoute(in bot.InboundContext, d *store.DebugMessage, start time.Time) {
	db, ok := s.Store.(store.MessageDebugStore)
	if !ok || in.SourceMessageDBID <= 0 {
		return
	}
	d.MessageID = in.SourceMessageDBID
	d.DurationMS = time.Since(start).Milliseconds()
	if d.Route == "control" || d.Route == "blocked" || d.Route == "system" || in.MsgType != "text" || reservedRuleText(in.Content) {
		d.Replayable = false
	}
	_ = db.RecordMessageRoute(in.Bot.UserID, in.Bot.ID, *d)
}
func (s *Server) workflowReplayText(b *store.Bot, id int64) (string, error) {
	db, ok := s.Store.(store.MessageDebugStore)
	if !ok || !db.CanReplayMessage(b.UserID, b.ID, id) {
		return "", sql.ErrNoRows
	}
	msg, err := s.Store.GetMessage(id)
	if err != nil || msg.BotID != b.ID || msg.GroupID != "" || msg.Direction != "inbound" {
		return "", sql.ErrNoRows
	}
	var items []provider.MessageItem
	if json.Unmarshal(msg.ItemList, &items) != nil {
		return "", sql.ErrNoRows
	}
	var text string
	for _, item := range items {
		if item.Type != "text" {
			return "", sql.ErrNoRows
		}
		text = item.Text
	}
	if strings.TrimSpace(text) == "" || reservedRuleText(text) {
		return "", sql.ErrNoRows
	}
	return strings.TrimSpace(text), nil
}
func (s *Server) workflowMessages(w http.ResponseWriter, r *http.Request, b *store.Bot, repo store.WorkflowStore) {
	db, ok := s.Store.(store.MessageDebugStore)
	if !ok {
		jsonError(w, "消息调试不可用", 501)
		return
	}
	var before int64
	if raw := r.URL.Query().Get("before"); raw != "" {
		n, e := strconv.ParseInt(raw, 10, 64)
		if e != nil || n <= 0 {
			jsonError(w, "无效的消息游标", 400)
			return
		}
		before = n
	}
	items, err := db.ListDebugMessages(b.UserID, b.ID, before)
	if err != nil {
		workflowError(w, err)
		return
	}
	for i := range items {
		m := &items[i]
		if m.Route == "workflow" && m.RunID != "" {
			run, e := repo.GetWorkflowRun(b.UserID, b.ID, m.RunID)
			if e == nil {
				m.Status, m.Detail = deliverySummary(*run), run.Detail
				m.Steps = append(m.Steps, run.Steps...)
			} else {
				m.Status, m.Detail = "unknown", "工作流或执行记录已移除"
			}
		} else if m.Route == "workflow" && m.Status == "queued" {
			m.Status, m.Detail = "unknown", "工作流执行记录已过期"
		}
		if m.Route == "rule" && m.RunID == "" && m.Status == "queued" {
			m.Status, m.Detail = "unknown", "没有可用的规则执行记录"
		}
	}
	writeJSON(w, 200, map[string]any{"items": items})
}
