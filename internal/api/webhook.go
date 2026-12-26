package api

import (
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/openilink/openilink-hub/internal/auth"
	"github.com/openilink/openilink-hub/internal/safehttp"
	"github.com/openilink/openilink-hub/internal/store"
)

func (s *Server) registerWebhookRoutes(mux *http.ServeMux) {
	const root = "/api/bots/{id}/webhooks"
	for _, pattern := range []string{"GET " + root, "POST " + root, "PUT " + root + "/{hookID}", "DELETE " + root + "/{hookID}", "GET " + root + "/{hookID}/deliveries"} {
		mux.HandleFunc(pattern, s.handleWebhook)
	}
}

func webhookEndpoint(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || u.Scheme != "https" || strings.Contains(raw, "#") || safehttp.ValidateURL(u) != nil {
		return "", false
	}
	if strings.HasSuffix(u.Host, ":") {
		return "", false
	}
	if port := u.Port(); port != "" {
		if p, err := strconv.ParseUint(port, 10, 16); err != nil || p == 0 {
			return "", false
		}
	}
	return "https://" + u.Host, true
}

func validWebhookEvents(events []string) bool {
	known := map[string]bool{"message.received": true, "customer.created": true, "send.accepted": true, "send.failed": true, "send.unknown": true, "bot.offline": true}
	for _, event := range events {
		if !known[event] {
			return false
		}
		delete(known, event)
	}
	return len(events) > 0
}

func decodeWebhook(r *http.Request, target any) bool {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	return d.Decode(target) == nil && d.Decode(new(any)) == io.EOF
}

func (s *Server) handleWebhook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	b, err := s.Store.GetBot(r.PathValue("id"))
	if err != nil || b == nil || b.UserID != auth.UserIDFromContext(r.Context()) {
		jsonError(w, "not found", 404)
		return
	}
	repo, ok := s.Store.(store.WebhookStore)
	if !ok {
		jsonError(w, "Webhook 存储不可用", 501)
		return
	}
	id := r.PathValue("hookID")
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if id == "" {
			var list []store.Webhook
			list, err = repo.ListWebhooks(b.ID)
			if err == nil {
				for i := range list {
					list[i].URL, _ = webhookEndpoint(list[i].URL)
				}
				writeJSON(w, 200, map[string]any{"items": list})
				return
			}
		} else {
			var list []store.WebhookDelivery
			list, err = repo.WebhookDeliveries(b.ID, id)
			if err == nil {
				writeJSON(w, 200, map[string]any{"items": list})
				return
			}
		}
	case http.MethodPost:
		var input struct {
			URL    string   `json:"url"`
			Events []string `json:"events"`
		}
		if !decodeWebhook(r, &input) || !validWebhookEvents(input.Events) {
			jsonError(w, "请指定有效且不重复的订阅事件", 400)
			return
		}
		raw := strings.TrimSpace(input.URL)
		host, valid := webhookEndpoint(raw)
		if !valid {
			jsonError(w, "请填写不含账号密码和片段的公网 HTTPS 地址", 400)
			return
		}
		var secret [32]byte
		rand.Read(secret[:])
		h := store.Webhook{ID: uuid.NewString(), BotID: b.ID, URL: raw, Secret: base64.RawURLEncoding.EncodeToString(secret[:]), Events: input.Events, Enabled: true, CreatedAt: time.Now().Unix()}
		err = repo.CreateWebhook(b.UserID, &h)
		if err == nil {
			h.URL = host
			writeJSON(w, 200, struct {
				store.Webhook
				Secret string `json:"secret"`
			}{h, h.Secret})
			return
		}
	case http.MethodPut:
		var input struct {
			Enabled *bool `json:"enabled"`
		}
		if !decodeWebhook(r, &input) || input.Enabled == nil {
			jsonError(w, "必须明确指定 enabled", 400)
			return
		}
		err = repo.SetWebhookEnabled(b.ID, id, *input.Enabled)
	case http.MethodDelete:
		err = repo.DeleteWebhook(b.ID, id)
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		jsonError(w, "not found", 404)
	case errors.Is(err, store.ErrWebhookLimit):
		jsonError(w, "每个机器人最多添加 10 条订阅", 409)
	case err != nil:
		jsonError(w, "Webhook 操作失败，请稍后重试", 500)
	default:
		jsonOK(w)
	}
}
