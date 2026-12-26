package sqlite

import "github.com/openilink/openilink-hub/internal/store"

var _ store.MessageDebugStore = (*DB)(nil)

func (db *DB) RecordMessageRoute(userID, botID string, m store.DebugMessage) error {
	_, err := db.Exec(`INSERT INTO message_debug(message_id,route,status,detail,duration_ms,replayable)
 SELECT m.id,?,?,?,?,? FROM messages m JOIN bots b ON b.id=m.bot_id
 WHERE m.id=? AND b.id=? AND b.user_id=? AND m.direction='inbound' AND m.group_id=''
 ON CONFLICT(message_id) DO NOTHING`, m.Route, m.Status, m.Detail, m.DurationMS, m.Replayable, m.MessageID, botID, userID)
	return err
}
func (db *DB) CanReplayMessage(userID, botID string, id int64) bool {
	var ok bool
	err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM messages m JOIN message_debug d ON d.message_id=m.id JOIN bots b ON b.id=m.bot_id
 WHERE m.id=? AND b.id=? AND b.user_id=? AND m.direction='inbound' AND m.group_id='' AND d.replayable=1)`, id, botID, userID).Scan(&ok)
	return err == nil && ok
}
func (db *DB) ListDebugMessages(userID, botID string, before int64) ([]store.DebugMessage, error) {
	rows, err := db.Query(`SELECT m.id,m.created_at,coalesce(d.route,'unknown'),coalesce(d.status,'unknown'),
 coalesce(d.detail,'暂无路由记录'),coalesce(d.duration_ms,0),coalesce(d.replayable,0),coalesce(w.id,''),coalesce(w.workflow_id,''),coalesce(w.version,0),
 coalesce(a.id,''),coalesce(a.revision,0),coalesce(a.status,''),coalesce(a.branch,''),coalesce(a.target,''),coalesce(a.http_status,0),coalesce(a.job_id,''),coalesce(a.detail,'')
 FROM messages m JOIN bots b ON b.id=m.bot_id LEFT JOIN message_debug d ON d.message_id=m.id
 LEFT JOIN workflow_runs w ON w.bot_id=m.bot_id AND w.user_id=b.user_id AND w.message_id=m.id
 LEFT JOIN automation_rule_runs a ON a.bot_id=m.bot_id AND a.user_id=b.user_id AND a.message_id=m.id
 WHERE b.id=? AND b.user_id=? AND m.direction='inbound' AND m.group_id='' AND (?=0 OR m.id<?)
 ORDER BY m.id DESC LIMIT 50`, botID, userID, before, before)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []store.DebugMessage{}
	for rows.Next() {
		var m store.DebugMessage
		var rule store.RuleRun
		if err := rows.Scan(&m.MessageID, &m.CreatedAt, &m.Route, &m.Status, &m.Detail, &m.DurationMS, &m.Replayable, &m.RunID, &m.WorkflowID, &m.Version, &rule.ID, &rule.Revision, &rule.Status, &rule.Branch, &rule.Target, &rule.HTTPStatus, &rule.JobID, &rule.Detail); err != nil {
			return nil, err
		}
		m.Steps = []store.WorkflowStep{{NodeID: "received", Label: "收到私聊消息", Type: "inbound", Status: "succeeded"}}
		switch {
		case m.RunID != "":
			m.Route = "workflow"
		case rule.ID != "":
			m.RunID, m.Version, m.Route, m.Status, m.Detail = rule.ID, rule.Revision, "rule", rule.Status, rule.Detail
			m.Steps = append(m.Steps, store.WorkflowStep{NodeID: "rule", Label: "命中简单规则", Type: "rule", Status: "succeeded", DurationMS: m.DurationMS})
			if rule.HTTPStatus > 0 || rule.Branch == "error" {
				status := "succeeded"
				if rule.Branch == "error" {
					status = "failed"
				}
				m.Steps = append(m.Steps, store.WorkflowStep{NodeID: "http", Label: "调用业务接口", Type: "http", Status: status, HTTPStatus: rule.HTTPStatus})
			}
			label := map[string]string{"reply": "回复发信人", "owner": "通知号主", "none": "不发送"}[rule.Target]
			if label == "" {
				label = "执行规则"
			}
			m.Steps = append(m.Steps, store.WorkflowStep{NodeID: "action", Label: label, Type: "action", Status: rule.Status, JobID: rule.JobID, Port: rule.Branch, Detail: rule.Detail})
		default:
			m.Steps = append(m.Steps, store.WorkflowStep{NodeID: "route", Type: m.Route, Label: "消息处理", Status: m.Status, Detail: m.Detail, DurationMS: m.DurationMS})
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
