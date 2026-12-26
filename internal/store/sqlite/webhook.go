package sqlite

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/openilink/openilink-hub/internal/store"
)

var _ store.WebhookStore = (*DB)(nil)

// Captured computer-control conversations are private to their operator.
// Read the selection inside the same transaction that accepts the message.
func capturedControlChat(tx *sql.Tx, botID, senderID string) (bool, error) {
	var captured bool
	// A malformed control state must neither expose a conversation nor make
	// SQLite abort the inbound message transaction on an invalid JSON path.
	err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM ai_control_state s WHERE CASE
        WHEN NOT json_valid(s.payload) THEN 1
        WHEN json_type(s.payload) != 'object' OR json_type(s.payload,'$.chat_modes') != 'object' THEN 1
        ELSE EXISTS (SELECT 1 FROM json_each(s.payload,'$.chat_modes') m WHERE CASE
            WHEN m.type != 'object' THEN 1
            WHEN json_type(m.value,'$.bot_id') IS NOT 'text' OR json_type(m.value,'$.sender_id') IS NOT 'text' THEN 1
            WHEN m.value->>'bot_id'='' OR m.value->>'sender_id'='' THEN 1
            ELSE m.value->>'bot_id'=? AND m.value->>'sender_id'=? END)
        END)`, botID, senderID).Scan(&captured)
	return captured, err
}

// Capture a private, newly inserted message only. This allowlist intentionally
// excludes raw provider envelopes, context, CDN URLs, keys, and quoted items.
func enqueueInboundWebhook(tx *sql.Tx, id int64, m *store.Message) error {
	if m.Direction != "inbound" || m.GroupID != "" || m.FromUserID == "" {
		return nil
	}
	var subscribed bool
	err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM bot_webhooks h WHERE h.bot_id=? AND h.enabled=1
        AND EXISTS (SELECT 1 FROM json_each(h.events) WHERE value='message.received'))`, m.BotID).Scan(&subscribed)
	if err != nil || !subscribed {
		return err
	}
	captured, err := capturedControlChat(tx, m.BotID, m.FromUserID)
	if err != nil || captured {
		return err
	}

	var input []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		FileName string `json:"file_name"`
		Media    struct {
			FileSize int64 `json:"file_size"`
		} `json:"media"`
	}
	if json.Unmarshal(m.ItemList, &input) != nil {
		return nil
	}
	type item struct {
		Type     string `json:"type"`
		Text     string `json:"text,omitempty"`
		FileName string `json:"file_name,omitempty"`
		FileSize int64  `json:"file_size,omitempty"`
	}
	items := make([]item, 0, len(input))
	for _, i := range input {
		// The inbound router falls back to the file name for media without text.
		if privateWebhookCommand(i.Text) || privateWebhookCommand(i.FileName) {
			return nil
		}
		switch i.Type {
		case "text", "image", "file", "voice", "video":
			items = append(items, item{i.Type, i.Text, i.FileName, i.Media.FileSize})
		}
	}
	if len(items) == 0 {
		return nil
	}
	msgID := strconv.FormatInt(id, 10)
	data, err := json.Marshal(map[string]any{"message_id": msgID, "sender_id": m.FromUserID, "items": items})
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO webhook_outbox VALUES (?,?,'message.received',?)", m.BotID, "message."+msgID, string(data))
	return err
}

func privateWebhookCommand(value string) bool {
	text := strings.ToLower(strings.TrimSpace(value))
	for _, prefix := range []string{"/redeem", "redeem", "兑换", "卡密", "/webot", "@ai"} {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}

func (db *DB) CreateWebhook(userID string, h *store.Webhook) error {
	events, err := json.Marshal(h.Events)
	if err != nil {
		return err
	}
	res, err := db.Exec(`INSERT INTO bot_webhooks(id,bot_id,user_id,url,secret,events,created_at)
        SELECT ?,?,?,?,?,?,? WHERE (SELECT COUNT(*) FROM bot_webhooks WHERE bot_id=?)<10`,
		h.ID, h.BotID, userID, h.URL, h.Secret, string(events), h.CreatedAt, h.BotID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return store.ErrWebhookLimit
	}
	return err
}

func (db *DB) ListWebhooks(botID string) ([]store.Webhook, error) {
	rows, err := db.Query(`SELECT id,bot_id,url,events,enabled,created_at FROM bot_webhooks WHERE bot_id=? ORDER BY created_at DESC,rowid DESC`, botID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []store.Webhook{}
	for rows.Next() {
		var h store.Webhook
		var events string
		if err := rows.Scan(&h.ID, &h.BotID, &h.URL, &events, &h.Enabled, &h.CreatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(events), &h.Events); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func webhookChanged(r sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err == nil && n == 0 {
		return sql.ErrNoRows
	}
	return err
}

func (db *DB) DeleteWebhook(botID, id string) error {
	return webhookChanged(db.Exec("DELETE FROM bot_webhooks WHERE id=? AND bot_id=?", id, botID))
}

func (db *DB) SetWebhookEnabled(botID, id string, enabled bool) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	err = webhookChanged(tx.Exec("UPDATE bot_webhooks SET enabled=? WHERE id=? AND bot_id=?", enabled, id, botID))
	if err != nil {
		return err
	}
	if !enabled {
		_, err = tx.Exec(`UPDATE webhook_deliveries SET status='cancelled',data='',next_attempt_at=0,updated_at=?
            WHERE hook_id=? AND status IN ('pending','sending')`, db.now(), id)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (db *DB) WebhookDeliveries(botID, id string) ([]store.WebhookDelivery, error) {
	var exists bool
	if err := db.QueryRow("SELECT 1 FROM bot_webhooks WHERE bot_id=? AND id=?", botID, id).Scan(&exists); err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT id,event_id,event,status,attempts,http_status,created_at,updated_at,
        CASE WHEN status='pending' THEN next_attempt_at ELSE 0 END
        FROM webhook_deliveries WHERE hook_id=? ORDER BY created_at DESC,rowid DESC LIMIT 50`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []store.WebhookDelivery{}
	for rows.Next() {
		var d store.WebhookDelivery
		if err := rows.Scan(&d.ID, &d.EventID, &d.Event, &d.Status, &d.Attempts, &d.HTTPStatus, &d.CreatedAt, &d.UpdatedAt, &d.NextAttemptAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// An atomic lease and attempt number fence competing processes and stale
// completions. A crash consumes an attempt, just like a network timeout.
func (db *DB) ClaimWebhook(now int64) (*store.WebhookDelivery, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var id string
	err = tx.QueryRow(`UPDATE webhook_deliveries SET status='sending',attempts=attempts+1,updated_at=?,next_attempt_at=?
        WHERE id=(SELECT d.id FROM webhook_deliveries d
        JOIN bot_webhooks h ON h.id=d.hook_id
        JOIN users u ON u.id=h.user_id
        WHERE d.status IN ('pending','sending') AND d.next_attempt_at<=?
          AND d.attempts<3 AND d.created_at>? AND h.enabled=1 AND u.status='active'
        ORDER BY d.next_attempt_at,d.rowid LIMIT 1) RETURNING id`, now, now+30, now, now-86400).Scan(&id)
	if err != nil {
		return nil, err
	}
	var d store.WebhookDelivery
	var data string
	err = tx.QueryRow(`SELECT d.id,d.event_id,d.event,d.attempts,d.created_at,d.data,h.bot_id,h.url,h.secret
        FROM webhook_deliveries d JOIN bot_webhooks h ON h.id=d.hook_id WHERE d.id=?`, id).
		Scan(&d.ID, &d.EventID, &d.Event, &d.Attempts, &d.CreatedAt, &data, &d.BotID, &d.URL, &d.Secret)
	if err != nil {
		return nil, err
	}
	d.Data = json.RawMessage(data)
	return &d, tx.Commit()
}

func (db *DB) FinishWebhook(d *store.WebhookDelivery, now int64, code int) error {
	status, next := "failed", int64(0)
	switch {
	case code >= 200 && code < 300:
		status = "delivered"
	case d.Attempts < 3 && now < d.CreatedAt+86400 && (code == 0 || code == 408 || code == 429 || code >= 500):
		status = "pending"
		next = now + 10
		if d.Attempts > 1 {
			next = now + 60
		}
	}
	_, err := db.Exec(`UPDATE webhook_deliveries SET status=?,http_status=?,updated_at=?,next_attempt_at=?,
        data=CASE WHEN ?='pending' THEN data ELSE '' END
        WHERE id=? AND status='sending' AND attempts=?`, status, code, now, next, status, d.ID, d.Attempts)
	return err
}

func (db *DB) CleanupWebhooks(now int64) error {
	_, err := db.Exec(`UPDATE webhook_deliveries SET status='failed',data='',next_attempt_at=0,updated_at=?
        WHERE status IN ('pending','sending') AND (created_at<=? OR (attempts>=3 AND next_attempt_at<=?))`, now, now-86400, now)
	if err != nil {
		return fmt.Errorf("expire webhooks: %w", err)
	}
	_, err = db.Exec("DELETE FROM webhook_deliveries WHERE status NOT IN ('pending','sending') AND updated_at<?", now-7*86400)
	return err
}
