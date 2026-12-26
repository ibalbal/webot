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

	"github.com/openilink/openilink-hub/internal/safehttp"
	"github.com/openilink/openilink-hub/internal/store"
)

const (
	defaultRouterTimeoutMs   = 4000
	minRouterTimeoutMs       = 1000
	maxRouterTimeoutMs       = 15000
	defaultRouterTestTimeout = 10 * time.Second
)

var routerConfigKeys = []string{
	store.RouterConfigKeyEnabled,
	store.RouterConfigKeyBaseURL,
	store.RouterConfigKeyAPIKey,
	store.RouterConfigKeyModel,
	store.RouterConfigKeyTimeoutMs,
	store.RouterConfigKeySystemPrompt,
}

type routerConfigRequest struct {
	Enabled      json.RawMessage `json:"enabled"`
	BaseURL      *string         `json:"base_url"`
	APIKey       *string         `json:"api_key"`
	ClearAPIKey  bool            `json:"clear_api_key"`
	Model        *string         `json:"model"`
	TimeoutMs    json.RawMessage `json:"timeout_ms"`
	SystemPrompt *string         `json:"system_prompt"`
}

func decodeRouterConfig(w http.ResponseWriter, r *http.Request) (routerConfigRequest, error) {
	var request routerConfigRequest
	r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&request); err != nil {
		return request, fmt.Errorf("AI 路由配置格式无效或超过大小限制")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return request, fmt.Errorf("请只提交一份 AI 路由配置")
	}
	return request, nil
}

func parseFlexBool(raw json.RawMessage) (present bool, val bool, err error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return false, false, nil
	}
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return true, b, nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		s = strings.TrimSpace(strings.ToLower(s))
		if s == "true" {
			return true, true, nil
		}
		if s == "false" {
			return true, false, nil
		}
	}
	return true, false, fmt.Errorf("enabled 需为布尔值 true 或 false")
}

func parseFlexTimeoutMs(raw json.RawMessage) (present bool, clear bool, val int, err error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return false, false, 0, nil
	}
	if trimmed == "null" {
		return true, true, 0, nil
	}
	var n int
	if json.Unmarshal(raw, &n) == nil {
		return true, false, n, nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		s = strings.TrimSpace(s)
		if s == "" {
			return true, true, 0, nil
		}
		parsed, convErr := strconv.Atoi(s)
		if convErr != nil {
			return true, false, 0, fmt.Errorf("timeout_ms 需为 %d 到 %d 的整数", minRouterTimeoutMs, maxRouterTimeoutMs)
		}
		return true, false, parsed, nil
	}
	return true, false, 0, fmt.Errorf("timeout_ms 需为 %d 到 %d 的整数", minRouterTimeoutMs, maxRouterTimeoutMs)
}

// prepareRouterConfig validates the complete candidate before any database mutation.
// An omitted, empty, or unchanged masked API key is omitted from writes so it preserves the saved secret.
func prepareRouterConfig(current map[string]string, request routerConfigRequest) (map[string]string, map[string]string, []string, error) {
	candidate := make(map[string]string, len(current))
	for k, v := range current {
		candidate[k] = v
	}
	values := map[string]string{}
	var deletes []string

	if present, enabled, err := parseFlexBool(request.Enabled); err != nil {
		return nil, nil, nil, err
	} else if present {
		str := strconv.FormatBool(enabled)
		candidate[store.RouterConfigKeyEnabled] = str
		values[store.RouterConfigKeyEnabled] = str
	}

	if present, clear, timeoutMs, err := parseFlexTimeoutMs(request.TimeoutMs); err != nil {
		return nil, nil, nil, err
	} else if present {
		if clear {
			candidate[store.RouterConfigKeyTimeoutMs] = ""
			deletes = append(deletes, store.RouterConfigKeyTimeoutMs)
		} else {
			if timeoutMs < minRouterTimeoutMs || timeoutMs > maxRouterTimeoutMs {
				return nil, nil, nil, fmt.Errorf("timeout_ms 需在 %d 到 %d 毫秒之间", minRouterTimeoutMs, maxRouterTimeoutMs)
			}
			str := strconv.Itoa(timeoutMs)
			candidate[store.RouterConfigKeyTimeoutMs] = str
			values[store.RouterConfigKeyTimeoutMs] = str
		}
	}

	stringFields := map[string]*string{
		store.RouterConfigKeyBaseURL:      request.BaseURL,
		store.RouterConfigKeyModel:        request.Model,
		store.RouterConfigKeySystemPrompt: request.SystemPrompt,
	}
	for key, ptr := range stringFields {
		if ptr == nil {
			continue
		}
		value := *ptr
		if key != store.RouterConfigKeySystemPrompt {
			value = strings.TrimSpace(value)
		}
		candidate[key] = value
		if value == "" {
			deletes = append(deletes, key)
		} else {
			values[key] = value
		}
	}

	if request.ClearAPIKey {
		candidate[store.RouterConfigKeyAPIKey] = ""
		deletes = append(deletes, store.RouterConfigKeyAPIKey)
	} else if request.APIKey != nil {
		key := strings.TrimSpace(*request.APIKey)
		if key != "" && key != maskSecret(current[store.RouterConfigKeyAPIKey]) {
			if strings.Contains(key, "*") || len(key) > 8192 || strings.IndexFunc(key, unicode.IsControl) >= 0 {
				return nil, nil, nil, fmt.Errorf("API Key 格式无效，请填写完整密钥或保留已保存的密钥")
			}
			candidate[store.RouterConfigKeyAPIKey] = key
			values[store.RouterConfigKeyAPIKey] = key
		}
	}

	if raw := candidate[store.RouterConfigKeyBaseURL]; raw != "" {
		u, err := url.Parse(raw)
		if err != nil || len(raw) > 2048 || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
			return nil, nil, nil, fmt.Errorf("接口地址需为不含账号、查询参数和片段的 HTTP(S) Base URL")
		}
		if strings.HasSuffix(strings.TrimRight(u.Path, "/"), "/chat/completions") {
			return nil, nil, nil, fmt.Errorf("接口地址请填写 Base URL，不要包含 /chat/completions")
		}
	}
	if value := candidate[store.RouterConfigKeyModel]; !validAIModel(value, true) {
		return nil, nil, nil, fmt.Errorf("模型名称不能包含空白或控制字符，长度最多256字节")
	}
	if len(candidate[store.RouterConfigKeySystemPrompt]) > 64<<10 {
		return nil, nil, nil, fmt.Errorf("系统提示词最多64 KiB")
	}
	if raw := candidate[store.RouterConfigKeyTimeoutMs]; raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < minRouterTimeoutMs || n > maxRouterTimeoutMs {
			return nil, nil, nil, fmt.Errorf("timeout_ms 需在 %d 到 %d 毫秒之间", minRouterTimeoutMs, maxRouterTimeoutMs)
		}
	}

	return candidate, values, deletes, nil
}

// GET /api/admin/config/router
func (s *Server) handleGetRouterConfig(w http.ResponseWriter, r *http.Request) {
	dbConf, err := s.Store.ListConfigByPrefix(store.RouterConfigPrefix)
	if err != nil {
		jsonError(w, "无法读取 AI 路由配置，请稍后重试", http.StatusInternalServerError)
		return
	}
	baseURL := dbConf[store.RouterConfigKeyBaseURL]
	model := dbConf[store.RouterConfigKeyModel]
	rawKey := dbConf[store.RouterConfigKeyAPIKey]
	timeoutMs := defaultRouterTimeoutMs
	if raw := dbConf[store.RouterConfigKeyTimeoutMs]; raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= minRouterTimeoutMs && n <= maxRouterTimeoutMs {
			timeoutMs = n
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":       dbConf[store.RouterConfigKeyEnabled] == "true",
		"configured":    baseURL != "" && model != "",
		"base_url":      baseURL,
		"api_key":       maskSecret(rawKey),
		"has_api_key":   rawKey != "",
		"model":         model,
		"timeout_ms":    timeoutMs,
		"system_prompt": dbConf[store.RouterConfigKeySystemPrompt],
	})
}

// PUT /api/admin/config/router
func (s *Server) handleSetRouterConfig(w http.ResponseWriter, r *http.Request) {
	request, err := decodeRouterConfig(w, r)
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	current, err := s.Store.ListConfigByPrefix(store.RouterConfigPrefix)
	if err != nil {
		jsonError(w, "无法读取 AI 路由配置，请稍后重试", http.StatusInternalServerError)
		return
	}
	_, values, deletes, err := prepareRouterConfig(current, request)
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	atomic, ok := s.Store.(store.AtomicConfigStore)
	if !ok {
		jsonError(w, "当前存储不支持原子配置保存", http.StatusNotImplemented)
		return
	}
	if err := atomic.UpdateConfig(values, deletes); err != nil {
		jsonError(w, "AI 路由配置保存失败，原配置未更改", http.StatusInternalServerError)
		return
	}
	jsonOK(w)
}

// DELETE /api/admin/config/router
func (s *Server) handleDeleteRouterConfig(w http.ResponseWriter, r *http.Request) {
	atomic, ok := s.Store.(store.AtomicConfigStore)
	if !ok {
		jsonError(w, "当前存储不支持原子配置保存", http.StatusNotImplemented)
		return
	}
	if err := atomic.UpdateConfig(nil, routerConfigKeys); err != nil {
		jsonError(w, "AI 路由配置清除失败，原配置未更改", http.StatusInternalServerError)
		return
	}
	jsonOK(w)
}

// POST /api/admin/config/router/test
// Performs one explicit, bounded chat/completions probe without mutating saved config.
// Supports both cloud APIs and local/LAN Ollama endpoints (API key optional).
func (s *Server) handleTestRouterConfig(w http.ResponseWriter, r *http.Request) {
	request, err := decodeRouterConfig(w, r)
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	current, err := s.Store.ListConfigByPrefix(store.RouterConfigPrefix)
	if err != nil {
		jsonError(w, "无法读取 AI 路由配置，请稍后重试", http.StatusInternalServerError)
		return
	}
	candidate, _, _, err := prepareRouterConfig(current, request)
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}

	baseURL := candidate[store.RouterConfigKeyBaseURL]
	model := candidate[store.RouterConfigKeyModel]
	if baseURL == "" {
		jsonError(w, "请先填写路由模型的 Base URL", http.StatusBadRequest)
		return
	}
	if model == "" {
		jsonError(w, "请先填写路由模型名称", http.StatusBadRequest)
		return
	}

	timeout := defaultRouterTestTimeout
	if raw := candidate[store.RouterConfigKeyTimeoutMs]; raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= minRouterTimeoutMs && n <= maxRouterTimeoutMs {
			timeout = time.Duration(n) * time.Millisecond
		}
	}

	payload, _ := json.Marshal(map[string]any{
		"model":       model,
		"max_tokens":  16,
		"temperature": 0,
		"messages": []map[string]string{
			{"role": "user", "content": "Reply with OK only."},
		},
	})

	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		jsonError(w, "接口地址无效", http.StatusBadRequest)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey := candidate[store.RouterConfigKeyAPIKey]; apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	client := http.Client{Timeout: timeout}
	if s.AIHTTPClient != nil {
		client = *s.AIHTTPClient
		client.Timeout = timeout
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	started := time.Now()
	respond := func(ok bool, category, message string) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":         ok,
			"category":   category,
			"message":    message,
			"elapsed_ms": time.Since(started).Milliseconds(),
		})
	}

	resp, err := client.Do(req)
	if err != nil {
		var network net.Error
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || (errors.As(err, &network) && network.Timeout()) {
			respond(false, "timeout", "请求超时，请检查路由模型服务状态或调大超时时间")
		} else {
			respond(false, "network", "无法连接路由模型服务，请检查 Base URL 和网络")
		}
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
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
		if resp.StatusCode == http.StatusNotFound {
			category, message = "model", "模型或接口不存在，请检查模型名称和 Base URL"
		}
		var failure struct {
			Error struct {
				Code string `json:"code"`
				Type string `json:"type"`
			} `json:"error"`
		}
		if json.Unmarshal(body, &failure) == nil &&
			(strings.Contains(strings.ToLower(failure.Error.Code), "model") ||
				strings.Contains(strings.ToLower(failure.Error.Type), "model")) {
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
	if json.Unmarshal(body, &result) != nil ||
		len(result.Choices) == 0 ||
		result.Choices[0].Message == nil ||
		result.Choices[0].Message.Content == nil ||
		strings.TrimSpace(*result.Choices[0].Message.Content) == "" ||
		(len(result.Error) > 0 && string(result.Error) != "null") {
		respond(false, "response", "服务返回了无法识别的模型响应，请检查兼容接口地址")
		return
	}

	respond(true, "success", "连接成功，路由模型已返回测试响应；测试未修改配置")
}
