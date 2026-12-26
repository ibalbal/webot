package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/openilink/openilink-hub/internal/ai"
	"github.com/openilink/openilink-hub/internal/automation"
	"github.com/openilink/openilink-hub/internal/bot"
	"github.com/openilink/openilink-hub/internal/safehttp"
	"github.com/openilink/openilink-hub/internal/skill"
	"github.com/openilink/openilink-hub/internal/store"
)

func newFlowRun(b *store.Bot, f *store.Workflow, trigger, key string) *store.WorkflowRun {
	return &store.WorkflowRun{ID: uuid.NewString(), BotID: b.ID, UserID: b.UserID, WorkflowID: f.ID, Version: f.Version, Binding: extractBotOwnerSenderID(b), Trigger: trigger, EventKey: key, Status: "pending", CreatedAt: time.Now().Unix()}
}

// A receipt always wins over new matches, including when recovering a message
// after a restart or after changing the priority of a published workflow.
func (s *Server) queueMessageWorkflow(in bot.InboundContext) (bool, string) {
	repo, ok := s.Store.(store.WorkflowStore)
	if !ok || in.Bot == nil || in.SourceMessageDBID <= 0 || in.Message.GroupID != "" || in.Message.Sender == "" || in.MsgType != "text" {
		return false, ""
	}
	b, text := in.Bot, strings.TrimSpace(in.Content)
	if text == "" || utf8.RuneCountInString(text) > 4000 || reservedRuleText(text) {
		return false, ""
	}
	if yes, err := repo.HasWorkflowMessage(b.ID, in.SourceMessageDBID); err != nil {
		return true, "工作流记录查询失败"
	} else if yes {
		return true, ""
	}
	if rr, ok := s.Store.(store.RuleStore); ok {
		if yes, err := rr.HasRuleRun(b.ID, in.SourceMessageDBID); err != nil || yes {
			return false, ""
		}
	}
	flows, err := repo.ListWorkflows(b.UserID, b.ID)
	if err != nil {
		return true, "工作流列表查询失败"
	}
	for i := range flows {
		f := &flows[i]
		if !f.Enabled || f.Published == nil {
			continue
		}
		if _, ok := automation.MatchWorkflow(*f.Published, text); !ok {
			continue
		}
		c, err := s.Store.UpsertCustomer(b.ID, in.Message.Sender)
		if err != nil || c == nil {
			return true, "无法核对访客"
		}
		if c.Blocked && in.Message.Sender != extractBotOwnerSenderID(b) {
			return false, ""
		}
		run := newFlowRun(b, f, "message", fmt.Sprintf("message:%d", in.SourceMessageDBID))
		run.Text, run.Sender, run.MessageID = text, in.Message.Sender, in.SourceMessageDBID
		if _, _, err = repo.EnqueueWorkflowRun(run, 0, 0); err != nil {
			if errors.Is(err, store.ErrWorkflowQueueFull) {
				return true, "机器人的工作流队列已满"
			}
			return true, "没有加入执行队列，请检查工作流状态或控制会话"
		}
		return true, ""
	}
	return false, ""
}

func eligibleWorkflowSkill(k skill.EffectiveSkill) bool {
	if !k.Enabled || k.AccessLevel != skill.AccessAll || k.DailyFreeLimit != 0 || k.VIPDailyLimit != 0 || k.CostPoints != 0 {
		return false
	}
	if k.Type == skill.SkillTypeTemplate {
		return k.TemplateConfig != nil
	}
	return k.Type == skill.SkillTypeHTTP && k.HTTPConfig != nil && !k.HTTPConfig.AllowPrivateNet && strings.HasPrefix(k.HTTPConfig.URL, "https://")
}

func (s *Server) workflowSkillList(ctx context.Context, botID string) ([]map[string]string, error) {
	skills, err := (&skillStoreAdapter{store: s.Store}).ListBotEffectiveSkills(ctx, botID)
	if err != nil {
		return nil, err
	}
	out := []map[string]string{}
	for _, k := range skills {
		if eligibleWorkflowSkill(k) {
			out = append(out, map[string]string{"id": k.ID, "name": k.Name})
		}
	}
	return out, nil
}
func (s *Server) workflowSkill(ctx context.Context, botID, id string) (skill.EffectiveSkill, error) {
	skills, err := (&skillStoreAdapter{store: s.Store}).ListBotEffectiveSkills(ctx, botID)
	if err == nil {
		for _, k := range skills {
			if k.ID == id && eligibleWorkflowSkill(k) {
				return k, nil
			}
		}
	}
	return skill.EffectiveSkill{}, errors.New("请选择当前机器人的已启用、无限额公开模板或 HTTPS 技能")
}

func (s *Server) workflowScheduleTick(repo store.WorkflowStore, now time.Time) error {
	flows, err := repo.DueWorkflows(now.Unix())
	if err != nil {
		return err
	}
	for i := range flows {
		f := &flows[i]
		if !f.Enabled || f.Published == nil || f.NextRunAt < 1 || f.NextRunAt > now.Unix() {
			continue
		}
		b, e := s.Store.GetBot(f.BotID)
		if e != nil || b.UserID != f.UserID {
			continue
		}
		run := newFlowRun(b, f, "schedule", fmt.Sprintf("schedule:%s:%d", f.ID, f.NextRunAt))
		run.CreatedAt = f.NextRunAt
		after := now
		if now.Unix()-f.NextRunAt >= int64(scheduleGrace/time.Second) {
			run.ID = ""
			after = now.Add(-scheduleGrace)
		}
		next, e := nextFlowTime(*f.Published, after)
		if e != nil {
			continue
		}
		if _, _, e = repo.EnqueueWorkflowRun(run, f.NextRunAt, next); e != nil && !errors.Is(e, store.ErrWorkflowConflict) {
			return e
		}
	}
	return nil
}

func (s *Server) RunWorkflowWorker(ctx context.Context) {
	repo, ok := s.Store.(store.WorkflowStore)
	if _, jobs := s.Store.(store.SendJobStore); !ok || !jobs {
		return
	}
	client := safehttp.NewClient(8 * time.Second)
	var wg sync.WaitGroup
	defer wg.Wait()
	slots := make(chan struct{}, 4)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	var nextCleanup, nextSchedule int64
	for ctx.Err() == nil {
		now := time.Now()
		if now.Unix() >= nextCleanup {
			if err := repo.CleanupWorkflowRuns(now.Unix()); err != nil {
				slog.Error("workflow cleanup failed")
			}
			nextCleanup = now.Unix() + 60
		}
		if now.Unix() >= nextSchedule {
			if err := s.workflowScheduleTick(repo, now); err != nil {
				slog.Error("workflow schedule lookup failed")
			}
			nextSchedule = now.Unix() + 5
		}
		for free := cap(slots) - len(slots); free > 0 && ctx.Err() == nil; free-- {
			run, err := repo.ClaimWorkflowRun(now.Unix())
			if err != nil {
				if !errors.Is(err, sql.ErrNoRows) {
					slog.Error("workflow claim failed")
				}
				break
			}
			slots <- struct{}{}
			wg.Go(func() {
				defer func() { <-slots }()
				if err := s.executeWorkflow(ctx, client, repo, run); err != nil && !errors.Is(err, store.ErrWorkflowConflict) {
					slog.Error("workflow completion failed", "run", run.ID)
				}
			})
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) executeWorkflow(parent context.Context, client *http.Client, repo store.WorkflowStore, run *store.WorkflowRun) error {
	ctx, cancel := context.WithTimeout(parent, 4*time.Minute)
	defer cancel()
	finish := func(status, detail string) error {
		run.Status, run.Detail = status, detail
		return repo.SaveWorkflowRun(run)
	}
	f, err := repo.GetWorkflow(run.UserID, run.BotID, run.WorkflowID)
	if err != nil || f.Published == nil || !f.Enabled || f.Version != run.Version {
		return finish("cancelled", "工作流已停用或版本已更改")
	}
	g := *f.Published
	if automation.WorkflowTrigger(g).Type != run.Trigger {
		return finish("failed", "触发类型不匹配")
	}
	input := automation.WorkflowInput{Sender: run.Sender, Text: run.Text}
	switch run.Trigger {
	case "message":
		var ok bool
		input.Query, ok = automation.MatchWorkflow(g, run.Text)
		if !ok {
			return finish("cancelled", "消息未匹配已发布版本")
		}
	case "webhook":
		input.Payload, err = workflowObject(run.Payload)
		if err != nil {
			return finish("failed", "无法解析 Webhook 数据")
		}
	}
	// Re-check the account, binding, sender, and publication before each side
	// effect, especially when a delay or a remote call allowed a concurrent edit.
	guard := func() (*store.Bot, error) {
		receipt, e := repo.GetWorkflowRun(run.UserID, run.BotID, run.ID)
		if e != nil || receipt.Status != "running" || ctx.Err() != nil {
			return nil, context.Canceled
		}
		b, e := s.Store.GetBot(run.BotID)
		if e != nil || b.UserID != run.UserID || extractBotOwnerSenderID(b) != run.Binding {
			return nil, context.Canceled
		}
		u, e := s.Store.GetUserByID(run.UserID)
		if e != nil || u.Status != store.StatusActive {
			return nil, context.Canceled
		}
		if run.Trigger == "message" {
			c, e := s.Store.GetCustomerBySender(run.BotID, run.Sender)
			if e != nil || c.Blocked && run.Sender != run.Binding {
				return nil, context.Canceled
			}
		}
		return b, nil
	}
	if _, err = guard(); err != nil {
		return finish("cancelled", "账号、访客或绑定已变化")
	}
	hooks := automation.WorkflowHooks{}
	hooks.Wait = func(ctx context.Context, seconds int) error {
		timer := time.NewTimer(time.Duration(seconds) * time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		}
	}
	hooks.Call = func(ctx context.Context, n store.WorkflowNode, query string) (map[string]any, int, error) {
		b, e := guard()
		if e != nil {
			return nil, 0, e
		}
		result, code, e := s.workflowCall(ctx, client, b, f, run, n, query)
		if e == nil && containsFlowSecret(result, f.LiveSecrets) {
			return nil, code, errors.New("接口返回了敏感令牌，已拦截")
		}
		return result, code, e
	}
	hooks.Send = func(ctx context.Context, n store.WorkflowNode, content string) (string, error) {
		if _, err := guard(); err != nil {
			return "", err
		}
		to := run.Sender
		if n.Type == "owner" {
			to = run.Binding
		}
		if to == "" {
			return "", errors.New("未找到收件人，请检查扫码微信绑定")
		}
		if containsFlowSecret(content, f.LiveSecrets) {
			return "", errors.New("消息含有接口令牌，已阻止发送")
		}
		scope := store.WorkflowScopePrefix + run.ID + ":" + n.ID
		job, _, err := s.reserveSendJob(s.Store.(store.SendJobStore), run.BotID, scope, scope, sendRequest{Type: "text", To: to, Content: content})
		if err != nil {
			return "", errors.New("发送任务入队失败，请检查授权和队列状态")
		}
		return job.ID, nil
	}
	hooks.Trace = func(step store.WorkflowStep) error {
		run.Steps = append(run.Steps, privateWorkflowStep(step))
		return repo.SaveWorkflowRun(run)
	}
	result := automation.RunWorkflow(ctx, g, input, hooks)
	return finish(result.Status, result.Detail)
}

func containsFlowSecret(output any, secrets map[string]string) bool {
	if len(secrets) == 0 {
		return false
	}
	raw, err := json.Marshal(output)
	if err != nil {
		return true
	}
	for _, v := range secrets {
		if v != "" {
			quoted, _ := json.Marshal(v)
			if strings.Contains(string(raw), string(quoted[1:len(quoted)-1])) {
				return true
			}
		}
	}
	return false
}

func (s *Server) workflowCall(ctx context.Context, client *http.Client, b *store.Bot, f *store.Workflow, run *store.WorkflowRun, n store.WorkflowNode, query string) (map[string]any, int, error) {
	requestID := run.ID + ":" + n.ID
	switch n.Type {
	case "http":
		data, _ := json.Marshal(map[string]any{"run_id": run.ID, "workflow_id": f.ID, "version": run.Version, "node_id": n.ID, "bot_id": b.ID, "message_id": strconv.FormatInt(run.MessageID, 10), "sender_id": run.Sender, "text": run.Text, "query": query})
		obj, status, reason := callAutomationHTTP(ctx, client, n.URL, f.LiveSecrets[n.ID], requestID, data)
		if reason != "" {
			return nil, status, errors.New(reason)
		}
		return obj, status, nil
	case "ai":
		if !b.AIEnabled || s.BotManager == nil || s.BotManager.AISink() == nil {
			return nil, 0, errors.New("请先启用机器人 AI 并配置模型")
		}
		ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		// A workflow node only receives its rendered prompt. Do not inject earlier
		// private messages, model reasoning or the chat response formatting.
		cfg := s.BotManager.AISink().ResolveConfig(b.AIModel)
		if cfg.APIKey == "" {
			return nil, 0, errors.New("请配置 AI 模型凭据")
		}
		answer, err := ai.CompleteMessages(ctx, cfg, []ai.Message{{Role: "user", Content: query}}, nil)
		if err != nil || answer == nil || strings.TrimSpace(answer.Content) == "" {
			return nil, 0, errors.New("AI 调用失败，请检查模型设置")
		}
		return map[string]any{"value": strings.TrimSpace(answer.Content)}, 0, nil
	case "skill":
		k, err := s.workflowSkill(ctx, b.ID, n.SkillID)
		if err != nil {
			return nil, 0, err
		}
		if k.RequireQuery != nil && *k.RequireQuery && strings.TrimSpace(query) == "" {
			return nil, 0, errors.New("所选技能需要查询参数")
		}
		var exec skill.Executor = skill.NewTemplateExecutor(time.Local)
		if k.Type == skill.SkillTypeHTTP {
			exec = skill.NewHTTPExecutor()
		}
		resp, err := exec.Execute(ctx, skill.ExecuteRequest{RequestID: requestID, BotID: b.ID, SkillSlug: k.Slug, Query: query, Trigger: k.Slug, RawContent: run.Text, MsgType: "text", User: skill.ExecuteUser{SenderID: run.Sender, IsOwner: run.Sender == run.Binding}}, k)
		if err != nil || resp.Reply == "" || k.HTTPConfig != nil && k.HTTPConfig.Secret != "" && strings.Contains(resp.Reply, k.HTTPConfig.Secret) {
			return nil, 0, errors.New("技能调用失败或没有安全的文字回复")
		}
		return map[string]any{"value": resp.Reply}, 0, nil
	}
	return nil, 0, errors.New("不支持的调用类型")
}
