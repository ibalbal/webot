// Package sendjobsql implements the durable outbox for both SQL backends.
package sendjobsql

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/openilink/openilink-hub/internal/store"
)

type Repository struct {
	db       *sql.DB
	postgres bool
}

func New(db *sql.DB, postgres bool) *Repository { return &Repository{db, postgres} }

func (s *Repository) query(q string) string {
	if !s.postgres {
		return q
	}
	return rebind(q)
}

func rebind(q string) string {
	var b strings.Builder
	n := 0
	for _, c := range q {
		if c == '?' {
			n++
			fmt.Fprintf(&b, "$%d", n)
		} else {
			b.WriteRune(c)
		}
	}
	return b.String()
}

const columns = `id, installation_id, bot_id, key_hash, fingerprint, payload,
 status, owner, attempts, http_status, response, created_at, available_at, expires_at, lease_until, updated_at`

func scan(row interface{ Scan(...any) error }) (*store.SendJob, error) {
	j := &store.SendJob{}
	var payload, response string
	err := row.Scan(&j.ID, &j.InstallationID, &j.BotID, &j.KeyHash, &j.Fingerprint, &payload,
		&j.Status, &j.Owner, &j.Attempts, &j.HTTPStatus, &response, &j.CreatedAt, &j.AvailableAt, &j.ExpiresAt, &j.LeaseUntil, &j.UpdatedAt)
	j.Payload, j.Response = json.RawMessage(payload), json.RawMessage(response)
	return j, err
}

func (s *Repository) lockBot(tx *sql.Tx, botID string) error {
	if !s.postgres {
		return nil
	}
	_, err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtext($1))`, botID)
	return err
}

func (s *Repository) ReserveSendJob(j *store.SendJob) (*store.SendJob, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	if err := s.lockBot(tx, j.BotID); err != nil {
		return nil, false, err
	}
	existing, err := scan(tx.QueryRow(s.query(`SELECT `+columns+` FROM send_jobs WHERE installation_id=? AND key_hash=?`), j.InstallationID, j.KeyHash))
	if err == nil {
		return existing, false, nil
	}
	if err != sql.ErrNoRows {
		return nil, false, err
	}
	var count, size int64
	bytesExpr := "LENGTH(CAST(payload AS BLOB))"
	if s.postgres {
		bytesExpr = "OCTET_LENGTH(payload)"
	}
	err = tx.QueryRow(s.query(`SELECT COUNT(*), COALESCE(SUM(`+bytesExpr+`),0) FROM send_jobs WHERE bot_id=? AND status IN ('queued','preparing','sending')`), j.BotID).Scan(&count, &size)
	if err != nil {
		return nil, false, err
	}
	if count >= 100 || size+int64(len(j.Payload)) > 64<<20 {
		return nil, false, store.ErrSendQueueFull
	}
	result, err := tx.Exec(s.query(`INSERT INTO send_jobs (`+columns+`) VALUES (?,?,?,?,?,?,'queued','',0,0,'{}',?,?,?,0,?) ON CONFLICT(installation_id,key_hash) DO NOTHING`),
		j.ID, j.InstallationID, j.BotID, j.KeyHash, j.Fingerprint, string(j.Payload), j.CreatedAt, j.AvailableAt, j.ExpiresAt, j.CreatedAt)
	if err != nil {
		return nil, false, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return nil, false, err
	}
	if n == 0 {
		existing, err := scan(tx.QueryRow(s.query(`SELECT `+columns+` FROM send_jobs WHERE installation_id=? AND key_hash=?`), j.InstallationID, j.KeyHash))
		return existing, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	j.Status = "queued"
	return j, true, nil
}

func (s *Repository) GetSendJob(id string) (*store.SendJob, error) {
	return scan(s.db.QueryRow(s.query(`SELECT `+columns+` FROM send_jobs WHERE id=?`), id))
}

func (s *Repository) FindSendJob(installationID, keyHash string) (*store.SendJob, error) {
	return scan(s.db.QueryRow(s.query(`SELECT `+columns+` FROM send_jobs WHERE installation_id=? AND key_hash=?`), installationID, keyHash))
}

func (s *Repository) ListSendJobs(botID, status string, beforeTime int64, beforeID string, limit int) ([]store.SendJob, error) {
	if limit <= 0 || limit > 101 {
		limit = 26
	}
	// A dashboard refresh must not load queued base64/media request bodies.
	metadataColumns := strings.Replace(columns, "payload", "'{}' AS payload", 1)
	query := `SELECT ` + metadataColumns + ` FROM send_jobs WHERE bot_id=?`
	args := []any{botID}
	if status != "" {
		query += ` AND status=?`
		args = append(args, status)
	}
	if beforeID != "" {
		query += ` AND (created_at<? OR (created_at=? AND id<?))`
		args = append(args, beforeTime, beforeTime, beforeID)
	}
	query += ` ORDER BY created_at DESC,id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(s.query(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := make([]store.SendJob, 0)
	for rows.Next() {
		j, err := scan(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, *j)
	}
	return jobs, rows.Err()
}

func (s *Repository) DueSendJobs(now int64, limit int) ([]store.SendJob, error) {
	rows, err := s.db.Query(s.query(`SELECT `+columns+` FROM (
	 SELECT `+columns+`, ROW_NUMBER() OVER(PARTITION BY bot_id ORDER BY created_at,id) AS bot_position
	 FROM send_jobs pending WHERE status='queued' AND available_at<=? AND expires_at>?
	 AND NOT EXISTS(SELECT 1 FROM send_jobs active WHERE active.bot_id=pending.bot_id AND active.status IN ('preparing','sending'))
	 ) ready WHERE bot_position=1 ORDER BY created_at,id LIMIT ?`), now, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []store.SendJob
	for rows.Next() {
		j, err := scan(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, *j)
	}
	return jobs, rows.Err()
}

func changed(result sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s *Repository) ClaimSendJob(id, owner string, now, leaseUntil int64) (bool, error) {
	j, err := s.GetSendJob(id)
	if err != nil {
		return false, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if err := s.lockBot(tx, j.BotID); err != nil {
		return false, err
	}
	// One active job per bot across installations and server processes.
	ok, err := changed(tx.Exec(s.query(`UPDATE send_jobs SET status='preparing',owner=?,lease_until=?,updated_at=?,attempts=attempts+1
	 WHERE id=? AND status='queued' AND available_at<=? AND expires_at>?
	 AND NOT EXISTS(SELECT 1 FROM send_jobs active WHERE active.bot_id=? AND active.status IN ('preparing','sending'))`), owner, leaseUntil, now, id, now, now, j.BotID))
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return ok, nil
}

func (s *Repository) MarkSendJobSending(id, owner string, now int64) (bool, error) {
	return changed(s.db.Exec(s.query(`UPDATE send_jobs SET status='sending',updated_at=? WHERE id=? AND owner=? AND status='preparing' AND lease_until>?`), now, id, owner, now))
}

func (s *Repository) TouchSendJob(id, owner string, now, leaseUntil int64) (bool, error) {
	return changed(s.db.Exec(s.query(`UPDATE send_jobs SET lease_until=?,updated_at=? WHERE id=? AND owner=? AND status IN ('preparing','sending') AND lease_until>?`), leaseUntil, now, id, owner, now))
}

func (s *Repository) FinishSendJob(id, owner, status string, code int, response json.RawMessage, availableAt, now int64) (bool, error) {
	if status != "queued" && status != "accepted" && status != "failed" && status != "unknown" {
		return false, fmt.Errorf("invalid send job state")
	}
	if len(response) == 0 {
		response = json.RawMessage(`{}`)
	}
	return changed(s.db.Exec(s.query(`UPDATE send_jobs SET status=?,http_status=?,response=?,available_at=?,updated_at=?,lease_until=0,owner='',
	 payload=CASE WHEN ?='queued' THEN payload ELSE '{}' END WHERE id=? AND owner=? AND status IN ('preparing','sending')`), status, code, string(response), availableAt, now, status, id, owner))
}

func (s *Repository) RecoverSendJobs(now int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// An interrupted send may already have reached WeChat. Never replay it.
	_, err = tx.Exec(s.query(`UPDATE send_jobs SET status='unknown',http_status=502,response='{"ok":false,"status":"unknown","error":"send interrupted; delivery outcome is unknown"}',payload='{}',owner='',lease_until=0,updated_at=? WHERE status='sending' AND lease_until<=?`), now, now)
	if err != nil {
		return err
	}
	_, err = tx.Exec(s.query(`UPDATE send_jobs SET status='queued',owner='',lease_until=0,updated_at=? WHERE status='preparing' AND lease_until<=?`), now, now)
	if err != nil {
		return err
	}
	_, err = tx.Exec(s.query(`UPDATE send_jobs SET status='failed',http_status=410,response='{"ok":false,"status":"failed","error":"queued request expired"}',payload='{}',updated_at=? WHERE status='queued' AND expires_at<=?`), now, now)
	if err != nil {
		return err
	}
	_, err = tx.Exec(s.query(`DELETE FROM send_jobs WHERE status IN ('accepted','failed','unknown') AND updated_at<?`), now-7*86400)
	if err != nil {
		return err
	}
	return tx.Commit()
}
