package sqlite

import (
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/openilink/openilink-hub/internal/store"
)

var _ store.RuleStore = (*DB)(nil)

const ruleColumns = `id,user_id,bot_id,enabled,revision,created_at,updated_at,config,secret<>''`

func scanRule(row interface{ Scan(...any) error }, withSecret bool) (*store.Rule, error) {
	var r store.Rule
	var config string
	cols := []any{&r.ID, &r.UserID, &r.BotID, &r.Enabled, &r.Revision, &r.CreatedAt, &r.UpdatedAt, &config, &r.HasSecret}
	if withSecret {
		cols = append(cols, &r.Secret)
	}
	if err := row.Scan(cols...); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(config), &r.RuleConfig); err != nil {
		return nil, err
	}
	return &r, nil
}

func (db *DB) ListRules(userID, botID string) ([]store.Rule, error) {
	rows, err := db.Query(`SELECT `+ruleColumns+` FROM automation_rules WHERE user_id=? AND bot_id=?
        ORDER BY json_extract(config,'$.priority'),created_at,id`, userID, botID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []store.Rule{}
	for rows.Next() {
		r, err := scanRule(rows, false)
		if err != nil {
			return nil, err
		}
		items = append(items, *r)
	}
	return items, rows.Err()
}

func (db *DB) GetRule(userID, botID, id string) (*store.Rule, error) {
	return scanRule(db.QueryRow(`SELECT `+ruleColumns+`,secret FROM automation_rules
        WHERE user_id=? AND bot_id=? AND id=?`, userID, botID, id), true)
}

func (db *DB) CreateRule(r *store.Rule) error {
	config, err := json.Marshal(r.RuleConfig)
	if err != nil {
		return err
	}
	if r.CreatedAt == 0 {
		r.CreatedAt = db.now()
	}
	r.UpdatedAt = r.CreatedAt
	r.Revision = 1
	r.HasSecret = r.Secret != ""
	return checkRuleWrite(db.Exec(`INSERT INTO automation_rules(id,user_id,bot_id,config,secret,enabled,created_at,updated_at)
        SELECT ?,?,?,?,?,?,?,? WHERE EXISTS (SELECT 1 FROM users WHERE id=? AND status='active')`,
		r.ID, r.UserID, r.BotID, string(config), r.Secret, r.Enabled, r.CreatedAt, r.UpdatedAt, r.UserID))
}

func checkRuleWrite(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return store.ErrRuleConflict
	}
	return err
}

// A change cancels work which has not crossed the queue's final send boundary.
// Any in-flight send must retain its actual delivery outcome.
func cancelRuleRuns(tx *sql.Tx, userID, botID, id string, now int64) error {
	_, err := tx.Exec(`UPDATE automation_rule_runs SET status='cancelled',sender='',content='',binding='',
            detail='规则已修改、停用或删除',updated_at=?
        WHERE user_id=? AND bot_id=? AND rule_id=? AND status IN ('pending','running','ready','queued','preparing')`,
		now, userID, botID, id)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE send_jobs SET status='failed',http_status=409,owner='',lease_until=0,
            payload='{}',response='{"ok":false,"error":"自动化规则已修改、停用或删除"}',updated_at=?
        WHERE bot_id=? AND status IN ('queued','preparing') AND id IN (
            SELECT job_id FROM automation_rule_runs WHERE user_id=? AND bot_id=? AND rule_id=?
            AND status='cancelled' AND job_id<>'')`, now, botID, userID, botID, id)
	return err
}

func (db *DB) UpdateRule(r *store.Rule) error {
	config, err := json.Marshal(r.RuleConfig)
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := db.now()
	if err = checkRuleWrite(tx.Exec(`UPDATE automation_rules SET config=?,secret=?,enabled=?,revision=revision+1,updated_at=?
        WHERE id=? AND user_id=? AND bot_id=? AND revision=?
          AND EXISTS (SELECT 1 FROM users WHERE id=? AND status='active')`,
		string(config), r.Secret, r.Enabled, now, r.ID, r.UserID, r.BotID, r.Revision, r.UserID)); err != nil {
		return err
	}
	if err = cancelRuleRuns(tx, r.UserID, r.BotID, r.ID, now); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	r.Revision++
	r.UpdatedAt = now
	r.HasSecret = r.Secret != ""
	return nil
}

func (db *DB) DeleteRule(userID, botID, id string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = cancelRuleRuns(tx, userID, botID, id, db.now()); err != nil {
		return err
	}
	if err = checkRuleWrite(tx.Exec("DELETE FROM automation_rules WHERE user_id=? AND bot_id=? AND id=?", userID, botID, id)); err != nil {
		if errors.Is(err, store.ErrRuleConflict) {
			return sql.ErrNoRows
		}
		return err
	}
	return tx.Commit()
}

func (db *DB) ListRuleRuns(userID, botID, id string) ([]store.RuleRun, error) {
	var exists bool
	if err := db.QueryRow("SELECT 1 FROM automation_rules WHERE user_id=? AND bot_id=? AND id=?", userID, botID, id).Scan(&exists); err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT id,rule_id,revision,status,branch,target,http_status,detail,job_id,created_at,updated_at
        FROM automation_rule_runs WHERE user_id=? AND bot_id=? AND rule_id=? ORDER BY created_at DESC,rowid DESC LIMIT 50`, userID, botID, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []store.RuleRun{}
	for rows.Next() {
		var r store.RuleRun
		if err := rows.Scan(&r.ID, &r.RuleID, &r.Revision, &r.Status, &r.Branch, &r.Target, &r.HTTPStatus, &r.Detail, &r.JobID, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (db *DB) HasRuleRun(botID string, messageID int64) (bool, error) {
	var found bool
	err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM automation_rule_runs WHERE bot_id=? AND message_id=?)", botID, messageID).Scan(&found)
	return found, err
}

func (db *DB) EnqueueRuleRun(r *store.RuleRun) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	captured, err := capturedControlChat(tx, r.BotID, r.Sender)
	if err != nil {
		return err
	}
	if captured {
		return store.ErrRuleConflict
	}
	if r.CreatedAt == 0 {
		r.CreatedAt = db.now()
	}
	res, err := tx.Exec(`INSERT INTO automation_rule_runs
        (id,rule_id,user_id,bot_id,revision,message_id,sender,content,binding,created_at,updated_at)
        SELECT ?,r.id,r.user_id,r.bot_id,r.revision,?,?,?,?,?,? FROM automation_rules r
        JOIN users u ON u.id=r.user_id WHERE r.id=? AND r.user_id=? AND r.bot_id=? AND r.revision=? AND r.enabled=1
        AND u.status='active' ON CONFLICT(bot_id,message_id) DO NOTHING`,
		r.ID, r.MessageID, r.Sender, r.Text, r.Binding, r.CreatedAt, r.CreatedAt, r.RuleID, r.UserID, r.BotID, r.Revision)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		var duplicate bool
		err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM automation_rule_runs WHERE bot_id=? AND message_id=? AND user_id=?)", r.BotID, r.MessageID, r.UserID).Scan(&duplicate)
		if err != nil {
			return err
		}
		if !duplicate {
			return store.ErrRuleConflict
		}
		return nil
	}
	return tx.Commit()
}

// Claim only pending rows. A worker that disappears after the call may already
// have caused an external side effect, so it is never retried automatically.
func (db *DB) ClaimRuleRun(now int64) (*store.RuleRun, error) {
	var r store.RuleRun
	err := db.QueryRow(`UPDATE automation_rule_runs SET status='running',updated_at=?
        WHERE id=(SELECT id FROM active_automation_runs WHERE status='pending' AND created_at>? ORDER BY created_at,id LIMIT 1)
        RETURNING id,rule_id,user_id,bot_id,revision,message_id,sender,content,binding,status,created_at,updated_at`,
		now, now-900).Scan(&r.ID, &r.RuleID, &r.UserID, &r.BotID, &r.Revision, &r.MessageID, &r.Sender, &r.Text, &r.Binding, &r.Status, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (db *DB) FinishRuleRun(r *store.RuleRun) error {
	switch r.Status {
	case "failed", "skipped", "cancelled", "ready", "unknown":
	default:
		return store.ErrRuleConflict
	}
	return checkRuleWrite(db.Exec(`UPDATE automation_rule_runs SET sender='',content='',
        binding=CASE WHEN ?='ready' THEN binding ELSE '' END,
        status=?,branch=?,target=?,http_status=?,detail=?,updated_at=?
        WHERE id=? AND rule_id=? AND user_id=? AND bot_id=? AND revision=?
        AND (status='running' OR (status='ready' AND ?='failed'))`,
		r.Status, r.Status, r.Branch, r.Target, r.HTTPStatus, r.Detail, db.now(),
		r.ID, r.RuleID, r.UserID, r.BotID, r.Revision, r.Status))
}

func (db *DB) CleanupRuleRuns(now int64) error {
	_, err := db.Exec(`UPDATE automation_rule_runs SET status='cancelled',content='',sender='',binding='',
        updated_at=?,detail='已过期或账号、绑定、规则已变化'
        WHERE status='pending' AND (created_at<=? OR NOT EXISTS (
            SELECT 1 FROM active_automation_runs a WHERE a.id=automation_rule_runs.id))`, now, now-900)
	if err != nil {
		return err
	}
	_, err = db.Exec(`UPDATE automation_rule_runs SET status='unknown',content='',sender='',binding='',
        updated_at=?,detail='执行中断，请先核对接口记录'
        WHERE status IN ('running','ready') AND updated_at<=?`, now, now-120)
	if err != nil {
		return err
	}
	_, err = db.Exec(`DELETE FROM automation_rule_runs WHERE status IN ('failed','skipped','accepted','cancelled','unknown')
        AND updated_at<?`, now-7*86400)
	return err
}
