package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/openilink/openilink-hub/internal/messaging"
	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/safehttp"
	"github.com/openilink/openilink-hub/internal/store"
)

const sendLease = 2 * time.Minute
const maxMediaDownloadBytes int64 = messaging.MaxMediaBytes

var safeHTTPClient = safehttp.NewDownloadClient(10 * time.Second)

type sendRequest struct {
	To       string `json:"to"`
	Type     string `json:"type"`
	Content  string `json:"content"`
	URL      string `json:"url"`
	Base64   string `json:"base64"`
	FileName string `json:"filename"`
	TraceID  string `json:"trace_id"`
}

func generateTraceID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "tr_" + hex.EncodeToString(b)
}

type sendExecutionKey struct{}
type sendExecution struct {
	repo    store.SendJobStore
	job     *store.SendJob
	owner   string
	started bool
}

type botSendBudget struct {
	tokens  float64
	updated time.Time
}

type botSendLimiter struct {
	mu   sync.Mutex
	bots map[string]botSendBudget
}

// A bot shares one budget across its callers: 60/minute, burst of five.
func (s *Server) allowSend(botID string, now time.Time) bool {
	s.sendLimitsOnce.Do(func() { s.sendLimits = &botSendLimiter{bots: make(map[string]botSendBudget)} })
	l := s.sendLimits
	l.mu.Lock()
	defer l.mu.Unlock()
	b, exists := l.bots[botID]
	if !exists {
		b = botSendBudget{tokens: 5, updated: now}
	}
	b.tokens = min(5, b.tokens+max(0, now.Sub(b.updated).Seconds()))
	b.updated = now
	allowed := b.tokens >= 1
	if allowed {
		b.tokens--
	}
	l.bots[botID] = b
	if len(l.bots) > 1024 {
		for id, v := range l.bots {
			if now.Sub(v.updated) > 10*time.Minute {
				delete(l.bots, id)
			}
		}
	}
	return allowed
}

func hashSend(value []byte) string { h := sha256.Sum256(value); return hex.EncodeToString(h[:]) }

// enqueueBotSendJob persists a durable send job scoped to botID and idempotencyKey.
// Returns (status, jobID, error).
func (s *Server) enqueueBotSendJob(ctx context.Context, botID, idempotencyKey string, req sendRequest) (string, string, error) {
	repo, ok := s.Store.(store.SendJobStore)
	if !ok {
		return "", "", errors.New("durable sending unavailable")
	}
	if req.Type == "" {
		req.Type = "text"
	}
	switch req.Type {
	case "text", "image", "video", "voice", "file":
	default:
		return "failed", "", nil
	}
	if req.Type == "text" && strings.TrimSpace(req.Content) == "" {
		return "failed", "", nil
	}
	if req.Type != "text" && req.Content == "" && req.URL == "" && req.Base64 == "" {
		return "failed", "", nil
	}
	job, _, err := s.reserveSendJob(repo, botID, botID, idempotencyKey, req)
	if errors.Is(err, errSendKeyConflict) || errors.Is(err, errSendRecipient) {
		return "failed", "", nil
	}
	if err != nil {
		return "", "", err
	}
	return job.Status, job.ID, nil
}

var (
	errSendKeyConflict = errors.New("idempotency key already used for another message")
	errSendRecipient   = errors.New("missing recipient, specify to or bind a WeChat account")
)

// Internal notifications use the bot ID. External callers use a per-token scope.
// Fingerprint before resolving the default recipient, then freeze it for all attempts.
func (s *Server) reserveSendJob(repo store.SendJobStore, botID, scope, idempotencyKey string, req sendRequest) (*store.SendJob, bool, error) {
	if req.TraceID == "" {
		req.TraceID = generateTraceID()
	}

	id := "sj_" + generateTraceID()[3:]
	key := idempotencyKey
	if key == "" {
		key = id
	}
	canonical := req
	canonical.TraceID = ""
	body, _ := json.Marshal(canonical)
	fingerprint := hashSend(body)
	keyHash := hashSend([]byte(key))

	if idempotencyKey != "" {
		existing, err := repo.FindSendJob(scope, keyHash)
		if err == nil {
			if existing.Fingerprint != fingerprint {
				return nil, false, errSendKeyConflict
			}
			return existing, false, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, false, errors.New("cannot read send receipt")
		}
	}

	if req.To == "" {
		b, err := s.Store.GetBot(botID)
		if err != nil {
			return nil, false, errors.New("cannot load bot")
		}
		if b.Provider == "ilink" {
			var credentials struct {
				UserID string `json:"ilink_user_id"`
			}
			if json.Unmarshal(b.Credentials, &credentials) != nil || credentials.UserID == "" {
				return nil, false, errSendRecipient
			}
			req.To = credentials.UserID
		}
	}

	payload, _ := json.Marshal(req)
	now := time.Now().Unix()
	job, created, err := repo.ReserveSendJob(&store.SendJob{
		ID: id, InstallationID: scope, BotID: botID,
		KeyHash: keyHash, Fingerprint: fingerprint, Payload: payload,
		CreatedAt: now, UpdatedAt: now, AvailableAt: now, ExpiresAt: now + 86400,
	})
	if err != nil {
		return nil, false, err
	}
	if job.Fingerprint != fingerprint {
		return nil, false, errSendKeyConflict
	}
	return job, created, nil
}

func (s *Server) executeBotSend(ctx context.Context, botID string, req sendRequest) (int, []byte) {
	errResp := func(code int, msg string) (int, []byte) {
		b, _ := json.Marshal(map[string]any{"ok": false, "error": msg})
		return code, b
	}
	if ctx.Err() != nil {
		return errResp(http.StatusServiceUnavailable, "send preparation canceled")
	}
	if !s.sendAuthorized(ctx, botID) {
		return errResp(http.StatusForbidden, "send token revoked or account disabled")
	}
	if s.BotManager == nil {
		return errResp(http.StatusServiceUnavailable, "bot manager unavailable")
	}
	botInst, ok := s.BotManager.GetInstance(botID)
	if !ok {
		b, err := s.Store.GetBot(botID)
		if err != nil {
			return errResp(http.StatusNotFound, "bot not found")
		}
		if b.Status == "session_expired" {
			return errResp(http.StatusServiceUnavailable, "bot session expired")
		}
		return errResp(http.StatusServiceUnavailable, "bot not connected")
	}

	if canSend, reason := s.checkSendability(botID, botInst.Status()); !canSend {
		return errResp(http.StatusConflict, reason)
	}
	if !s.allowSend(botID, time.Now()) {
		return errResp(http.StatusTooManyRequests, "bot send rate exceeded")
	}

	outMsg := provider.OutboundMessage{Recipient: req.To}
	itemType := req.Type
	if req.Type == "text" {
		outMsg.Text = req.Content
	} else {
		var mediaData []byte
		if req.Base64 != "" {
			var decErr error
			var mime string
			mediaData, mime, decErr = base64Decode(req.Base64)
			if decErr != nil || len(mediaData) == 0 {
				return errResp(http.StatusBadRequest, "invalid or empty base64 media")
			}
			if int64(len(mediaData)) > maxMediaDownloadBytes {
				return errResp(http.StatusRequestEntityTooLarge, "media exceeds 20 MiB")
			}
			if mime != "" && req.FileName == "" {
				req.FileName = defaultFileNameFromMIME(mime)
			}
		} else if req.URL != "" {
			var dlErr error
			var mime string
			mediaData, mime, dlErr = downloadURL(ctx, req.URL)
			if dlErr != nil {
				if errors.Is(dlErr, safehttp.ErrResponseTooLarge) {
					return errResp(http.StatusRequestEntityTooLarge, "media exceeds 20 MiB")
				}
				return errResp(http.StatusBadGateway, "media download failed")
			}
			if len(mediaData) == 0 {
				return errResp(http.StatusBadRequest, "empty media download")
			}
			if mime != "" && req.FileName == "" {
				req.FileName = defaultFileNameFromMIME(mime)
			}
		} else {
			outMsg.Text = req.Content
			itemType = "text"
		}
		if mediaData != nil {
			outMsg.Data = mediaData
			outMsg.FileName = req.FileName
			if outMsg.FileName == "" {
				outMsg.FileName = defaultFileName(req.Type, mediaData)
			}
		}
	}

	resolved, resolveErr := messaging.ResolveOutbound(ctx, s.Store, botID, botInst.Status(), outMsg)
	if resolveErr != nil {
		return errResp(sendErrorStatus(resolveErr), resolveErr.Error())
	}
	outMsg = resolved
	req.To = resolved.Recipient
	if ctx.Err() != nil {
		return errResp(http.StatusServiceUnavailable, "send preparation canceled")
	}
	// Media preparation can take seconds. Recheck immediately before delivery.
	if !s.sendAuthorized(ctx, botID) {
		return errResp(http.StatusForbidden, "send token revoked or account disabled")
	}
	if execution, ok := ctx.Value(sendExecutionKey{}).(*sendExecution); ok {
		claimed, claimErr := execution.repo.MarkSendJobSending(execution.job.ID, execution.owner, time.Now().Unix())
		if claimErr != nil || !claimed {
			return errResp(http.StatusServiceUnavailable, "send lease lost before delivery")
		}
		execution.started = true
	}

	clientID, err := botInst.Send(ctx, outMsg)
	if err != nil {
		if errors.Is(err, provider.ErrSendNotStarted) {
			if execution, ok := ctx.Value(sendExecutionKey{}).(*sendExecution); ok {
				execution.started = false
			}
			return errResp(sendErrorStatus(err), err.Error())
		}
		status := "unknown"
		detail := "send outcome unknown; check WeChat before retrying"
		if req.Type == "text" && errors.Is(err, provider.ErrSendRejected) {
			status = "failed"
			detail = "message rejected by upstream"
		}
		// Provider errors may contain signed URLs or transport credentials.
		slog.Error("send job: send failed", "bot_id", botID, "status", status)
		b, _ := json.Marshal(map[string]any{"ok": false, "error": detail, "status": status})
		return http.StatusBadGateway, b
	}

	mediaStatus := ""
	mediaKeys := json.RawMessage(`{}`)
	if len(outMsg.Data) > 0 && s.ObjectStore != nil {
		ct := detectContentType(itemType)
		ext := detectExt(outMsg.FileName, itemType)
		now := time.Now()
		var rnd [4]byte
		_, _ = rand.Read(rnd[:])
		key := fmt.Sprintf("%s/%s/out_%d_%x%s", botID,
			now.Format("2006/01/02"), now.UnixMilli(), rnd, ext)
		if _, err := s.ObjectStore.Put(ctx, key, ct, outMsg.Data); err == nil {
			mediaStatus = "ready"
			mediaKeys, _ = json.Marshal(map[string]string{"0": key})
		} else {
			slog.Warn("send job: objectstore put failed", "key", key, "err", err)
		}
	}

	item := map[string]any{"type": itemType}
	if outMsg.Text != "" {
		item["text"] = outMsg.Text
	}
	if outMsg.FileName != "" {
		item["file_name"] = outMsg.FileName
	}
	itemList, _ := json.Marshal([]any{item})
	_, historyErr := s.Store.SaveMessage(&store.Message{
		BotID:       botID,
		Direction:   "outbound",
		ToUserID:    req.To,
		ClientID:    clientID,
		MessageType: 2,
		ItemList:    itemList,
		MediaStatus: mediaStatus,
		MediaKeys:   mediaKeys,
	})
	if historyErr != nil {
		slog.Error("send job: message accepted but history persistence failed", "bot_id", botID, "client_id", clientID, "err", historyErr)
	}

	b, _ := json.Marshal(map[string]any{
		"ok":            true,
		"client_id":     clientID,
		"trace_id":      req.TraceID,
		"status":        "accepted",
		"history_saved": historyErr == nil,
	})
	return http.StatusOK, b
}

func (s *Server) runSendJob(ctx context.Context, repo store.SendJobStore, job *store.SendJob, owner, botID string, req sendRequest, async bool) (result *store.SendJob) {
	if hash, external := strings.CutPrefix(job.InstallationID, store.HTTPSendScopePrefix); external {
		ctx = context.WithValue(ctx, sendTokenKey{}, hash)
	}
	execution := &sendExecution{repo: repo, job: job, owner: owner}
	ctx, cancel := context.WithCancel(context.WithValue(ctx, sendExecutionKey{}, execution))
	defer cancel()
	done := make(chan struct{})
	defer close(done)
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				now := time.Now().Unix()
				ok, err := repo.TouchSendJob(job.ID, owner, now, now+int64(sendLease.Seconds()))
				if err != nil || !ok {
					cancel()
					return
				}
			}
		}
	}()

	var code int
	var body []byte
	defer func() {
		if recovered := recover(); recovered != nil {
			slog.Error("send job panicked", "job_id", job.ID)
			code = 500
			body = []byte(`{"ok":false,"error":"send job interrupted"}`)
		}
		if code == 0 {
			code = 500
			body = []byte(`{"ok":false,"error":"send job produced no result"}`)
		}
		state := "failed"
		if code >= 200 && code < 300 {
			state = "accepted"
		} else if execution.started {
			state = "unknown"
			var response struct {
				Status string `json:"status"`
			}
			_ = json.Unmarshal(body, &response)
			if response.Status == "failed" {
				state = "failed"
			}
		}
		now := time.Now().Unix()
		available := now
		if !execution.started && job.ExpiresAt > now && (code == 429 || async && (code == 409 || code == 503 || code >= 500 && job.Attempts < 5)) {
			state = "queued"
			available = now + 10
		}
		ok, err := repo.FinishSendJob(job.ID, owner, state, code, json.RawMessage(body), available, now)
		if err != nil || !ok {
			slog.Error("cannot finalize send job", "job_id", job.ID, "err", err)
			job.Status = "unknown"
			job.HTTPStatus = 503
			job.Response = json.RawMessage(`{"ok":false,"error":"cannot persist delivery result; do not retry with a new key"}`)
		} else {
			job.Status = state
			job.HTTPStatus = code
			job.Response = json.RawMessage(body)
		}
		result = job
	}()

	code, body = s.executeBotSend(ctx, botID, req)
	return job
}

// RunSendWorker processes persisted send jobs.
func (s *Server) RunSendWorker(ctx context.Context) {
	repo, ok := s.Store.(store.SendJobStore)
	if !ok {
		return
	}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	defer wg.Wait()
	lastRecovery := int64(0)
	for {
		if ctx.Err() != nil {
			return
		}
		now := time.Now().Unix()
		if now-lastRecovery >= 10 {
			if err := repo.RecoverSendJobs(now); err != nil {
				slog.Error("recover send jobs failed", "err", err)
			}
			lastRecovery = now
		}
		capacity := cap(sem) - len(sem)
		if capacity == 0 {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				continue
			}
		}
		jobs, err := repo.DueSendJobs(now, capacity)
		if err != nil {
			slog.Error("load send jobs failed", "err", err)
		}
		for _, job := range jobs {
			select {
			case sem <- struct{}{}:
			default:
				continue
			}
			owner := generateTraceID()
			claimed, err := repo.ClaimSendJob(job.ID, owner, now, now+int64(sendLease.Seconds()))
			if err != nil || !claimed {
				if err != nil {
					slog.Warn("claim send job failed", "job_id", job.ID, "err", err)
				}
				<-sem
				continue
			}
			wg.Add(1)
			go func(job store.SendJob) {
				defer wg.Done()
				defer func() { <-sem }()
				job.Attempts++
				b, err := s.Store.GetBot(job.BotID)
				var req sendRequest
				if err != nil || b == nil || json.Unmarshal(job.Payload, &req) != nil {
					_, _ = repo.FinishSendJob(job.ID, owner, "failed", 403, json.RawMessage(`{"ok":false,"error":"bot or stored request unavailable"}`), now, now)
					return
				}
				taskCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
				defer cancel()
				s.runSendJob(taskCtx, repo, &job, owner, job.BotID, req, true)
			}(job)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func defaultFileNameFromMIME(mime string) string {
	switch mime {
	case "image/png":
		return "image.png"
	case "image/jpeg":
		return "image.jpg"
	case "image/gif":
		return "image.gif"
	case "image/webp":
		return "image.webp"
	case "video/mp4":
		return "video.mp4"
	default:
		if strings.HasPrefix(mime, "image/") {
			return "image." + strings.TrimPrefix(mime, "image/")
		}
		if strings.HasPrefix(mime, "video/") {
			return "video." + strings.TrimPrefix(mime, "video/")
		}
		return "file"
	}
}

func defaultFileName(mediaType string, data []byte) string {
	switch mediaType {
	case "image":
		if len(data) > 3 && data[0] == 0xFF && data[1] == 0xD8 {
			return "image.jpg"
		}
		if len(data) > 4 && string(data[:4]) == "GIF8" {
			return "image.gif"
		}
		return "image.png"
	case "video":
		return "video.mp4"
	default:
		return "file"
	}
}

func parseBase64Input(s string) (b64, mime string) {
	if strings.HasPrefix(s, "data:") {
		commaIdx := strings.Index(s, ",")
		if commaIdx > 0 {
			header := s[5:commaIdx]
			b64 = s[commaIdx+1:]
			semicolonIdx := strings.Index(header, ";")
			if semicolonIdx > 0 {
				mime = header[:semicolonIdx]
			} else {
				mime = header
			}
			return
		}
	}
	return s, ""
}

func base64Decode(s string) ([]byte, string, error) {
	b64, mime := parseBase64Input(s)
	data, err := base64.StdEncoding.DecodeString(b64)
	return data, mime, err
}

func downloadURL(ctx context.Context, rawURL string) ([]byte, string, error) {
	return safehttp.DownloadWithClient(ctx, safeHTTPClient, rawURL, maxMediaDownloadBytes)
}
