package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/openilink/openilink-hub/internal/auth"
	"github.com/openilink/openilink-hub/internal/store"
)

type sendJobCursor struct {
	Time int64  `json:"time"`
	ID   string `json:"id"`
}

func (s *Server) handleListSendJobs(w http.ResponseWriter, r *http.Request) {
	b, err := s.Store.GetBot(r.PathValue("id"))
	if err != nil || b.UserID != auth.UserIDFromContext(r.Context()) {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	repo, ok := s.Store.(store.SendJobStore)
	if !ok {
		jsonError(w, "durable send tasks unavailable", http.StatusNotImplemented)
		return
	}
	status := r.URL.Query().Get("status")
	switch status {
	case "", "queued", "preparing", "sending", "accepted", "failed", "unknown":
	default:
		jsonError(w, "invalid task status", http.StatusBadRequest)
		return
	}
	limit := 25
	if raw := r.URL.Query().Get("limit"); raw != "" {
		limit, err = strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > 100 {
			jsonError(w, "limit must be between 1 and 100", http.StatusBadRequest)
			return
		}
	}
	var cursor sendJobCursor
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		if len(raw) > 512 {
			jsonError(w, "invalid cursor", http.StatusBadRequest)
			return
		}
		data, err := base64.RawURLEncoding.DecodeString(raw)
		if err != nil || json.Unmarshal(data, &cursor) != nil || cursor.Time <= 0 || cursor.ID == "" || len(cursor.ID) > 128 {
			jsonError(w, "invalid cursor", http.StatusBadRequest)
			return
		}
	}
	jobs, err := repo.ListSendJobs(b.ID, status, cursor.Time, cursor.ID, limit+1)
	if err != nil {
		jsonError(w, "cannot load send tasks", http.StatusInternalServerError)
		return
	}
	next := ""
	if len(jobs) > limit {
		jobs = jobs[:limit]
		last := jobs[len(jobs)-1]
		data, _ := json.Marshal(sendJobCursor{Time: last.CreatedAt, ID: last.ID})
		next = base64.RawURLEncoding.EncodeToString(data)
	}
	// Explicit DTO: queue payloads, key hashes, lease owners, and secrets never leave SQL.
	items := make([]map[string]any, 0, len(jobs))
	for _, j := range jobs {
		items = append(items, map[string]any{"id": j.ID, "bot_id": j.BotID, "status": j.Status, "attempts": j.Attempts, "http_status": j.HTTPStatus, "result": j.Response, "created_at": j.CreatedAt, "updated_at": j.UpdatedAt, "available_at": j.AvailableAt, "expires_at": j.ExpiresAt})
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"items": items, "next_cursor": next})
}
