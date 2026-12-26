package sqlite

import (
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/openilink/openilink-hub/internal/store"
)

func (db *DB) HasWorkflowMessage(botID string, messageID int64) (bool, error) {
	var found bool
	err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM workflow_runs
        WHERE bot_id=? AND message_id=? AND message_id>0)`, botID, messageID).Scan(&found)
	return found, err
}

// Validate both the published trigger and the caller's authority inside the
// admission transaction. A webhook token rotation invalidates pending requests
// authenticated with the old key, without mutating an already accepted run.
func admitWorkflowRun(tx *sql.Tx, r *store.WorkflowRun, advanceOnly bool) error {
	var active bool
	err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM workflows w
        JOIN users u ON w.user_id=u.id
        JOIN bots b ON b.id=w.bot_id AND b.user_id=w.user_id
        JOIN workflow_versions v ON v.workflow_id=w.id AND v.version=w.version
        WHERE w.id=? AND w.user_id=? AND w.bot_id=? AND w.version=?
        AND w.enabled=1 AND u.status='active'
        AND EXISTS (SELECT 1 FROM json_each(v.graph,'$.nodes') n WHERE n.value->>'type'=?)
        AND (?<>'webhook' OR (w.token_hash<>'' AND w.token_hash=?))
        AND (? OR b.provider<>'ilink' OR CASE WHEN json_valid(b.credentials)
            THEN coalesce(json_extract(b.credentials,'$.ilink_user_id'),'')=? ELSE 0 END))`,
		r.WorkflowID, r.UserID, r.BotID, r.Version, r.Trigger, r.Trigger, r.TokenHash, advanceOnly, r.Binding).Scan(&active)
	if err != nil {
		return err
	}
	if !active {
		return store.ErrWorkflowConflict
	}
	if r.Trigger == "message" {
		captured, err := capturedControlChat(tx, r.BotID, r.Sender)
		if err != nil {
			return err
		}
		if captured {
			return store.ErrWorkflowConflict
		}
	}
	return nil
}

func (db *DB) EnqueueWorkflowRun(r *store.WorkflowRun, scheduledAt, nextRunAt int64) (string, bool, error) {
	advanceOnly := r.ID == "" && scheduledAt > 0
	if (r.Trigger == "schedule") != (scheduledAt > 0) || (scheduledAt > 0 && nextRunAt <= scheduledAt) ||
		!advanceOnly && (r.EventKey == "" || r.ID == "") ||
		(r.Trigger == "message") != (r.MessageID > 0) ||
		(r.Trigger == "message" && r.Sender == "") {
		return "", false, store.ErrWorkflowConflict
	}
	tx, err := db.Begin()
	if err != nil {
		return "", false, err
	}
	defer tx.Rollback()
	if err := admitWorkflowRun(tx, r, advanceOnly); err != nil {
		return "", false, err
	}
	if !advanceOnly {
		var id string
		err := tx.QueryRow(`SELECT id FROM workflow_runs WHERE user_id=? AND bot_id=?
            AND (event_key=? OR (message_id>0 AND message_id=?)) LIMIT 1`,
			r.UserID, r.BotID, r.EventKey, r.MessageID).Scan(&id)
		if err == nil {
			return id, false, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return "", false, err
		}
		// Duplicate deliveries can still obtain their receipt when backlogged.
		var count int
		if err := tx.QueryRow(`SELECT count(*) FROM workflow_runs WHERE bot_id=?
			AND status IN ('pending','running')`, r.BotID).Scan(&count); err != nil {
			return "", false, err
		}
		if count >= 128 {
			return "", false, store.ErrWorkflowQueueFull
		}
	}
	now := db.now()
	if scheduledAt > 0 {
		// Claiming an occurrence and enqueuing its run are atomic. Advancing
		// the clock must not invalidate the editor's unrelated draft revision.
		if err := workflowWrite(tx.Exec(`UPDATE workflows SET next_run_at=?
            WHERE id=? AND user_id=? AND bot_id=? AND enabled=1 AND version=? AND next_run_at=? AND next_run_at<=?`,
			nextRunAt, r.WorkflowID, r.UserID, r.BotID, r.Version, scheduledAt, now)); err != nil {
			return "", false, err
		}
		if advanceOnly {
			return "", false, tx.Commit()
		}
		r.CreatedAt = scheduledAt
	}
	if r.CreatedAt == 0 {
		r.CreatedAt = now
	}
	if err := workflowWrite(tx.Exec(`INSERT INTO workflow_runs(id,user_id,bot_id,workflow_id,version,
        source,event_key,message_id,sender,binding,content,payload,created_at,updated_at)
        VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.ID, r.UserID, r.BotID, r.WorkflowID, r.Version, r.Trigger, r.EventKey, r.MessageID,
		r.Sender, r.Binding, r.Text, r.Payload, r.CreatedAt, now)); err != nil {
		return "", false, err
	}
	if err := tx.Commit(); err != nil {
		return "", false, err
	}
	r.Status, r.UpdatedAt = "pending", now
	return r.ID, true, nil
}

// A worker may already have called a remote service before termination. Only
// pending rows are ever claimable; abandoned executions become unknown.
func (db *DB) ClaimWorkflowRun(now int64) (*store.WorkflowRun, error) {
	var r store.WorkflowRun
	err := db.QueryRow(`UPDATE workflow_runs SET status='running',updated_at=?
        WHERE id=(SELECT a.id FROM active_workflow_runs a WHERE a.status='pending'
            AND a.created_at>? AND (SELECT count(*) FROM workflow_runs r
                WHERE r.bot_id=a.bot_id AND r.status='running')<2
            ORDER BY a.created_at,a.id LIMIT 1)
        RETURNING id,user_id,bot_id,workflow_id,version,source,event_key,message_id,sender,binding,content,payload,status,created_at,updated_at`,
		now, now-900).Scan(&r.ID, &r.UserID, &r.BotID, &r.WorkflowID, &r.Version, &r.Trigger, &r.EventKey, &r.MessageID,
		&r.Sender, &r.Binding, &r.Text, &r.Payload, &r.Status, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (db *DB) SaveWorkflowRun(r *store.WorkflowRun) error {
	switch r.Status {
	case "running", "succeeded", "failed", "unknown", "cancelled":
	default:
		return store.ErrWorkflowConflict
	}
	steps := append([]store.WorkflowStep{}, r.Steps...)
	for i := range steps {
		// Rendered messages belong only to a simulated preview or send queue.
		steps[i].Content = ""
	}
	trace, err := json.Marshal(steps)
	if err != nil {
		return err
	}
	now := db.now()
	running := r.Status == "running"
	err = workflowWrite(db.Exec(`UPDATE workflow_runs SET status=?,detail=?,steps=?,updated_at=?,
        sender=CASE WHEN ? THEN sender ELSE '' END,
        content=CASE WHEN ? THEN content ELSE '' END,
        payload=CASE WHEN ? THEN payload ELSE '' END,
        binding=CASE WHEN ? OR EXISTS (SELECT 1 FROM workflow_deliveries
            WHERE run_id=workflow_runs.id AND status IN ('queued','preparing','sending')) THEN binding ELSE '' END
        WHERE id=? AND user_id=? AND bot_id=? AND workflow_id=? AND version=? AND status='running'`,
		r.Status, r.Detail, string(trace), now, running, running, running, running, r.ID, r.UserID, r.BotID, r.WorkflowID, r.Version))
	if err == nil {
		r.UpdatedAt = now
	}
	return err
}

// Read the trace and current send outcomes in a single snapshot. No raw
// trigger payload, provider response, webhook hash or sender leaves this query.
const workflowRunSelect = `SELECT r.id,r.user_id,r.bot_id,coalesce(r.workflow_id,''),r.version,r.source,
    r.message_id,r.status,r.detail,r.steps,r.created_at,r.updated_at,
    (SELECT json_group_array(json_object('node_id',d.node_id,'type',d.action,'job_id',d.job_id,'status',d.status))
        FROM workflow_deliveries d WHERE d.run_id=r.id)
    FROM workflow_runs r WHERE r.user_id=? AND r.bot_id=?`

func scanWorkflowRun(row interface{ Scan(...any) error }) (*store.WorkflowRun, error) {
	var r store.WorkflowRun
	var trace, jobStates string
	if err := row.Scan(&r.ID, &r.UserID, &r.BotID, &r.WorkflowID, &r.Version, &r.Trigger,
		&r.MessageID, &r.Status, &r.Detail, &trace, &r.CreatedAt, &r.UpdatedAt, &jobStates); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(trace), &r.Steps); err != nil {
		return nil, err
	}
	var deliveries []store.WorkflowStep
	if err := json.Unmarshal([]byte(jobStates), &deliveries); err != nil {
		return nil, err
	}
	for _, delivery := range deliveries {
		found := false
		for i := range r.Steps {
			if r.Steps[i].NodeID == delivery.NodeID {
				r.Steps[i].JobID = delivery.JobID
				r.Steps[i].Status = delivery.Status
				found = true
				break
			}
		}
		if !found {
			// Recovery may observe a reservation committed just before a crash.
			delivery.Label = "发送任务"
			r.Steps = append(r.Steps, delivery)
		}
	}
	return &r, nil
}

func (db *DB) GetWorkflowRun(userID, botID, id string) (*store.WorkflowRun, error) {
	return scanWorkflowRun(db.QueryRow(workflowRunSelect+" AND r.id=?", userID, botID, id))
}

func (db *DB) ListWorkflowRuns(userID, botID, workflowID string) ([]store.WorkflowRun, error) {
	q := workflowRunSelect
	args := []any{userID, botID}
	if workflowID != "" {
		q += " AND r.workflow_id=?"
		args = append(args, workflowID)
	}
	rows, err := db.Query(q+" ORDER BY r.created_at DESC,r.rowid DESC LIMIT 50", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []store.WorkflowRun{}
	for rows.Next() {
		r, err := scanWorkflowRun(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, *r)
	}
	return items, rows.Err()
}

func (db *DB) CleanupWorkflowRuns(now int64) error {
	if _, err := db.Exec(`UPDATE workflow_runs SET status='cancelled',detail='已过期或账号、绑定、工作流已变化',
        sender='',binding='',content='',payload='',updated_at=?
        WHERE status='pending' AND (created_at<=? OR NOT EXISTS(
            SELECT 1 FROM active_workflow_runs a WHERE a.id=workflow_runs.id))`, now, now-900); err != nil {
		return err
	}
	if _, err := db.Exec(`UPDATE workflow_runs SET status='unknown',detail='执行中断，请先核对业务服务和发送记录',
        sender='',binding='',content='',payload='',updated_at=?
        WHERE status='running' AND updated_at<=?`, now, now-360); err != nil {
		return err
	}
	_, err := db.Exec(`DELETE FROM workflow_runs WHERE status IN ('succeeded','failed','unknown','cancelled')
        AND updated_at<?`, now-7*86400)
	return err
}
