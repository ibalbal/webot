package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/openilink/openilink-hub/internal/ai"
	"github.com/openilink/openilink-hub/internal/safehttp"
	"github.com/openilink/openilink-hub/internal/store"
)

type aiConfigRequest struct {
	BaseURL         *string `json:"base_url"`
	APIKey          *string `json:"api_key"`
	Model           *string `json:"model"`
	SystemPrompt    *string `json:"system_prompt"`
	MaxHistory      *string `json:"max_history"`
	HideThinking    *string `json:"hide_thinking"`
	StripMarkdown   *string `json:"strip_markdown"`
	AvailableModels *string `json:"available_models"`
	CustomHeaders   *string `json:"custom_headers"`
}

var aiConfigKeys = []string{"ai.base_url", "ai.api_key", "ai.model", "ai.system_prompt", "ai.max_history", "ai.hide_thinking", "ai.strip_markdown", "ai.available_models", "ai.custom_headers"}

func decodeAIConfig(w http.ResponseWriter, r *http.Request) (aiConfigRequest, error) {
	var request aiConfigRequest
	r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&request); err != nil {
		return request, fmt.Errorf("AI 配置格式无效或超过大小限制")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return request, fmt.Errorf("请只提交一份 AI 配置")
	}
	return request, nil
}

// prepareAIConfig validates the complete candidate before any database mutation.
// An unchanged masked key is omitted from writes so it cannot overwrite a newer key.
func prepareAIConfig(current map[string]string, request aiConfigRequest) (map[string]string, map[string]string, []string, error) {
	candidate := make(map[string]string, len(current))
	for key, value := range current {
		candidate[key] = value
	}
	values := map[string]string{}
	var deletes []string
	fields := map[string]*string{"base_url": request.BaseURL, "model": request.Model, "system_prompt": request.SystemPrompt, "max_history": request.MaxHistory, "hide_thinking": request.HideThinking, "strip_markdown": request.StripMarkdown, "available_models": request.AvailableModels, "custom_headers": request.CustomHeaders}
	for key, pointer := range fields {
		if pointer == nil {
			continue
		}
		value := *pointer
		if key != "system_prompt" {
			value = strings.TrimSpace(value)
		}
		candidate["ai."+key] = value
		if value == "" {
			deletes = append(deletes, "ai."+key)
		} else {
			values["ai."+key] = value
		}
	}
	if request.APIKey != nil {
		key := strings.TrimSpace(*request.APIKey)
		if key != "" && key != maskSecret(current["ai.api_key"]) {
			if strings.Contains(key, "*") || len(key) > 8192 || strings.IndexFunc(key, unicode.IsControl) >= 0 {
				return nil, nil, nil, fmt.Errorf("API Key 格式无效，请填写完整密钥或保留已保存的密钥")
			}
			candidate["ai.api_key"] = key
			values["ai.api_key"] = key
		}
	}
	if raw := candidate["ai.base_url"]; raw != "" {
		u, err := url.Parse(raw)
		if err != nil || len(raw) > 2048 || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
			return nil, nil, nil, fmt.Errorf("接口地址需为不含账号、查询参数和片段的 HTTP(S) Base URL")
		}
		if strings.HasSuffix(strings.TrimRight(u.Path, "/"), "/chat/completions") {
			return nil, nil, nil, fmt.Errorf("接口地址请填写 Base URL，不要包含 /chat/completions")
		}
	}
	if value := candidate["ai.model"]; !validAIModel(value, true) {
		return nil, nil, nil, fmt.Errorf("模型名称不能包含空白或控制字符，长度最多256字节")
	}
	if len(candidate["ai.system_prompt"]) > 64<<10 {
		return nil, nil, nil, fmt.Errorf("系统提示词最多64 KiB")
	}
	if value := candidate["ai.max_history"]; value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > 200 {
			return nil, nil, nil, fmt.Errorf("历史消息轮数需为0到200的整数")
		}
	}
	for _, key := range []string{"ai.hide_thinking", "ai.strip_markdown"} {
		if value := candidate[key]; value != "" && value != "true" && value != "false" {
			return nil, nil, nil, fmt.Errorf("AI 开关值需为 true 或 false")
		}
	}
	if raw := candidate["ai.available_models"]; raw != "" {
		var models []string
		if err := json.Unmarshal([]byte(raw), &models); err != nil || models == nil || len(models) > 100 {
			return nil, nil, nil, fmt.Errorf("可用模型列表需为最多100项的JSON字符串数组")
		}
		for _, model := range models {
			if !validAIModel(model, false) {
				return nil, nil, nil, fmt.Errorf("可用模型列表包含无效模型名称")
			}
		}
	}
	if raw := candidate["ai.custom_headers"]; raw != "" {
		headers, err := parseAIHeaders(raw)
		if err != nil {
			return nil, nil, nil, err
		}
		encoded, _ := json.Marshal(headers)
		candidate["ai.custom_headers"] = string(encoded)
		if request.CustomHeaders != nil {
			values["ai.custom_headers"] = string(encoded)
		}
	}
	return candidate, values, deletes, nil
}

func validAIModel(value string, allowEmpty bool) bool {
	return (allowEmpty || value != "") && len(value) <= 256 && strings.IndexFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) < 0
}

func parseAIHeaders(raw string) (map[string]string, error) {
	if len(raw) > 16<<10 {
		return nil, fmt.Errorf("自定义请求头最多16 KiB")
	}
	headers := map[string]string{}
	if strings.HasPrefix(strings.TrimSpace(raw), "[") {
		var pairs [][]string
		if json.Unmarshal([]byte(raw), &pairs) != nil {
			return nil, fmt.Errorf("自定义请求头需为字符串对象或键值对数组")
		}
		for _, pair := range pairs {
			if len(pair) != 2 {
				return nil, fmt.Errorf("每个自定义请求头需包含名称和值")
			}
			headers[pair[0]] = pair[1]
		}
	} else if json.Unmarshal([]byte(raw), &headers) != nil || headers == nil {
		return nil, fmt.Errorf("自定义请求头需为字符串对象或键值对数组")
	}
	if len(headers) > 32 {
		return nil, fmt.Errorf("自定义请求头最多32项")
	}
	for key, value := range headers {
		if key == "" {
			return nil, fmt.Errorf("请求头名称不能为空")
		}
		for _, r := range key {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || strings.ContainsRune("!#$%&'*+-.^_`|~", r)) {
				return nil, fmt.Errorf("自定义请求头名称无效")
			}
		}
		if strings.IndexFunc(value, func(r rune) bool { return r == '\r' || r == '\n' || r == 127 || (r < 32 && r != '\t') }) >= 0 {
			return nil, fmt.Errorf("自定义请求头值包含控制字符")
		}
		switch strings.ToLower(key) {
		case "host", "content-length", "transfer-encoding", "connection", "proxy-authorization":
			return nil, fmt.Errorf("自定义请求头不能覆盖连接控制字段")
		}
	}
	return headers, nil
}

func (s *Server) handleSetAIConfig(w http.ResponseWriter, r *http.Request) {
	request, err := decodeAIConfig(w, r)
	if err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	current, err := s.Store.ListConfigByPrefix("ai.")
	if err != nil {
		jsonError(w, "无法读取 AI 配置，请稍后重试", 500)
		return
	}
	_, values, deletes, err := prepareAIConfig(current, request)
	if err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	atomic, ok := s.Store.(store.AtomicConfigStore)
	if !ok {
		jsonError(w, "当前存储不支持原子配置保存", 501)
		return
	}
	if err := atomic.UpdateConfig(values, deletes); err != nil {
		jsonError(w, "AI 配置保存失败，原配置未更改", 500)
		return
	}
	jsonOK(w)
}

func (s *Server) handleDeleteAIConfig(w http.ResponseWriter, r *http.Request) {
	atomic, ok := s.Store.(store.AtomicConfigStore)
	if !ok {
		jsonError(w, "当前存储不支持原子配置保存", 501)
		return
	}
	if err := atomic.UpdateConfig(nil, aiConfigKeys); err != nil {
		jsonError(w, "AI 配置清除失败，原配置未更改", 500)
		return
	}
	jsonOK(w)
}

// handleTestAIConfig performs one explicit, bounded model request without saving
// settings or forwarding the response body, credentials, or signed URLs.
func (s *Server) handleTestAIConfig(w http.ResponseWriter, r *http.Request) {
	request, err := decodeAIConfig(w, r)
	if err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	current, err := s.Store.ListConfigByPrefix("ai.")
	if err != nil {
		jsonError(w, "无法读取 AI 配置，请稍后重试", 500)
		return
	}
	candidate, _, _, err := prepareAIConfig(current, request)
	if err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	if candidate["ai.api_key"] == "" {
		jsonError(w, "请先填写模型服务的 API Key", 400)
		return
	}
	baseURL, model := candidate["ai.base_url"], candidate["ai.model"]
	if baseURL == "" {
		baseURL = ai.DefaultBaseURL
	}
	if model == "" {
		model = ai.DefaultModel
	}
	payload, _ := json.Marshal(map[string]any{"model": model, "messages": []map[string]string{{"role": "user", "content": "Reply with OK only."}}})
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		jsonError(w, "接口地址无效", 400)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+candidate["ai.api_key"])
	if raw := candidate["ai.custom_headers"]; raw != "" {
		headers, _ := parseAIHeaders(raw)
		for key, value := range headers {
			req.Header.Set(key, value)
		}
	}
	client := http.Client{Timeout: 10 * time.Second}
	if s.AIHTTPClient != nil {
		client = *s.AIHTTPClient
		client.Timeout = 10 * time.Second
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	started := time.Now()
	respond := func(ok bool, category, message string) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"ok": ok, "category": category, "message": message, "elapsed_ms": time.Since(started).Milliseconds()})
	}
	resp, err := client.Do(req)
	if err != nil {
		var network net.Error
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || (errors.As(err, &network) && network.Timeout()) {
			respond(false, "timeout", "请求超时，请检查接口状态后重试")
		} else {
			respond(false, "network", "无法连接模型服务，请检查接口地址和网络")
		}
		return
	}
	defer resp.Body.Close()
	// Authentication failures need no body parsing. Providers sometimes return
	// HTML or very large error pages; preserve the actionable classification.
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		respond(false, "authentication", "密钥无效、已过期或没有调用权限，请检查 API Key")
		return
	}
	body, err := safehttp.ReadBody(resp.Body, 64<<10)
	if err != nil {
		var network net.Error
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || (errors.As(err, &network) && network.Timeout()) {
			respond(false, "timeout", "读取响应超时，请稍后重试")
		} else {
			respond(false, "response", "模型服务响应不完整或超过大小限制")
		}
		return
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		category, message := "upstream", fmt.Sprintf("模型服务返回 HTTP %d，请检查服务状态或调用额度", resp.StatusCode)
		if resp.StatusCode == 404 {
			category, message = "model", "模型或接口不存在，请检查模型名称和 Base URL"
		}
		var failure struct {
			Error struct {
				Code string `json:"code"`
				Type string `json:"type"`
			} `json:"error"`
		}
		if json.Unmarshal(body, &failure) == nil && (strings.Contains(strings.ToLower(failure.Error.Code), "model") || strings.Contains(strings.ToLower(failure.Error.Type), "model")) {
			category, message = "model", "模型不可用或当前密钥没有访问权限，请检查模型名称"
		}
		respond(false, category, message)
		return
	}
	var result struct {
		Choices []struct {
			Message *struct {
				Content *string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &result) != nil || len(result.Choices) == 0 || result.Choices[0].Message == nil || result.Choices[0].Message.Content == nil || strings.TrimSpace(*result.Choices[0].Message.Content) == "" || (len(result.Error) > 0 && string(result.Error) != "null") {
		respond(false, "response", "服务返回了无法识别的模型响应，请检查兼容接口地址")
		return
	}
	respond(true, "success", "连接成功，模型已返回测试响应；测试未修改配置")
}
