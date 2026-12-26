package sqlite

import (
	"database/sql"

	"github.com/openilink/openilink-hub/internal/store"
)

var _ store.SendTokenStore = (*DB)(nil)

const sendTokenSelect = "SELECT bot_id, user_id, token_hash, suffix, created_at FROM bot_send_tokens"

func scanSendToken(row *sql.Row) (*store.SendToken, error) {
	var t store.SendToken
	if err := row.Scan(&t.BotID, &t.UserID, &t.Hash, &t.Suffix, &t.CreatedAt); err != nil {
		return nil, err
	}
	return &t, nil
}

func (db *DB) GetSendToken(botID string) (*store.SendToken, error) {
	return scanSendToken(db.QueryRow(sendTokenSelect+" WHERE bot_id = ?", botID))
}

func (db *DB) FindSendToken(hash string) (*store.SendToken, error) {
	return scanSendToken(db.QueryRow(sendTokenSelect+" WHERE token_hash = ?", hash))
}

// Only queued jobs can be cancelled here. Workers recheck the token before
// sending, and an in-flight delivery must keep its actual outcome.
func (db *DB) cancelQueuedHTTPJobs(tx *sql.Tx, botID, replacementHash string) error {
	_, err := tx.Exec(`UPDATE send_jobs SET status='failed', http_status=403,
		response='{"ok":false,"error":"send token revoked"}', payload='{}', updated_at=?
		WHERE bot_id=? AND status='queued' AND installation_id=(
			SELECT ? || token_hash FROM bot_send_tokens WHERE bot_id=? AND token_hash<>?
		)`, db.now(), botID, store.HTTPSendScopePrefix, botID, replacementHash)
	return err
}

func (db *DB) PutSendToken(t *store.SendToken, replace bool) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	query := `INSERT INTO bot_send_tokens (bot_id, user_id, token_hash, suffix, created_at)
		VALUES (?, ?, ?, ?, ?) ON CONFLICT(bot_id) `
	if replace {
		if err := db.cancelQueuedHTTPJobs(tx, t.BotID, t.Hash); err != nil {
			return err
		}
		query += `DO UPDATE SET user_id = excluded.user_id, token_hash = excluded.token_hash,
			suffix = excluded.suffix, created_at = excluded.created_at`
	} else {
		query += "DO NOTHING"
	}
	result, err := tx.Exec(query, t.BotID, t.UserID, t.Hash, t.Suffix, t.CreatedAt)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return store.ErrSendTokenExists
	}
	return tx.Commit()
}

func (db *DB) DeleteSendToken(botID string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := db.cancelQueuedHTTPJobs(tx, botID, ""); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM bot_send_tokens WHERE bot_id = ?", botID); err != nil {
		return err
	}
	return tx.Commit()
}
