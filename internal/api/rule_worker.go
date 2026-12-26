package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/openilink/openilink-hub/internal/automation"
	"github.com/openilink/openilink-hub/internal/bot"
	"github.com/openilink/openilink-hub/internal/safehttp"
	"github.com/openilink/openilink-hub/internal/store"
)

func reservedRuleText(text string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	for _, prefix := range []string{"/webot", "@ai", "/redeem", "redeem", "兑换", "卡密"} {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}

// The rule that wins the ordered match owns this inbound message, including
// when its selected branch deliberately sends nothing. There is no HTTP I/O
// in the provider's inbound loop.
func (s *Server) queueMessageRule(in bot.InboundContext) bool {
	repo, ok := s.Store.(store.RuleStore)
	if !ok || in.Bot == nil || in.SourceMessageDBID <= 0 || in.Message.GroupID != "" || in.Message.Sender == "" || in.MsgType != "text" {
		return false
	}
	text := strings.TrimSpace(in.Content)
	if text == "" || utf8.RuneCountInString(text) > 4000 || reservedRuleText(text) {
		return false
	}
	b := in.Bot
	handled, err := repo.HasRuleRun(b.ID, in.SourceMessageDBID)
	if err != nil {
		slog.Error("automation receipt lookup failed", "bot", b.ID)
		return false
	}
	if handled {
		return true
	}
	rules, err := repo.ListRules(b.UserID, b.ID)
	if err != nil {
		slog.Error("automation rule lookup failed", "bot", b.ID)
		return false
	}
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		if _, match := automation.Match(r.RuleConfig, text); !match {
			continue
		}
		owner := extractBotOwnerSenderID(b)
		customer, err := s.Store.UpsertCustomer(b.ID, in.Message.Sender)
		if err != nil || customer == nil {
			slog.Error("automation customer lookup failed", "bot", b.ID)
			return true
		}
		if customer.Blocked && owner != in.Message.Sender {
			// Let the existing skill engine return its standard blocked reply.
			return false
		}
		run := &store.RuleRun{
			ID: uuid.NewString(), UserID: b.UserID, BotID: b.ID, RuleID: r.ID, Revision: r.Revision,
			Sender: in.Message.Sender, MessageID: in.SourceMessageDBID, Binding: owner, Text: text,
			Status: "pending", CreatedAt: time.Now().Unix(),
		}
		if err := repo.EnqueueRuleRun(run); err != nil {
			slog.Warn("automation run not queued", "rule", r.ID, "message", in.SourceMessageDBID)
		}
		return true
	}
	return false
}

// The request schema is intentionally independent of provider messages and
// saved rule settings. Authentication is only sent to the configured endpoint.
type ruleRequest struct {
	RunID     string `json:"run_id"`
	RuleID    string `json:"rule_id"`
	BotID     string `json:"bot_id"`
	MessageID string `json:"message_id"`
	SenderID  string `json:"sender_id"`
	Text      string `json:"text"`
	Query     string `json:"query"`
}

func callRule(ctx context.Context, client *http.Client, rule *store.Rule, run *store.RuleRun, query string) (map[string]any, int, string) {
	data, _ := json.Marshal(ruleRequest{
		RunID: run.ID, RuleID: run.RuleID, BotID: run.BotID, MessageID: strconv.FormatInt(run.MessageID, 10),
		SenderID: run.Sender, Text: run.Text, Query: query,
	})
	return callAutomationHTTP(ctx, client, rule.URL, rule.Secret, run.ID, data)
}

func callAutomationHTTP(ctx context.Context, client *http.Client, url, secret, key string, data []byte) (map[string]any, int, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(data))
	if err != nil {
		return nil, 0, "接口地址无效"
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Idempotency-Key", key)
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, 0, "接口响应超时"
		}
		return nil, 0, "无法连接到接口，请检查公网地址和 HTTPS 证书"
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.StatusCode, "接口返回非 2xx 状态"
	}
	body, err := safehttp.ReadBody(resp.Body, 256<<10)
	if err != nil {
		return nil, resp.StatusCode, "接口响应读取失败或超过 256 KiB"
	}
	var obj map[string]any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if decoder.Decode(&obj) != nil || obj == nil || decoder.Decode(new(any)) != io.EOF {
		return nil, resp.StatusCode, "接口未返回有效的 JSON 对象"
	}
	return obj, resp.StatusCode, ""
}

func (s *Server) executeRuleRun(ctx context.Context, client *http.Client, repo store.RuleStore, jobs store.SendJobStore, run *store.RuleRun) error {
	finish := func(status, detail string) error {
		run.Status, run.Detail = status, detail
		return repo.FinishRuleRun(run)
	}
	// Do not use an edited configuration or a newly issued credential for an
	// earlier message. The database also checks the version at enqueue/send.
	rule, err := repo.GetRule(run.UserID, run.BotID, run.RuleID)
	if err != nil || !rule.Enabled || rule.Revision != run.Revision {
		return finish("cancelled", "规则已变更或停用")
	}
	user, err := s.Store.GetUserByID(run.UserID)
	if err != nil || user.Status != store.StatusActive {
		return finish("cancelled", "账号不可用")
	}
	b, err := s.Store.GetBot(run.BotID)
	if err != nil || b.UserID != run.UserID || extractBotOwnerSenderID(b) != run.Binding {
		return finish("cancelled", "机器人绑定已变化")
	}
	visitor, err := s.Store.GetCustomerBySender(b.ID, run.Sender)
	if err != nil || visitor.Blocked && run.Sender != run.Binding {
		return finish("cancelled", "访客不可用")
	}
	if err := automation.Normalize(&rule.RuleConfig); err != nil {
		return finish("failed", "规则配置无效，请重新编辑")
	}
	query, matched := automation.Match(rule.RuleConfig, run.Text)
	if !matched {
		return finish("cancelled", "消息不再匹配")
	}
	input := automation.Input{Sender: run.Sender, Text: run.Text, Query: query}
	if rule.URL != "" {
		input.Response, run.HTTPStatus, run.Detail = callRule(ctx, client, rule, run, query)
		if ctx.Err() != nil {
			return finish("unknown", "接口请求中断，请先检查接收端记录")
		}
		input.Failed = run.Detail != ""
	}
	result, err := automation.Evaluate(rule.RuleConfig, input)
	run.Branch, run.Target = result.Branch, result.Target
	if err != nil {
		return finish("failed", err.Error())
	}
	if result.Target == "none" {
		if input.Failed {
			return finish("failed", run.Detail)
		}
		return finish("skipped", "当前分支未配置发送动作")
	}
	recipient := run.Sender
	if result.Target == "owner" {
		recipient = run.Binding
	}
	if recipient == "" {
		return finish("failed", "找不到扫码微信，请检查机器人绑定")
	}
	if rule.Secret != "" && strings.Contains(result.Content, rule.Secret) {
		return finish("failed", "发送内容包含接口令牌，已阻止发送")
	}
	if err := finish("ready", run.Detail); err != nil {
		return err
	}
	scope := store.RuleScopePrefix + run.ID
	_, _, err = s.reserveSendJob(jobs, b.ID, scope, scope, sendRequest{Type: "text", To: recipient, Content: result.Content})
	if errors.Is(err, store.ErrSendQueueFull) {
		return finish("failed", "发送队列已满")
	}
	if err != nil {
		return finish("failed", "发送任务入队失败，请检查规则状态")
	}
	return nil
}

func (s *Server) RunRuleWorker(ctx context.Context) {
	s.runRuleWorker(ctx, safehttp.NewClient(8*time.Second))
}

func (s *Server) runRuleWorker(ctx context.Context, client *http.Client) {
	repo, ok := s.Store.(store.RuleStore)
	jobs, hasJobs := s.Store.(store.SendJobStore)
	if !ok || !hasJobs {
		return
	}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	var wg sync.WaitGroup
	defer wg.Wait()
	slots := make(chan struct{}, 4)
	var nextCleanup int64
	for ctx.Err() == nil {
		now := time.Now().Unix()
		if now >= nextCleanup {
			if err := repo.CleanupRuleRuns(now); err != nil {
				slog.Error("automation cleanup failed")
			}
			nextCleanup = now + 60
		}
		for free := cap(slots) - len(slots); free > 0 && ctx.Err() == nil; free-- {
			run, err := repo.ClaimRuleRun(now)
			if err != nil {
				if !errors.Is(err, sql.ErrNoRows) {
					slog.Error("automation claim failed")
				}
				break
			}
			slots <- struct{}{}
			wg.Go(func() {
				defer func() { <-slots }()
				if err := s.executeRuleRun(ctx, client, repo, jobs, run); err != nil && !errors.Is(err, store.ErrRuleConflict) {
					slog.Error("automation completion failed", "run", run.ID)
				}
			})
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}
