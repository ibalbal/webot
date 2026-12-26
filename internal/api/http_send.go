package api

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/openilink/openilink-hub/internal/auth"
	"github.com/openilink/openilink-hub/internal/messaging"
	"github.com/openilink/openilink-hub/internal/safehttp"
	"github.com/openilink/openilink-hub/internal/store"
)

const (
	sendJobsRoute   = "/bot/v1/message/jobs"
	sendTokenPrefix = "wbs_"
	sendTokenBytes  = 32
)

func (s *Server) registerHTTPSendRoutes(mux, protected *http.ServeMux) {
	for _, method := range []string{"GET", "POST", "PUT", "DELETE"} {
		protected.HandleFunc(method+" /api/bots/{id}/send-token", s.handleSendToken)
	}
	mux.HandleFunc("POST /bot/v1/message/send", s.handleHTTPSend)
	mux.HandleFunc("POST /bot/v1/messages/send", s.handleHTTPSend)
	mux.HandleFunc("POST "+sendJobsRoute, s.handleHTTPSend)
	mux.HandleFunc("GET "+sendJobsRoute+"/{id}", s.handleHTTPSend)
}

// Only the signed-in owner can issue a credential. Never put it in skill
// configuration, bot listings, or responses to subsequent reads.
func (s *Server) handleSendToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	b, err := s.Store.GetBot(r.PathValue("id"))
	if err != nil || b.UserID != auth.UserIDFromContext(r.Context()) {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	repo, ok := s.Store.(store.SendTokenStore)
	if !ok {
		jsonError(w, "send tokens unavailable", http.StatusNotImplemented)
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		t, err := repo.GetSendToken(b.ID)
		if errors.Is(err, sql.ErrNoRows) {
			writeJSON(w, 200, map[string]bool{"enabled": false})
		} else if err != nil {
			jsonError(w, "无法读取发送令牌", 500)
		} else {
			writeJSON(w, 200, map[string]any{"enabled": true, "suffix": t.Suffix, "created_at": t.CreatedAt})
		}
	case http.MethodDelete:
		if err := repo.DeleteSendToken(b.ID); err != nil {
			jsonError(w, "无法撤销发送令牌", 500)
			return
		}
		jsonOK(w)
	case http.MethodPost, http.MethodPut:
		var secret [sendTokenBytes]byte
		rand.Read(secret[:])
		raw := sendTokenPrefix + base64.RawURLEncoding.EncodeToString(secret[:])
		t := &store.SendToken{BotID: b.ID, UserID: b.UserID, Hash: hashSend([]byte(raw)), Suffix: raw[len(raw)-6:], CreatedAt: time.Now().Unix()}
		err := repo.PutSendToken(t, r.Method == http.MethodPut)
		if errors.Is(err, store.ErrSendTokenExists) {
			jsonError(w, "当前机器人已有令牌，请刷新后再操作", 409)
			return
		}
		if err != nil {
			jsonError(w, "无法生成发送令牌", 500)
			return
		}
		writeJSON(w, 200, map[string]any{"enabled": true, "token": raw, "suffix": t.Suffix, "created_at": t.CreatedAt})
	}
}

type sendTokenKey struct{}

func (s *Server) activeSendToken(hash string) (*store.SendToken, error) {
	repo, ok := s.Store.(store.SendTokenStore)
	if !ok {
		return nil, errors.New("send tokens unavailable")
	}
	t, err := repo.FindSendToken(hash)
	if err != nil {
		return nil, err
	}
	u, err := s.Store.GetUserByID(t.UserID)
	if err != nil {
		return nil, err
	}
	if u.Status != store.StatusActive {
		return nil, sql.ErrNoRows
	}
	return t, nil
}

func (s *Server) sendAuthorized(ctx context.Context, botID string) bool {
	hash, external := ctx.Value(sendTokenKey{}).(string)
	if !external {
		return s.scheduleSendAuthorized(ctx, botID)
	}
	t, err := s.activeSendToken(hash)
	return err == nil && t.BotID == botID
}

func (s *Server) handleHTTPSend(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	scheme, raw, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") || len(r.Header.Values("Authorization")) != 1 ||
		!strings.HasPrefix(raw, sendTokenPrefix) || len(raw) != len(sendTokenPrefix)+base64.RawURLEncoding.EncodedLen(sendTokenBytes) {
		jsonError(w, "send token required", 401)
		return
	}
	t, err := s.activeSendToken(hashSend([]byte(raw)))
	if errors.Is(err, sql.ErrNoRows) {
		jsonError(w, "invalid or revoked send token", 401)
		return
	}
	if err != nil {
		jsonError(w, "cannot verify send token", 503)
		return
	}
	scope := store.HTTPSendScopePrefix + t.Hash
	repo, ok := s.Store.(store.SendJobStore)
	if !ok {
		jsonError(w, "send jobs unavailable", 501)
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		job, err := repo.GetSendJob(r.PathValue("id"))
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			jsonError(w, "cannot load send job", 500)
			return
		}
		if err != nil || job.BotID != t.BotID || job.InstallationID != scope {
			jsonError(w, "job not found", 404)
			return
		}
		writeJSON(w, 200, map[string]any{"job_id": job.ID, "status": job.Status, "attempts": job.Attempts, "http_status": job.HTTPStatus, "result": job.Response})
		return
	}

	key := r.Header.Get("Idempotency-Key")
	if keys := r.Header.Values("Idempotency-Key"); len(keys) > 0 && (len(keys) != 1 || len(key) == 0 ||
		len(key) > 128 || strings.IndexFunc(key, func(c rune) bool { return c < 33 || c > 126 }) >= 0) {
		jsonError(w, "Idempotency-Key must be 1-128 printable ASCII characters without spaces", 400)
		return
	}
	req, err := parseHTTPSend(r)
	if err != nil {
		jsonError(w, err.Error(), sendParseStatus(err))
		return
	}
	async := r.Pattern == "POST "+sendJobsRoute
	if !async && key == "" {
		if req.TraceID == "" {
			req.TraceID = generateTraceID()
		}
		ctx := context.WithValue(r.Context(), sendTokenKey{}, t.Hash)
		code, body := s.executeBotSend(ctx, t.BotID, req)
		if code == 429 {
			w.Header().Set("Retry-After", "1")
		}
		writeJSON(w, code, json.RawMessage(body))
		return
	}
	job, created, err := s.reserveSendJob(repo, t.BotID, scope, key, req)
	switch {
	case errors.Is(err, errSendKeyConflict):
		jsonError(w, err.Error(), 409)
		return
	case errors.Is(err, errSendRecipient):
		jsonError(w, err.Error(), 400)
		return
	case errors.Is(err, store.ErrSendQueueFull):
		w.Header().Set("Retry-After", "10")
		jsonError(w, "bot send queue full", 429)
		return
	case err != nil:
		jsonError(w, "cannot persist send job", 503)
		return
	}
	w.Header().Set("Location", sendJobsRoute+"/"+job.ID)
	if !created {
		w.Header().Set("Idempotency-Replayed", "true")
	} else if !async {
		// Claim the same durable job the worker sees. If busy, return a
		// receipt and let the worker send it instead of sending twice.
		owner := generateTraceID()
		now := time.Now().Unix()
		claimed, claimErr := repo.ClaimSendJob(job.ID, owner, now, now+int64(sendLease.Seconds()))
		if claimErr == nil && claimed {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 90*time.Second)
			defer cancel()
			if json.Unmarshal(job.Payload, &req) != nil {
				// The payload was serialized locally. Never send a partial request.
				jsonError(w, "invalid stored request", 500)
				return
			}
			job = s.runSendJob(ctx, repo, job, owner, t.BotID, req, false)
		}
	}
	switch job.Status {
	case "queued", "preparing", "sending":
		writeJSON(w, 202, map[string]any{"ok": true, "job_id": job.ID, "status": job.Status})
	default:
		var response map[string]any
		if json.Unmarshal(job.Response, &response) != nil || response == nil {
			jsonError(w, "cannot read send receipt", 500)
			return
		}
		response["status"], response["job_id"] = job.Status, job.ID
		writeJSON(w, job.HTTPStatus, response)
	}
}

func parseHTTPSend(r *http.Request) (sendRequest, error) {
	var req sendRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return req, invalidSendJSON(err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return req, invalidSendJSON(err)
	}
	if req.Type == "" {
		req.Type = "text"
	}
	if strings.TrimSpace(req.To) != req.To || len(req.To) > 512 || len(req.TraceID) > 128 {
		return req, errors.New("invalid to or trace_id")
	}
	switch req.Type {
	case "text":
		if strings.TrimSpace(req.Content) == "" || req.URL != "" || req.Base64 != "" || req.FileName != "" {
			return req, errors.New("text requires non-empty content and no media fields")
		}
	case "image", "video", "voice", "file":
		if (req.URL == "") == (req.Base64 == "") || req.Content != "" {
			return req, errors.New("media requires exactly one of url or base64 and no content")
		}
		if req.Type == "voice" {
			if req.FileName == "" {
				req.FileName = "voice.wav"
			} else if !strings.HasSuffix(strings.ToLower(req.FileName), ".wav") {
				return req, errors.New("voice requires a WAV file")
			}
		}
		if req.URL != "" {
			u, err := url.Parse(req.URL)
			if err != nil || safehttp.ValidateURL(u) != nil {
				return req, errors.New("media url must be a public HTTP(S) URL")
			}
		} else {
			data, _, err := base64Decode(req.Base64)
			if err != nil || len(data) == 0 {
				return req, errors.New("invalid or empty base64 media")
			}
			if int64(len(data)) > maxMediaDownloadBytes {
				return req, messaging.ErrMediaTooLarge
			}
		}
	default:
		return req, errors.New("unsupported message type")
	}
	return req, nil
}

func invalidSendJSON(err error) error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return tooLarge
	}
	return errors.New("expected one JSON object with supported send fields")
}
