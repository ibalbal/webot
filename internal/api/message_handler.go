package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/openilink/openilink-hub/internal/auth"
)

func (s *Server) handleRetryMedia(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	userID := auth.UserIDFromContext(r.Context())

	bot, err := s.Store.GetBot(botID)
	if err != nil || bot.UserID != userID {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}

	msgIDStr := r.PathValue("msgId")
	msgID, err := strconv.ParseInt(msgIDStr, 10, 64)
	if err != nil {
		jsonError(w, "invalid message id", http.StatusBadRequest)
		return
	}

	msg, err := s.Store.GetMessage(msgID)
	if err != nil || msg.BotID != botID {
		jsonError(w, "message not found", http.StatusNotFound)
		return
	}

	if err := s.BotManager.RetryMediaDownload(msgID); err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	jsonOK(w)
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromContext(r.Context())
	botID := r.PathValue("id")

	bot, err := s.Store.GetBot(botID)
	if err != nil || bot.UserID != userID {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}

	limit := 30
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}

	var beforeID int64
	if cursor := r.URL.Query().Get("cursor"); cursor != "" {
		if id, err := decodeMsgCursor(cursor); err == nil {
			beforeID = id
		} else {
			jsonError(w, "invalid cursor", http.StatusBadRequest)
			return
		}
	}

	msgs, err := s.Store.ListMessages(botID, limit+1, beforeID)
	if err != nil {
		jsonError(w, "query failed", http.StatusInternalServerError)
		return
	}

	hasMore := len(msgs) > limit
	if hasMore {
		msgs = msgs[:limit]
	}

	var nextCursor string
	if hasMore && len(msgs) > 0 {
		nextCursor = encodeMsgCursor(msgs[len(msgs)-1].ID)
	}

	status := bot.Status
	if s.BotManager != nil {
		if inst, ok := s.BotManager.GetInstance(botID); ok {
			status = inst.Status()
		}
	}
	canSend, sendReason := s.checkSendability(botID, status)

	// Only expose fields used by message history. The raw update may include
	// other conversations and provider secrets, even on a single message.
	for i := range msgs {
		msgs[i].ContextToken, msgs[i].Raw, msgs[i].MediaKeys = "", nil, nil
		var items []struct {
			Type     string `json:"type"`
			Text     string `json:"text,omitempty"`
			FileName string `json:"file_name,omitempty"`
		}
		if err := json.Unmarshal(msgs[i].ItemList, &items); err != nil {
			items = nil
		}
		msgs[i].ItemList, _ = json.Marshal(items)
	}
	resp := map[string]any{
		"messages":    msgs,
		"next_cursor": nextCursor,
		"has_more":    hasMore,
		"can_send":    canSend,
	}
	if sendReason != "" {
		resp["send_disabled_reason"] = sendReason
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func encodeMsgCursor(id int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("v1:%d", id)))
}

func decodeMsgCursor(cursor string) (int64, error) {
	data, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, err
	}
	var id int64
	_, err = fmt.Sscanf(string(data), "v1:%d", &id)
	return id, err
}
