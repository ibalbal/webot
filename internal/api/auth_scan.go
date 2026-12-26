package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/openilink/openilink-hub/internal/auth"
	"github.com/openilink/openilink-hub/internal/provider"
	ilinkProvider "github.com/openilink/openilink-hub/internal/provider/ilink"
	"github.com/openilink/openilink-hub/internal/store"
)

// --- iLink scan login ---
//
// Allows users to log in (or register) by scanning a WeChat Bot QR code.
// On confirmation the hub finds or creates a user by ilink_user_id, auto-binds
// the bot, and sets a session cookie — all in one step.

func (s *Server) handleScanLoginStart(w http.ResponseWriter, r *http.Request) {
	sessionID, qrURL, err := ilinkProvider.StartBind(r.Context(), "scan-login")
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"session_id": sessionID,
		"qr_url":     qrURL,
	})
}

func (s *Server) handleScanLoginStatus(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("sessionID")

	ilinkProvider.PendingBinds.Lock()
	entry, ok := ilinkProvider.PendingBinds.M[sessionID]
	ilinkProvider.PendingBinds.Unlock()
	if !ok || entry.UserID != "scan-login" {
		jsonError(w, "session not found", http.StatusNotFound)
		return
	}

	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Error("ws upgrade failed", "err", err)
		return
	}
	defer ws.Close()

	// Read pump: detect client disconnect
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	}()

	sendEvent := func(event, data string) {
		var parsed json.RawMessage
		if err := json.Unmarshal([]byte(data), &parsed); err != nil {
			parsed, _ = json.Marshal(data)
		}
		msg := map[string]any{"event": event}
		// Merge parsed data fields into the message
		var fields map[string]any
		if json.Unmarshal(parsed, &fields) == nil {
			for k, v := range fields {
				msg[k] = v
			}
		}
		ws.WriteJSON(msg)
	}

	for {
		select {
		case <-done:
			return
		default:
		}

		result, err := ilinkProvider.PollBind(context.Background(), sessionID)
		if err != nil {
			sendEvent("error", `{"message":"poll failed"}`)
			return
		}

		switch result.Status {
		case "wait":
			sendEvent("status", `{"status":"wait"}`)
		case "scanned":
			sendEvent("status", `{"status":"scanned"}`)
		case "expired":
			j, _ := json.Marshal(map[string]string{"status": "refreshed", "qr_url": result.QRURL})
			sendEvent("status", string(j))
		case "confirmed":
			s.completeScanLogin(result, sendEvent)
			return
		}
	}
}

func (s *Server) completeScanLogin(result *provider.BindPollResult, sendEvent func(string, string)) {
	bot, isNew, err := s.resolveBinding(result.Credentials, "")
	if err != nil {
		j, _ := json.Marshal(map[string]string{"message": err.Error()})
		sendEvent("error", string(j))
		return
	}
	s.BotManager.StartBot(context.Background(), bot)
	token, err := auth.CreateSession(s.Store, bot.UserID)
	if err != nil {
		sendEvent("error", `{"message":"创建登录会话失败"}`)
		return
	}
	j, _ := json.Marshal(map[string]any{"status": "connected", "bot_id": bot.ID, "session_token": token, "is_new": isNew})
	sendEvent("status", string(j))
}

// A blank userID denotes scan login. An authenticated bind must never transfer
// an existing WeChat identity, even when its provider bot ID has changed.
func (s *Server) resolveBinding(raw json.RawMessage, userID string) (*store.Bot, bool, error) {
	var c ilinkProvider.Credentials
	if json.Unmarshal(raw, &c) != nil || c.BotID == "" || c.ILinkUserID == "" {
		return nil, false, errors.New("扫码信息不完整，请重新扫码")
	}
	// Serialize the lookup and creation for concurrent confirmed sessions.
	s.bindMu.Lock()
	defer s.bindMu.Unlock()
	unavailable := errors.New("无法查询微信绑定，请稍后重试")
	mismatch := errors.New("微信与原绑定账号不一致，请核对后重试")
	bot, err := s.Store.FindBotByProviderID("ilink", c.BotID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, false, unavailable
	}
	if bot != nil && extractBotOwnerSenderID(bot) != c.ILinkUserID {
		return nil, false, mismatch
	}
	sibling, err := s.Store.FindBotByCredential("ilink_user_id", c.ILinkUserID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, false, unavailable
	}
	if sibling != nil && (sibling.Provider != "ilink" || (bot != nil && sibling.UserID != bot.UserID)) {
		return nil, false, mismatch
	}
	if bot == nil {
		bot = sibling
	}
	if bot != nil {
		if userID != "" && bot.UserID != userID {
			return nil, false, mismatch
		}
		userID = bot.UserID
	}
	if userID == "" {
		count, err := s.Store.UserCount()
		if err != nil {
			return nil, false, unavailable
		}
		if count > 0 && !s.registrationEnabled() {
			return nil, false, errors.New("当前未开放注册，仅限已有账号扫码登录")
		}
		u, err := s.Store.CreateUser("ilink_"+c.BotID[:min(8, len(c.BotID))], "iLink User")
		if err != nil {
			return nil, false, errors.New("创建账号失败")
		}
		userID = u.ID
	}
	user, err := s.Store.GetUserByID(userID)
	if err != nil || user.Status != store.StatusActive {
		return nil, false, errors.New("账号不可用")
	}
	isNew := bot == nil
	if isNew {
		bot, err = s.Store.CreateBot(userID, "", "ilink", c.BotID, raw)
	} else {
		s.BotManager.StopBot(bot.ID)
		err = s.Store.UpdateBotCredentials(bot.ID, c.BotID, raw)
		bot.Credentials, bot.ProviderID, bot.Status, bot.SyncState = raw, c.BotID, "connected", json.RawMessage(`{}`)
	}
	if err != nil {
		return nil, false, errors.New("保存微信绑定失败")
	}
	return bot, isNew, nil
}
