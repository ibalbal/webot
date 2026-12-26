package sqlite

import (
	"database/sql"
	"encoding/json"

	"github.com/openilink/openilink-hub/internal/store"
)

var _ store.WorkflowStore = (*DB)(nil)

const workflowColumns = `w.id,w.user_id,w.bot_id,w.revision,w.version,w.enabled,w.draft,
    coalesce(v.graph,'null'),w.token_hash<>'',w.next_run_at,w.created_at,w.updated_at`

const workflowTables = ` FROM workflows w LEFT JOIN workflow_versions v
    ON v.workflow_id=w.id AND v.version=w.version `

func scanWorkflow(row interface{ Scan(...any) error }, private bool) (*store.Workflow, error) {
	var w store.Workflow
	var draft, graph, secrets, live string
	fields := []any{&w.ID, &w.UserID, &w.BotID, &w.Revision, &w.Version, &w.Enabled,
		&draft, &graph, &w.HasToken, &w.NextRunAt, &w.CreatedAt, &w.UpdatedAt}
	if private {
		fields = append(fields, &secrets, &live, &w.TokenHash)
	}
	if err := row.Scan(fields...); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(draft), &w.Draft); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(graph), &w.Published); err != nil {
		return nil, err
	}
	if private {
		if err := json.Unmarshal([]byte(secrets), &w.Secrets); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(live), &w.LiveSecrets); err != nil {
			return nil, err
		}
	}
	return &w, nil
}

func loadWorkflow(q interface{ QueryRow(string, ...any) *sql.Row }, userID, botID, id string) (*store.Workflow, error) {
	return scanWorkflow(q.QueryRow("SELECT "+workflowColumns+",w.secrets,w.live_secrets,w.token_hash"+
		workflowTables+"WHERE w.user_id=? AND w.bot_id=? AND w.id=?", userID, botID, id), true)
}

func (db *DB) GetWorkflow(userID, botID, id string) (*store.Workflow, error) {
	return loadWorkflow(db, userID, botID, id)
}

func (db *DB) workflows(clause string, args ...any) ([]store.Workflow, error) {
	rows, err := db.Query("SELECT "+workflowColumns+workflowTables+clause, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []store.Workflow{}
	for rows.Next() {
		w, err := scanWorkflow(rows, false)
		if err != nil {
			return nil, err
		}
		list = append(list, *w)
	}
	return list, rows.Err()
}

func (db *DB) ListWorkflows(userID, botID string) ([]store.Workflow, error) {
	return db.workflows(`WHERE w.user_id=? AND w.bot_id=?
        ORDER BY coalesce(json_extract(v.graph,'$.priority'),json_extract(w.draft,'$.priority')),w.created_at,w.id`, userID, botID)
}

func (db *DB) DueWorkflows(now int64) ([]store.Workflow, error) {
	return db.workflows(`JOIN users u ON u.id=w.user_id WHERE u.status='active'
        AND w.enabled=1 AND w.next_run_at>0 AND w.next_run_at<=?
        ORDER BY w.next_run_at,w.id LIMIT 50`, now)
}

// The API resolves credential changes. As a second boundary, only save
// secrets attached to HTTP nodes and never copy input fields into snapshots.
func workflowDraft(w *store.Workflow) (string, string, error) {
	g := w.Draft
	g.Nodes = append([]store.WorkflowNode{}, g.Nodes...)
	g.Edges = append([]store.WorkflowEdge{}, g.Edges...)
	secrets := make(map[string]string)
	for i := range g.Nodes {
		n := &g.Nodes[i]
		n.Secret, n.ClearSecret = "", false
		n.HasSecret = n.Type == "http" && w.Secrets[n.ID] != ""
		if n.HasSecret {
			secrets[n.ID] = w.Secrets[n.ID]
		}
	}
	graph, err := json.Marshal(g)
	if err != nil {
		return "", "", err
	}
	keys, err := json.Marshal(secrets)
	return string(graph), string(keys), err
}

func workflowWrite(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return store.ErrWorkflowConflict
	}
	return err
}

func (db *DB) CreateWorkflow(w *store.Workflow) error {
	graph, keys, err := workflowDraft(w)
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := db.now()
	err = workflowWrite(tx.Exec(`INSERT INTO workflows(id,user_id,bot_id,draft,secrets,created_at,updated_at)
        SELECT ?,?,?,?,?,?,? WHERE EXISTS (SELECT 1 FROM users WHERE id=? AND status='active')`,
		w.ID, w.UserID, w.BotID, graph, keys, now, now, w.UserID))
	if err != nil {
		return err
	}
	return commitWorkflow(tx, w)
}

// Return exactly the state committed by this operation. Reading it outside
// the transaction could attach another editor's revision to the response.
func commitWorkflow(tx *sql.Tx, w *store.Workflow) error {
	updated, err := loadWorkflow(tx, w.UserID, w.BotID, w.ID)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	*w = *updated
	return nil
}

func (db *DB) SaveWorkflowDraft(w *store.Workflow) error {
	graph, keys, err := workflowDraft(w)
	if err != nil {
		return err
	}
	return db.changeWorkflow(w, "draft", "draft=?,secrets=?", graph, keys)
}

func (db *DB) SetWorkflowToken(w *store.Workflow) error {
	return db.changeWorkflow(w, "token", "token_hash=?", w.TokenHash)
}

func (db *DB) PublishWorkflow(w *store.Workflow) error {
	return db.changeWorkflow(w, "publish", `version=version+1,enabled=1,live_secrets=secrets,next_run_at=?,
        token_hash=CASE WHEN EXISTS (SELECT 1 FROM json_each(draft,'$.nodes') n
            WHERE n.value->>'type'='webhook') THEN token_hash ELSE '' END`, w.NextRunAt)
}

func (db *DB) ToggleWorkflow(w *store.Workflow) error {
	next := w.NextRunAt
	if !w.Enabled {
		next = 0
	}
	return db.changeWorkflow(w, "toggle", "enabled=?,next_run_at=?", w.Enabled, next)
}

// The edit revision is independent from the publication version. Only
// publication or suspension revokes previously authorized workflow runs.
func (db *DB) changeWorkflow(w *store.Workflow, action, assignment string, args ...any) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := db.now()
	args = append(args, now, w.UserID, w.BotID, w.ID, w.Revision)
	stmt := `UPDATE workflows SET ` + assignment + `,updated_at=?,revision=revision+1
        WHERE user_id=? AND bot_id=? AND id=? AND revision=?
        AND EXISTS (SELECT 1 FROM users WHERE id=workflows.user_id AND status='active')`
	if action == "toggle" {
		stmt += " AND version>0"
	}
	if err := workflowWrite(tx.Exec(stmt, args...)); err != nil {
		return err
	}
	if action == "publish" {
		// Copy the CAS-protected draft, never a client-supplied graph/version.
		if err := workflowWrite(tx.Exec(`INSERT INTO workflow_versions(workflow_id,version,graph,created_at)
            SELECT id,version,draft,updated_at FROM workflows WHERE id=? AND user_id=? AND bot_id=?`,
			w.ID, w.UserID, w.BotID)); err != nil {
			return err
		}
	}
	if action == "publish" || action == "toggle" && !w.Enabled {
		if err := cancelWorkflowRuns(tx, w.UserID, w.BotID, w.ID, now); err != nil {
			return err
		}
	}
	return commitWorkflow(tx, w)
}

func cancelWorkflowRuns(tx *sql.Tx, userID, botID, id string, now int64) error {
	_, err := tx.Exec(`UPDATE workflow_runs SET status='cancelled',detail='工作流已停用、重新发布或删除',
        sender='',content='',payload='',binding='',updated_at=?
        WHERE user_id=? AND bot_id=? AND workflow_id=? AND status IN ('pending','running')`,
		now, userID, botID, id)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE send_jobs SET status='failed',http_status=409,owner='',lease_until=0,
        payload='{}',response='{"ok":false,"error":"工作流已停用、重新发布或删除"}',updated_at=?
        WHERE status IN ('queued','preparing') AND bot_id=? AND id IN (
            SELECT d.job_id FROM workflow_deliveries d JOIN workflow_runs r ON r.id=d.run_id
            WHERE r.user_id=? AND r.bot_id=? AND r.workflow_id=? AND d.status IN ('queued','preparing')
        )`, now, botID, userID, botID, id)
	return err
}

func (db *DB) DeleteWorkflow(userID, botID, id string, revision int64) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := cancelWorkflowRuns(tx, userID, botID, id, db.now()); err != nil {
		return err
	}
	if err := workflowWrite(tx.Exec("DELETE FROM workflows WHERE user_id=? AND bot_id=? AND id=? AND revision=?",
		userID, botID, id, revision)); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *DB) ListWorkflowVersions(userID, botID, id string) ([]store.WorkflowVersion, error) {
	rows, err := db.Query(`SELECT v.version,v.graph,v.created_at FROM workflow_versions v
        JOIN workflows w ON w.id=v.workflow_id WHERE w.user_id=? AND w.bot_id=? AND w.id=?
        ORDER BY v.version DESC`, userID, botID, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []store.WorkflowVersion{}
	for rows.Next() {
		var v store.WorkflowVersion
		var graph string
		if err := rows.Scan(&v.Version, &graph, &v.CreatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(graph), &v.Graph); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}
