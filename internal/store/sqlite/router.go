package sqlite

import (
	"database/sql"
	"strings"

	"github.com/openilink/openilink-hub/internal/store"
)

const routerSampleSelectCols = `id, bot_id, customer_id, sender_id, route_source, user_input,
	context_json, available_skills_json, predicted_action, predicted_skill_slug, predicted_query,
	predicted_json, confidence, model_name, latency_ms, execution_status, label_status,
	corrected_json, created_at`

func scanRouterSample(scanner interface{ Scan(...any) error }) (*store.RouterSample, error) {
	s := &store.RouterSample{}
	err := scanner.Scan(
		&s.ID, &s.BotID, &s.CustomerID, &s.SenderID, &s.RouteSource, &s.UserInput,
		&s.ContextJSON, &s.AvailableSkillsJSON, &s.PredictedAction, &s.PredictedSkillSlug, &s.PredictedQuery,
		&s.PredictedJSON, &s.Confidence, &s.ModelName, &s.LatencyMs, &s.ExecutionStatus, &s.LabelStatus,
		&s.CorrectedJSON, &s.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (db *DB) RecordRouterSample(s *store.RouterSample) (int64, error) {
	routeSource := s.RouteSource
	if routeSource == "" {
		routeSource = store.RouterSourceAI
	}
	contextJSON := s.ContextJSON
	if contextJSON == "" {
		contextJSON = "[]"
	}
	availableSkillsJSON := s.AvailableSkillsJSON
	if availableSkillsJSON == "" {
		availableSkillsJSON = "[]"
	}
	predictedJSON := s.PredictedJSON
	if predictedJSON == "" {
		predictedJSON = "{}"
	}
	labelStatus := s.LabelStatus
	if labelStatus == "" {
		labelStatus = store.RouterLabelUnreviewed
	}
	createdAt := s.CreatedAt
	if createdAt <= 0 {
		createdAt = db.now()
	}

	res, err := db.Exec(`INSERT INTO router_samples (
		bot_id, customer_id, sender_id, route_source, user_input,
		context_json, available_skills_json, predicted_action, predicted_skill_slug, predicted_query,
		predicted_json, confidence, model_name, latency_ms, execution_status, label_status,
		corrected_json, created_at
	) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		s.BotID, s.CustomerID, s.SenderID, routeSource, s.UserInput,
		contextJSON, availableSkillsJSON, s.PredictedAction, s.PredictedSkillSlug, s.PredictedQuery,
		predictedJSON, s.Confidence, s.ModelName, s.LatencyMs, s.ExecutionStatus, labelStatus,
		s.CorrectedJSON, createdAt,
	)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	s.ID = id
	s.RouteSource = routeSource
	s.ContextJSON = contextJSON
	s.AvailableSkillsJSON = availableSkillsJSON
	s.PredictedJSON = predictedJSON
	s.LabelStatus = labelStatus
	s.CreatedAt = createdAt
	return id, nil
}

func (db *DB) GetRouterSample(id int64) (*store.RouterSample, error) {
	return scanRouterSample(db.QueryRow("SELECT "+routerSampleSelectCols+" FROM router_samples WHERE id = ?", id))
}

func (db *DB) ListRouterSamples(filter store.RouterSampleFilter) ([]store.RouterSample, int, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	where := []string{"1=1"}
	args := []any{}
	if filter.BotID != "" {
		where = append(where, "bot_id = ?")
		args = append(args, filter.BotID)
	}
	if len(filter.BotIDs) > 0 {
		placeholders := make([]string, len(filter.BotIDs))
		for i, bid := range filter.BotIDs {
			placeholders[i] = "?"
			args = append(args, bid)
		}
		where = append(where, "bot_id IN ("+strings.Join(placeholders, ",")+")")
	}
	if filter.RouteSource != "" {
		where = append(where, "route_source = ?")
		args = append(args, filter.RouteSource)
	}
	if filter.LabelStatus != "" {
		where = append(where, "label_status = ?")
		args = append(args, filter.LabelStatus)
	}
	if filter.ExecutionStatus != "" {
		where = append(where, "execution_status = ?")
		args = append(args, filter.ExecutionStatus)
	}
	whereClause := " WHERE " + strings.Join(where, " AND ")

	var total int
	if err := db.QueryRow("SELECT COUNT(*) FROM router_samples"+whereClause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	listArgs := append(append([]any{}, args...), limit, offset)
	rows, err := db.Query(
		"SELECT "+routerSampleSelectCols+" FROM router_samples"+whereClause+" ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?",
		listArgs...,
	)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := []store.RouterSample{}
	for rows.Next() {
		item, err := scanRouterSample(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *item)
	}
	return out, total, rows.Err()
}

func (db *DB) UpdateRouterSampleLabel(id int64, labelStatus, correctedJSON string) error {
	res, err := db.Exec(
		"UPDATE router_samples SET label_status = ?, corrected_json = ? WHERE id = ?",
		labelStatus, correctedJSON, id,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (db *DB) DeleteRouterSample(id int64) error {
	res, err := db.Exec("DELETE FROM router_samples WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (db *DB) GetRouterSampleStats(botID string) (*store.RouterSampleStats, error) {
	stats := &store.RouterSampleStats{}
	query := `SELECT
		COUNT(*),
		COALESCE(SUM(CASE WHEN label_status = 'verified' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN label_status = 'corrected' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN label_status = 'unreviewed' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN label_status = 'rejected' THEN 1 ELSE 0 END), 0)
	FROM router_samples`
	var args []any
	if botID != "" {
		query += " WHERE bot_id = ?"
		args = append(args, botID)
	}
	if err := db.QueryRow(query, args...).Scan(
		&stats.Total, &stats.Verified, &stats.Corrected, &stats.Unreviewed, &stats.Rejected,
	); err != nil {
		return nil, err
	}
	return stats, nil
}

func (db *DB) ListExportableRouterSamples(botID string, onlyGood, includeFastPath bool, limit int) ([]store.RouterSample, error) {
	if limit <= 0 {
		limit = 10000
	}
	if limit > 50000 {
		limit = 50000
	}

	where := []string{"label_status != 'rejected'"}
	args := []any{}
	if botID != "" {
		where = append(where, "bot_id = ?")
		args = append(args, botID)
	}
	if onlyGood {
		where = append(where, "(label_status IN ('verified', 'corrected') OR execution_status = 'ok')")
	}
	if !includeFastPath {
		where = append(where, "route_source = ?")
		args = append(args, store.RouterSourceAI)
	}

	args = append(args, limit)
	rows, err := db.Query(
		"SELECT "+routerSampleSelectCols+" FROM router_samples WHERE "+strings.Join(where, " AND ")+" ORDER BY created_at DESC, id DESC LIMIT ?",
		args...,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []store.RouterSample{}
	for rows.Next() {
		item, err := scanRouterSample(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *item)
	}
	return out, rows.Err()
}
