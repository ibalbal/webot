package skill

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

const (
	// DefaultRouterTimeoutMs is used when RouterConfig.TimeoutMs is <= 0.
	DefaultRouterTimeoutMs = 5000
	// MinRouterTimeoutMs is the lower bound for clamped router timeouts.
	MinRouterTimeoutMs = 1000
	// MaxRouterTimeoutMs is the upper bound for clamped router timeouts.
	MaxRouterTimeoutMs = 15000
	// MaxRouterResponseBytes caps HTTP response body reads from the AI router endpoint (256 KiB).
	MaxRouterResponseBytes = 256 * 1024

	aiControlBuiltinSlug = "ai-control"
)

// ErrRouterDisabled is returned when OpenAIRouter is invoked while disabled.
var ErrRouterDisabled = errors.New("ai router is disabled")

var defaultRouterHTTPClient = &http.Client{}

// OpenAIRouter implements AIRouter against any OpenAI-compatible /chat/completions endpoint.
type OpenAIRouter struct {
	ConfigProvider func() RouterConfig
	HTTPClient     *http.Client
}

// NewOpenAIRouter creates an OpenAIRouter backed by the given dynamic ConfigProvider.
func NewOpenAIRouter(provider func() RouterConfig) *OpenAIRouter {
	return &OpenAIRouter{
		ConfigProvider: provider,
	}
}

type openAIChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type openAIResponseFormat struct {
	Type string `json:"type"`
}

type openAIChatRequest struct {
	Model          string                `json:"model"`
	Messages       []openAIChatMessage   `json:"messages"`
	Temperature    float64               `json:"temperature"`
	MaxTokens      int                   `json:"max_tokens"`
	ResponseFormat *openAIResponseFormat `json:"response_format,omitempty"`
}

type openAIChatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// canonicalDecisionPayload excludes runtime metadata (model, latency_ms) so training targets
// match the exact JSON schema instructed by BuildRouterSystemPrompt.
type canonicalDecisionPayload struct {
	Action     string  `json:"action"`
	SkillSlug  string  `json:"skill_slug,omitempty"`
	Query      string  `json:"query,omitempty"`
	Code       string  `json:"code,omitempty"`
	Reply      string  `json:"reply,omitempty"`
	Confidence float64 `json:"confidence,omitempty"`
}

// FilterVisibleSkills returns enabled skills visible to the caller, deterministically ordered.
// Owner-only skills are strictly excluded when isOwner is false.
func FilterVisibleSkills(skills []EffectiveSkill, isOwner bool) []EffectiveSkill {
	out := make([]EffectiveSkill, 0, len(skills))
	for _, s := range skills {
		if !s.Enabled {
			continue
		}
		if s.AccessLevel == AccessOwner && !isOwner {
			continue
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Slug < out[j].Slug
	})
	return out
}

// SummarizeSkills converts EffectiveSkills into lightweight SkillSummary metadata
// suitable for router prompts and training sample snapshots.
func SummarizeSkills(skills []EffectiveSkill) []SkillSummary {
	out := make([]SkillSummary, 0, len(skills))
	for _, s := range skills {
		triggers := make([]string, 0, len(s.Triggers))
		for _, tr := range s.Triggers {
			val := strings.TrimSpace(tr.Value)
			if val == "" {
				continue
			}
			if tr.Type == TriggerSlash {
				val = normalizeSlashTrigger(val)
			}
			triggers = append(triggers, val)
		}
		accessLevel := s.AccessLevel
		if accessLevel == "" {
			accessLevel = AccessAll
		}
		out = append(out, SkillSummary{
			Slug:        s.Slug,
			Name:        s.Name,
			Category:    strings.TrimSpace(s.Category),
			Description: strings.TrimSpace(s.Description),
			UsageHint:   strings.TrimSpace(s.UsageHint),
			AccessLevel: accessLevel,
			Triggers:    triggers,
		})
	}
	return out
}

// CanonicalDecisionJSON returns the compact canonical JSON representation of a RouteDecision
// (excluding runtime metadata such as model and latency_ms) for training sample storage.
func CanonicalDecisionJSON(d RouteDecision) string {
	p := canonicalDecisionPayload{
		Action:     strings.TrimSpace(d.Action),
		SkillSlug:  strings.TrimSpace(d.SkillSlug),
		Query:      strings.TrimSpace(d.Query),
		Code:       strings.TrimSpace(d.Code),
		Reply:      strings.TrimSpace(d.Reply),
		Confidence: d.Confidence,
	}
	b, err := json.Marshal(p)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// BuildRouterSystemPrompt builds the exact system prompt shared by runtime AI routing
// and offline JSONL fine-tuning dataset export.
func BuildRouterSystemPrompt(skills []SkillSummary, customPrompt string) string {
	var b strings.Builder

	b.WriteString("你是微信助手机器人的意图路由器。请根据用户的最新消息（结合对话历史），判断用户意图并严格只输出一个 JSON 对象，不要输出任何额外解释或 Markdown 标记。\n\n")

	b.WriteString("输出 JSON 格式：\n")
	b.WriteString(`{"action":"call_skill|show_menu|show_account|redeem|clarify|chat","skill_slug":"","query":"","code":"","reply":"","confidence":0.95}`)
	b.WriteString("\n\n")

	b.WriteString("动作说明：\n")
	b.WriteString("1. call_skill：用户明确想使用某个可用技能，且已提供所需参数（如搜索关键词或指令内容）。必须将 skill_slug 设为可用技能列表中的精确 slug，将提取出的核心参数放入 query。\n")
	b.WriteString("2. clarify：用户想使用某个需要参数的技能（或意图模糊），但尚未提供具体参数。设置 skill_slug（如能确定），并在 reply 中用简洁礼貌的中文追问缺少的参数。\n")
	b.WriteString("3. show_menu：用户询问有哪些功能、怎么用、帮助或菜单。\n")
	b.WriteString("4. show_account：用户询问自己的会员状态、VIP 到期时间、积分余额或剩余免费次数。\n")
	b.WriteString("5. redeem：用户想兑换会员或积分卡密。如果消息中包含卡密则填入 code；如果未提供卡密，留空 code 并在 reply 中简洁提示发送卡密。\n")
	b.WriteString("6. chat：普通打招呼、闲聊或与所有技能都无关的提问，在 reply 中给出简短友好的中文回复。\n")

	hasAIControl := false
	for _, s := range skills {
		if s.Slug == aiControlBuiltinSlug {
			hasAIControl = true
			break
		}
	}
	if hasAIControl {
		b.WriteString("\n电脑控制路由规则：\n")
		b.WriteString("- 当前可用技能包含 ai-control。当用户用自然语言要求查看/检查已绑定的电脑、连接某台电脑、退出电脑控制，或让电脑执行本地项目排查、查看报错、读写编辑文件等操作时，必须路由为 action=\"call_skill\"、skill_slug=\"ai-control\"，并将用户的完整自然语言请求放入 query。\n")
	}

	b.WriteString("\n可用技能列表：\n")
	if len(skills) == 0 {
		b.WriteString("（当前无可用技能）\n")
	} else {
		for _, s := range skills {
			b.WriteString("- slug: ")
			b.WriteString(s.Slug)
			if name := strings.TrimSpace(s.Name); name != "" {
				b.WriteString(" | 名称: ")
				b.WriteString(name)
			}
			if cat := strings.TrimSpace(s.Category); cat != "" {
				b.WriteString(" | 分类: ")
				b.WriteString(cat)
			}
			if desc := strings.TrimSpace(s.Description); desc != "" {
				b.WriteString(" | 描述: ")
				b.WriteString(desc)
			}
			if hint := strings.TrimSpace(s.UsageHint); hint != "" {
				b.WriteString(" | 用法提示: ")
				b.WriteString(hint)
			}
			if len(s.Triggers) > 0 {
				b.WriteString(" | 触发词: ")
				b.WriteString(strings.Join(s.Triggers, ", "))
			}
			b.WriteString("\n")
		}
	}

	b.WriteString("\n严格约束：\n")
	b.WriteString("- skill_slug 只能从上述可用技能列表中原样选择，绝对禁止编造不存在的 slug。\n")
	b.WriteString("- confidence 取值范围为 0 到 1。\n")
	b.WriteString("- 只输出严格合法的单行 JSON 对象。")

	if extra := strings.TrimSpace(customPrompt); extra != "" {
		b.WriteString("\n\n补充规则：\n")
		b.WriteString(extra)
	}

	return b.String()
}

// Route sends the RouteRequest to the configured OpenAI-compatible chat completions endpoint
// and parses the structured RouteDecision.
func (r *OpenAIRouter) Route(ctx context.Context, req RouteRequest) (RouteDecision, error) {
	if r == nil || r.ConfigProvider == nil {
		return RouteDecision{}, errors.New("ai router config provider is nil")
	}

	cfg := r.ConfigProvider()
	if !cfg.Enabled {
		return RouteDecision{}, ErrRouterDisabled
	}

	baseURL := strings.TrimSpace(cfg.BaseURL)
	if baseURL == "" {
		return RouteDecision{}, errors.New("ai router base_url is empty")
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		return RouteDecision{}, errors.New("ai router model is empty")
	}

	endpoint := buildChatCompletionsEndpoint(baseURL)
	timeoutMs := clampRouterTimeoutMs(cfg.TimeoutMs)

	reqCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
	defer cancel()

	systemPrompt := BuildRouterSystemPrompt(req.AvailableSkills, cfg.SystemPrompt)
	messages := make([]openAIChatMessage, 0, len(req.History)+2)
	messages = append(messages, openAIChatMessage{
		Role:    "system",
		Content: systemPrompt,
	})
	for _, turn := range req.History {
		role := strings.TrimSpace(turn.Role)
		content := strings.TrimSpace(turn.Content)
		if (role == "user" || role == "assistant") && content != "" {
			messages = append(messages, openAIChatMessage{
				Role:    role,
				Content: content,
			})
		}
	}
	messages = append(messages, openAIChatMessage{
		Role:    "user",
		Content: strings.TrimSpace(req.UserInput),
	})

	payload := openAIChatRequest{
		Model:       model,
		Messages:    messages,
		Temperature: 0.1,
		MaxTokens:   300,
		ResponseFormat: &openAIResponseFormat{
			Type: "json_object",
		},
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return RouteDecision{}, fmt.Errorf("marshal router request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return RouteDecision{}, fmt.Errorf("create router request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	if apiKey := strings.TrimSpace(cfg.APIKey); apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	}

	client := r.HTTPClient
	if client == nil {
		client = defaultRouterHTTPClient
	}

	start := time.Now()
	resp, err := client.Do(httpReq)
	latencyMs := time.Since(start).Milliseconds()
	if err != nil {
		return RouteDecision{}, fmt.Errorf("ai router request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, MaxRouterResponseBytes+1))
	if err != nil {
		return RouteDecision{}, fmt.Errorf("read ai router response: %w", err)
	}
	if len(respBody) > MaxRouterResponseBytes {
		return RouteDecision{}, fmt.Errorf("ai router response exceeds %d bytes limit", MaxRouterResponseBytes)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return RouteDecision{}, fmt.Errorf("ai router returned HTTP %d", resp.StatusCode)
	}

	var parsed openAIChatResponse
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return RouteDecision{}, fmt.Errorf("decode ai router response: %w", err)
	}
	if parsed.Error != nil && strings.TrimSpace(parsed.Error.Message) != "" {
		return RouteDecision{}, fmt.Errorf("ai router api error: %s", strings.TrimSpace(parsed.Error.Message))
	}
	if len(parsed.Choices) == 0 {
		return RouteDecision{}, errors.New("ai router response contains no choices")
	}

	decision, err := parseRouteDecision(parsed.Choices[0].Message.Content)
	if err != nil {
		return RouteDecision{}, err
	}

	decision.LatencyMs = latencyMs
	if m := strings.TrimSpace(parsed.Model); m != "" {
		decision.Model = m
	} else {
		decision.Model = model
	}

	return decision, nil
}

// FormatTrainingJSONLLine formats a single ChatML/OpenAI-compatible fine-tuning JSONL line
// ({"messages":[...]}) with zero PII.
func FormatTrainingJSONLLine(systemPrompt string, history []ChatTurn, userInput string, assistantJSON string) ([]byte, error) {
	userText := strings.TrimSpace(userInput)
	if userText == "" {
		return nil, errors.New("userInput must not be empty")
	}
	assistantText := strings.TrimSpace(assistantJSON)
	if assistantText == "" {
		return nil, errors.New("assistantJSON must not be empty")
	}

	var compacted bytes.Buffer
	if err := json.Compact(&compacted, []byte(assistantText)); err != nil {
		return nil, fmt.Errorf("assistantJSON must be valid JSON: %w", err)
	}

	msgs := make([]openAIChatMessage, 0, len(history)+3)
	if sys := strings.TrimSpace(systemPrompt); sys != "" {
		msgs = append(msgs, openAIChatMessage{
			Role:    "system",
			Content: sys,
		})
	}
	for _, turn := range history {
		role := strings.TrimSpace(turn.Role)
		content := strings.TrimSpace(turn.Content)
		if (role == "user" || role == "assistant") && content != "" {
			msgs = append(msgs, openAIChatMessage{
				Role:    role,
				Content: content,
			})
		}
	}
	msgs = append(msgs,
		openAIChatMessage{
			Role:    "user",
			Content: userText,
		},
		openAIChatMessage{
			Role:    "assistant",
			Content: compacted.String(),
		},
	)

	record := struct {
		Messages []openAIChatMessage `json:"messages"`
	}{
		Messages: msgs,
	}
	return json.Marshal(record)
}

func clampRouterTimeoutMs(ms int) int {
	if ms <= 0 {
		return DefaultRouterTimeoutMs
	}
	if ms < MinRouterTimeoutMs {
		return MinRouterTimeoutMs
	}
	if ms > MaxRouterTimeoutMs {
		return MaxRouterTimeoutMs
	}
	return ms
}

func buildChatCompletionsEndpoint(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(strings.ToLower(trimmed), "/chat/completions") {
		return trimmed
	}
	return trimmed + "/chat/completions"
}

func parseRouteDecision(raw string) (RouteDecision, error) {
	content := strings.TrimSpace(raw)
	if content == "" {
		return RouteDecision{}, errors.New("ai router returned empty content")
	}

	// 1. Direct JSON parse.
	if d, ok := tryUnmarshalDecision(content); ok {
		return d, nil
	}

	// 2. Strip markdown code fences (```json ... ``` or ``` ... ```).
	if unfenced := stripMarkdownCodeFence(content); unfenced != "" && unfenced != content {
		if d, ok := tryUnmarshalDecision(unfenced); ok {
			return d, nil
		}
	}

	// 3. Extract outermost JSON object substring if model added preamble/epilogue text.
	if start, end := strings.IndexByte(content, '{'), strings.LastIndexByte(content, '}'); start >= 0 && end > start {
		if d, ok := tryUnmarshalDecision(content[start : end+1]); ok {
			return d, nil
		}
	}

	return RouteDecision{}, errors.New("ai router returned malformed or unrecognized JSON decision")
}

func tryUnmarshalDecision(s string) (RouteDecision, bool) {
	var d RouteDecision
	if err := json.Unmarshal([]byte(s), &d); err != nil {
		return RouteDecision{}, false
	}
	d.Action = strings.ToLower(strings.TrimSpace(d.Action))
	d.SkillSlug = strings.TrimSpace(d.SkillSlug)
	d.Query = strings.TrimSpace(d.Query)
	d.Code = strings.TrimSpace(d.Code)
	d.Reply = strings.TrimSpace(d.Reply)
	if !isValidRouteAction(d.Action) {
		return RouteDecision{}, false
	}
	if d.Confidence < 0 {
		d.Confidence = 0
	} else if d.Confidence > 1 {
		d.Confidence = 1
	}
	return d, true
}

func isValidRouteAction(action string) bool {
	switch action {
	case RouteActionCallSkill,
		RouteActionShowMenu,
		RouteActionShowAccount,
		RouteActionRedeem,
		RouteActionClarify,
		RouteActionChat:
		return true
	default:
		return false
	}
}

func stripMarkdownCodeFence(s string) string {
	trimmed := strings.TrimSpace(s)
	if !strings.HasPrefix(trimmed, "```") {
		return trimmed
	}
	// Remove opening fence line (e.g. "```json\n" or "```\n").
	idx := strings.IndexByte(trimmed, '\n')
	if idx < 0 {
		return ""
	}
	body := trimmed[idx+1:]
	if end := strings.LastIndex(body, "```"); end >= 0 {
		body = body[:end]
	}
	return strings.TrimSpace(body)
}
