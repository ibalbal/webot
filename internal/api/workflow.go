package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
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

func (s *Server) registerWorkflowRoutes(mux, protected *http.ServeMux) {
	const root = "/api/bots/{id}/workflows"
	for _, pattern := range []string{
		"GET " + root, "POST " + root, "POST " + root + "/preview", "GET " + root + "/skills", "GET " + root + "/runs", "GET " + root + "/messages",
		"PUT " + root + "/{workflowID}", "DELETE " + root + "/{workflowID}", "PATCH " + root + "/{workflowID}",
		"POST " + root + "/{workflowID}/publish", "POST " + root + "/{workflowID}/restore", "POST " + root + "/{workflowID}/token", "GET " + root + "/{workflowID}/versions",
	} {
		protected.HandleFunc(pattern, s.handleWorkflow)
	}
	mux.HandleFunc("POST /bot/v1/workflows/{id}/{workflowID}", s.handleWorkflowWebhook)
}

func workflowError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		jsonError(w, "找不到工作流或运行记录", 404)
	case errors.Is(err, store.ErrWorkflowConflict):
		jsonError(w, "工作流已变更，请刷新后重试", 409)
	case errors.Is(err, store.ErrWorkflowQueueFull):
		jsonError(w, "机器人的工作流队列已满，请稍后重试", http.StatusTooManyRequests)
	default:
		jsonError(w, "工作流读写失败，请稍后重试", 500)
	}
}

func workflowDecode(w http.ResponseWriter, r *http.Request, dst any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	d.UseNumber()
	if d.Decode(dst) != nil || d.Decode(new(any)) != io.EOF {
		jsonError(w, "请检查工作流字段与 JSON 格式，请求不能超过 1 MiB", 400)
		return false
	}
	return true
}

// Keep draft credentials separate from public snapshots. Matching by both ID
// and URL prevents a renamed endpoint from inheriting an old credential.
func prepareWorkflowDraft(f *store.Workflow, g store.WorkflowGraph, restore bool) error {
	old := map[string]store.WorkflowNode{}
	for _, n := range f.Draft.Nodes {
		old[n.ID] = n
	}
	secrets := map[string]string{}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		n.URL = strings.TrimSpace(n.URL)
		secret := strings.TrimSpace(n.Secret)
		prev := old[n.ID]
		same := prev.Type == "http" && n.Type == "http" && n.URL == prev.URL
		if n.Type != "http" && secret != "" || secret != "" && (n.ClearSecret || n.URL == "") || len(secret) > 4096 || strings.IndexFunc(secret, func(r rune) bool { return r < '!' || r > '~' }) >= 0 {
			return errors.New("请检查 HTTP 节点的接口地址和 Bearer 令牌")
		}
		if !n.ClearSecret && secret == "" && f.Secrets[n.ID] != "" {
			if same && (!restore || n.HasSecret) {
				secret = f.Secrets[n.ID]
			} else if !restore && n.Type == "http" {
				return errors.New("更换接口地址时，请重新填写或明确清除原令牌")
			}
		}
		if secret != "" {
			secrets[n.ID] = secret
		}
		n.HasSecret = secret != ""
		n.Secret, n.ClearSecret = "", false
	}
	if err := automation.ValidateWorkflow(&g, false); err != nil {
		return err
	}
	f.Draft, f.Secrets = g, secrets
	return nil
}

func nextFlowTime(g store.WorkflowGraph, now time.Time) (int64, error) {
	n := automation.WorkflowTrigger(g)
	if n.Type != "schedule" {
		return 0, nil
	}
	return nextScheduleTime(&store.Schedule{Time: n.At, Timezone: n.Timezone, Frequency: "daily"}, now)
}

func (s *Server) checkWorkflow(ctx context.Context, b *store.Bot, g *store.WorkflowGraph) (int64, error) {
	if err := automation.ValidateWorkflow(g, true); err != nil {
		return 0, err
	}
	for _, n := range g.Nodes {
		if n.Type == "skill" {
			if _, err := s.workflowSkill(ctx, b.ID, n.SkillID); err != nil {
				return 0, err
			}
		}
	}
	return nextFlowTime(*g, time.Now())
}

func (s *Server) handleWorkflow(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	uid := auth.UserIDFromContext(r.Context())
	b, err := s.Store.GetBot(r.PathValue("id"))
	if err != nil || b == nil || b.UserID != uid {
		jsonError(w, "找不到机器人", 404)
		return
	}
	repo, ok := s.Store.(store.WorkflowStore)
	if !ok {
		jsonError(w, "工作流存储不可用", 501)
		return
	}
	id := r.PathValue("workflowID")
	suffix := func(name string) bool { return strings.HasSuffix(r.Pattern, "/"+name) }
	if r.Method == "GET" || r.Method == "HEAD" {
		var items any
		switch {
		case suffix("skills"):
			items, err = s.workflowSkillList(r.Context(), b.ID)
		case suffix("runs"):
			var runs []store.WorkflowRun
			runs, err = repo.ListWorkflowRuns(uid, b.ID, r.URL.Query().Get("workflow"))
			for i := range runs {
				runs[i].Status = deliverySummary(runs[i])
			}
			items = runs
		case suffix("messages"):
			s.workflowMessages(w, r, b, repo)
			return
		case suffix("versions"):
			items, err = repo.ListWorkflowVersions(uid, b.ID, id)
		default:
			items, err = repo.ListWorkflows(uid, b.ID)
		}
		if err != nil {
			workflowError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"items": items})
		return
	}
	if suffix("preview") {
		s.previewWorkflow(w, r, b)
		return
	}
	var in struct {
		Graph    store.WorkflowGraph `json:"graph"`
		Revision int64               `json:"revision"`
		Version  int64               `json:"version"`
		Enabled  *bool               `json:"enabled"`
		Revoke   bool                `json:"revoke"`
	}
	if !workflowDecode(w, r, &in) {
		return
	}
	f := &store.Workflow{ID: uuid.NewString(), UserID: uid, BotID: b.ID, Revision: 1, CreatedAt: time.Now().Unix()}
	if id != "" {
		f, err = repo.GetWorkflow(uid, b.ID, id)
		if err != nil {
			workflowError(w, err)
			return
		}
		if f.Revision != in.Revision {
			workflowError(w, store.ErrWorkflowConflict)
			return
		}
	}
	var token string
	switch {
	case r.Method == "DELETE":
		if err = repo.DeleteWorkflow(uid, b.ID, id, in.Revision); err != nil {
			workflowError(w, err)
			return
		}
		jsonOK(w)
		return
	case r.Method == "PATCH":
		if in.Enabled == nil || f.Published == nil {
			jsonError(w, "请先发布版本，再选择启用或停用", 400)
			return
		}
		if *in.Enabled == f.Enabled {
			writeJSON(w, 200, f)
			return
		}
		f.Enabled = *in.Enabled
		f.NextRunAt = 0
		if f.Enabled {
			f.NextRunAt, err = s.checkWorkflow(r.Context(), b, f.Published)
			if err != nil {
				jsonError(w, err.Error(), 400)
				return
			}
		}
		err = repo.ToggleWorkflow(f)
	case suffix("publish"):
		f.NextRunAt, err = s.checkWorkflow(r.Context(), b, &f.Draft)
		if err != nil {
			jsonError(w, err.Error(), 400)
			return
		}
		err = repo.PublishWorkflow(f)
	case suffix("token"):
		if !in.Revoke && (f.Published == nil || automation.WorkflowTrigger(*f.Published).Type != "webhook") {
			jsonError(w, "请先发布由 Webhook 触发的工作流", 400)
			return
		}
		f.TokenHash = ""
		if !in.Revoke {
			var secret [32]byte
			rand.Read(secret[:])
			token = "wbf_" + base64.RawURLEncoding.EncodeToString(secret[:])
			f.TokenHash = hashSend([]byte(token))
		}
		err = repo.SetWorkflowToken(f)
	case suffix("restore"):
		versions, e := repo.ListWorkflowVersions(uid, b.ID, id)
		if e != nil {
			workflowError(w, e)
			return
		}
		var found bool
		for _, v := range versions {
			if v.Version == in.Version {
				in.Graph = v.Graph
				found = true
				break
			}
		}
		if !found {
			workflowError(w, sql.ErrNoRows)
			return
		}
		if err = prepareWorkflowDraft(f, in.Graph, true); err != nil {
			jsonError(w, err.Error(), 400)
			return
		}
		err = repo.SaveWorkflowDraft(f)
	default:
		if err = prepareWorkflowDraft(f, in.Graph, false); err != nil {
			jsonError(w, err.Error(), 400)
			return
		}
		if id == "" {
			err = repo.CreateWorkflow(f)
		} else {
			err = repo.SaveWorkflowDraft(f)
		}
	}
	if err != nil {
		workflowError(w, err)
		return
	}
	if suffix("token") {
		writeJSON(w, 200, map[string]any{"workflow": f, "token": token})
		return
	}
	writeJSON(w, 200, f)
}

func workflowObject(raw string) (map[string]any, error) {
	var obj map[string]any
	if strings.TrimSpace(raw) == "" {
		return map[string]any{}, nil
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	if len(raw) > 256<<10 || dec.Decode(&obj) != nil || obj == nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("请填写不超过 256 KiB 的 JSON 对象")
	}
	return obj, nil
}

func (s *Server) handleWorkflowWebhook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	repo, ok := s.Store.(store.WorkflowStore)
	if !ok || len(r.Header.Values("Authorization")) != 1 || !strings.EqualFold(scheme, "Bearer") || !strings.HasPrefix(token, "wbf_") || len(token) != 47 {
		jsonError(w, "需要工作流令牌", 401)
		return
	}
	b, err := s.Store.GetBot(r.PathValue("id"))
	if err != nil || b == nil {
		jsonError(w, "令牌无效", 401)
		return
	}
	f, err := repo.GetWorkflow(b.UserID, b.ID, r.PathValue("workflowID"))
	if err != nil || subtle.ConstantTimeCompare([]byte(f.TokenHash), []byte(hashSend([]byte(token)))) != 1 {
		jsonError(w, "令牌无效", 401)
		return
	}
	if !f.Enabled || f.Published == nil || automation.WorkflowTrigger(*f.Published).Type != "webhook" {
		jsonError(w, "工作流已停用或入口已更改", 409)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
	if err != nil || len(strings.TrimSpace(string(raw))) == 0 {
		jsonError(w, "请提供不超过 256 KiB 的 JSON 对象", 400)
		return
	}
	if _, err := workflowObject(string(raw)); err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if len(key) > 200 || len(r.Header.Values("Idempotency-Key")) > 1 {
		jsonError(w, "幂等键长度不能超过 200 字节", 400)
		return
	}
	if key == "" {
		key = uuid.NewString()
	}
	run := newFlowRun(b, f, "webhook", "webhook:"+f.ID+":"+hashSend([]byte(key)))
	run.Payload, run.TokenHash = string(raw), f.TokenHash
	id, created, err := repo.EnqueueWorkflowRun(run, 0, 0)
	if err != nil {
		workflowError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"run_id": id, "duplicate": !created})
}

// The simulator has no I/O hooks. Even a saved workflow only receives the user
// supplied mocks. Delays are traced without blocking a browser request.
func (s *Server) previewWorkflow(w http.ResponseWriter, r *http.Request, b *store.Bot) {
	var in struct {
		Graph  store.WorkflowGraph `json:"graph"`
		Sample struct {
			Text      string `json:"text"`
			Sender    string `json:"sender_id"`
			MessageID int64  `json:"message_id"`
			Response  string `json:"response_json"`
			Payload   string `json:"payload_json"`
		} `json:"sample"`
	}
	if !workflowDecode(w, r, &in) {
		return
	}
	for i := range in.Graph.Nodes {
		n := &in.Graph.Nodes[i]
		if n.Secret != "" || n.ClearSecret {
			jsonError(w, "模拟请求请勿携带令牌", 400)
			return
		}
		if n.Type == "http" && strings.TrimSpace(n.URL) == "" {
			n.URL = "https://example.invalid/preview"
		}
	}
	if err := automation.ValidateWorkflow(&in.Graph, true); err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	mocks, err := workflowObject(in.Sample.Response)
	if err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	input := automation.WorkflowInput{Text: strings.TrimSpace(in.Sample.Text), Sender: strings.TrimSpace(in.Sample.Sender)}
	trigger := automation.WorkflowTrigger(in.Graph)
	if trigger.Type == "message" {
		if in.Sample.MessageID != 0 {
			input.Text, err = s.workflowReplayText(b, in.Sample.MessageID)
			if err != nil {
				jsonError(w, "消息不可用或不允许重放", 404)
				return
			}
			input.Sender = "test-sender"
		}
		if input.Text == "" || utf8.RuneCountInString(input.Text) > 4000 || len(input.Sender) > 512 {
			jsonError(w, "请填写有效的模拟消息与访客 ID", 400)
			return
		}
		if input.Sender == "" {
			input.Sender = "test-sender"
		}
		_, sys := s.skillEngine().Router().MatchSystemCommand(input.Text)
		var matched bool
		input.Query, matched = automation.MatchWorkflow(in.Graph, input.Text)
		if sys || reservedRuleText(input.Text) || !matched {
			reason := "消息未匹配触发条件"
			if sys || reservedRuleText(input.Text) {
				reason = "系统命令和控制指令不触发工作流"
			}
			writeJSON(w, 200, map[string]any{"status": "skipped", "detail": reason, "steps": []store.WorkflowStep{}})
			return
		}
	} else {
		input = automation.WorkflowInput{}
		if trigger.Type == "webhook" {
			input.Payload, err = workflowObject(in.Sample.Payload)
			if err != nil {
				jsonError(w, err.Error(), 400)
				return
			}
		}
	}
	hooks := automation.WorkflowHooks{
		Call: func(_ context.Context, n store.WorkflowNode, _ string) (map[string]any, int, error) {
			m, exists := mocks[n.ID].(map[string]any)
			if !exists {
				return nil, 0, errors.New("缺少节点的模拟响应")
			}
			status := 0
			if n.Type == "http" {
				status = 200
			}
			if failed, _ := m["_error"].(bool); failed {
				return nil, 503, errors.New("模拟调用失败")
			}
			return m, status, nil
		},
		Send: func(context.Context, store.WorkflowNode, string) (string, error) { return "", nil },
		Wait: func(context.Context, int) error { return nil },
	}
	result := automation.RunWorkflow(r.Context(), in.Graph, input, hooks)
	if in.Sample.MessageID != 0 {
		for i, step := range result.Steps {
			result.Steps[i] = privateWorkflowStep(step)
		}
	}
	writeJSON(w, 200, result)
}
