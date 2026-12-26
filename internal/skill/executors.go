package skill

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/openilink/openilink-hub/internal/safehttp"
)

const (
	// DefaultHTTPTimeoutSec is the default HTTP skill timeout in seconds.
	DefaultHTTPTimeoutSec = 10
	// MinHTTPTimeoutSec is the lower clamp bound for HTTP skill timeouts.
	MinHTTPTimeoutSec = 1
	// MaxHTTPTimeoutSec is the upper clamp bound for HTTP skill timeouts.
	MaxHTTPTimeoutSec = 30
	// MaxHTTPResponseBytes caps external HTTP skill response bodies at 256 KiB.
	MaxHTTPResponseBytes = 256 * 1024
	// MaxReplyRunes caps rendered skill replies for WeChat readability.
	MaxReplyRunes = 4000

	replyTruncateMarker = "\n...(内容过长已截断)"
)

var blockedCustomHeaders = map[string]struct{}{
	"connection":          {},
	"keep-alive":          {},
	"proxy-authenticate":  {},
	"proxy-authorization": {},
	"proxy-connection":    {},
	"te":                  {},
	"trailer":             {},
	"transfer-encoding":   {},
	"upgrade":             {},
	"host":                {},
	"content-length":      {},
	"content-type":        {},
	"x-webot-secret":      {},
	"x-webot-signature":   {},
}

var privateNetTransport = func() http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.DialContext = (&net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
	}).DialContext
	t.TLSHandshakeTimeout = 5 * time.Second
	return t
}()

// BuiltinRegistry stores thread-safe built-in skill executors keyed by skill slug.
type BuiltinRegistry struct {
	mu        sync.RWMutex
	executors map[string]Executor
}

// NewBuiltinRegistry creates an empty BuiltinRegistry.
func NewBuiltinRegistry() *BuiltinRegistry {
	return &BuiltinRegistry{
		executors: make(map[string]Executor),
	}
}

// Register binds a built-in Executor to a skill slug.
func (r *BuiltinRegistry) Register(slug string, fn Executor) {
	if slug == "" || fn == nil {
		return
	}
	r.mu.Lock()
	r.executors[slug] = fn
	r.mu.Unlock()
}

// RegisterFunc binds an ExecutorFunc to a skill slug.
func (r *BuiltinRegistry) RegisterFunc(slug string, fn ExecutorFunc) {
	if fn == nil {
		return
	}
	r.Register(slug, fn)
}

// Get retrieves the built-in Executor registered under slug.
func (r *BuiltinRegistry) Get(slug string) (Executor, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	exec, ok := r.executors[slug]
	r.mu.RUnlock()
	return exec, ok
}

// List returns a sorted slice of all registered built-in slugs.
func (r *BuiltinRegistry) List() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	slugs := make([]string, 0, len(r.executors))
	for slug := range r.executors {
		slugs = append(slugs, slug)
	}
	r.mu.RUnlock()
	sort.Strings(slugs)
	return slugs
}

// TemplateExecutor renders static or variable-interpolated replies safely.
type TemplateExecutor struct {
	Location *time.Location
}

// NewTemplateExecutor constructs a TemplateExecutor.
func NewTemplateExecutor(loc *time.Location) *TemplateExecutor {
	if loc == nil {
		loc = time.Local
	}
	return &TemplateExecutor{Location: loc}
}

// Execute substitutes supported placeholders in TemplateConfig.Body using strings.NewReplacer.
func (e *TemplateExecutor) Execute(_ context.Context, req ExecuteRequest, skill EffectiveSkill) (ExecuteResponse, error) {
	if skill.TemplateConfig == nil {
		return ExecuteResponse{}, errors.New("template skill missing template_config")
	}
	loc := e.Location
	if loc == nil {
		loc = time.Local
	}

	vipExpiresText := "未开通"
	if req.User.IsVIP {
		if req.User.VIPExpiresAt == 0 {
			vipExpiresText = "永久有效"
		} else {
			vipExpiresText = time.Unix(req.User.VIPExpiresAt, 0).In(loc).Format("2006-01-02 15:04")
		}
	}

	plan := req.User.Plan
	if plan == "" {
		plan = PlanFree
	}

	replacer := strings.NewReplacer(
		"{{query}}", req.Query,
		"{{trigger}}", req.Trigger,
		"{{plan}}", plan,
		"{{points}}", strconv.Itoa(req.User.Points),
		"{{vip_expires_at}}", vipExpiresText,
		"{{sender_id}}", req.User.SenderID,
	)

	reply := TruncateReply(replacer.Replace(skill.TemplateConfig.Body), MaxReplyRunes)
	return ExecuteResponse{
		Reply:   reply,
		Consume: true,
	}, nil
}

// HTTPExecutor invokes external HTTP skills using Protocol v1.
type HTTPExecutor struct{}

// NewHTTPExecutor constructs an HTTPExecutor.
func NewHTTPExecutor() *HTTPExecutor {
	return &HTTPExecutor{}
}

type httpExecuteResponseWire struct {
	Reply        string         `json:"reply"`
	Consume      *bool          `json:"consume"`
	EnterSession bool           `json:"enter_session"`
	ExitSession  bool           `json:"exit_session"`
	Metadata     map[string]any `json:"metadata"`
}

// ComputeHMACSignature returns the Protocol v1 X-Webot-Signature header value ("sha256=<hex>").
func ComputeHMACSignature(secret string, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// ClampHTTPTimeout normalizes a configured timeout in seconds into [1s, 30s], defaulting to 10s.
func ClampHTTPTimeout(timeoutSec int) time.Duration {
	if timeoutSec <= 0 {
		timeoutSec = DefaultHTTPTimeoutSec
	}
	if timeoutSec < MinHTTPTimeoutSec {
		timeoutSec = MinHTTPTimeoutSec
	}
	if timeoutSec > MaxHTTPTimeoutSec {
		timeoutSec = MaxHTTPTimeoutSec
	}
	return time.Duration(timeoutSec) * time.Second
}

// Execute sends an HTTP POST JSON ExecuteRequest to the skill endpoint and parses ExecuteResponse.
func (e *HTTPExecutor) Execute(ctx context.Context, req ExecuteRequest, skill EffectiveSkill) (ExecuteResponse, error) {
	if skill.HTTPConfig == nil || strings.TrimSpace(skill.HTTPConfig.URL) == "" {
		return ExecuteResponse{}, errors.New("http skill missing endpoint configuration")
	}
	cfg := skill.HTTPConfig
	rawURL := strings.TrimSpace(cfg.URL)

	parsedURL, err := url.Parse(rawURL)
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" || parsedURL.User != nil {
		return ExecuteResponse{}, errors.New("invalid http skill endpoint configuration")
	}

	timeout := ClampHTTPTimeout(cfg.TimeoutSec)

	var client *http.Client
	if cfg.AllowPrivateNet {
		client = &http.Client{
			Timeout:   timeout,
			Transport: privateNetTransport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	} else {
		if err := safehttp.ValidateURL(parsedURL); err != nil {
			return ExecuteResponse{}, fmt.Errorf("blocked non-public endpoint: %w", err)
		}
		client = safehttp.NewClient(timeout)
	}

	req.ProtocolVersion = ProtocolVersionV1
	if req.ExtraConfig == nil {
		req.ExtraConfig = skill.MergedExtraConfig()
	}

	payload, err := json.Marshal(req)
	if err != nil {
		return ExecuteResponse{}, fmt.Errorf("encode execute request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(payload))
	if err != nil {
		return ExecuteResponse{}, errors.New("failed to build http skill request")
	}

	for k, v := range cfg.Headers {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		if _, blocked := blockedCustomHeaders[strings.ToLower(key)]; blocked {
			continue
		}
		httpReq.Header.Set(key, v)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	if cfg.Secret != "" {
		httpReq.Header.Set("X-Webot-Secret", cfg.Secret)
		httpReq.Header.Set("X-Webot-Signature", ComputeHMACSignature(cfg.Secret, payload))
	}

	resp, err := client.Do(httpReq)
	if err != nil {
		cleanErr := safehttp.WithoutURL(err)
		if errors.Is(cleanErr, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return ExecuteResponse{}, errors.New("http skill request timed out")
		}
		return ExecuteResponse{}, fmt.Errorf("http skill request failed: %w", cleanErr)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ExecuteResponse{}, fmt.Errorf("http skill returned status %d", resp.StatusCode)
	}

	if resp.ContentLength > MaxHTTPResponseBytes {
		return ExecuteResponse{}, fmt.Errorf("http skill response exceeds %d bytes", MaxHTTPResponseBytes)
	}

	body, err := safehttp.ReadBody(resp.Body, MaxHTTPResponseBytes)
	if err != nil {
		return ExecuteResponse{}, fmt.Errorf("read http skill response: %w", err)
	}

	var wire httpExecuteResponseWire
	if err := json.Unmarshal(body, &wire); err != nil {
		return ExecuteResponse{}, errors.New("http skill returned invalid json response")
	}

	consume := true
	if wire.Consume != nil {
		consume = *wire.Consume
	}

	return ExecuteResponse{
		Reply:        TruncateReply(wire.Reply, MaxReplyRunes),
		Consume:      consume,
		EnterSession: wire.EnterSession,
		ExitSession:  wire.ExitSession,
		Metadata:     wire.Metadata,
	}, nil
}

// TruncateReply trims s so its rune count does not exceed maxRunes, appending a
// clear truncation marker when truncated.
func TruncateReply(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	markerRunes := utf8.RuneCountInString(replyTruncateMarker)
	keep := maxRunes - markerRunes
	if keep <= 0 {
		// Fall back to keeping maxRunes runes directly if maxRunes is smaller than marker.
		return sliceRunes(s, maxRunes)
	}
	return sliceRunes(s, keep) + replyTruncateMarker
}

func sliceRunes(s string, maxRunes int) string {
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}
