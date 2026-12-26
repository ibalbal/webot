package sendjobsql

import "context"

// AcquireSendPermit uses the database clock and a transactionally locked row.
// Refills one permit per second, up to five, across all apps and processes.
func (s *Repository) AcquireSendPermit(ctx context.Context, botID string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	// In SQLite this first write also serializes writers from other DB handles.
	if _, err := tx.ExecContext(ctx, s.query(`INSERT INTO bot_send_limits(bot_id,tokens,updated_at_ms) VALUES (?,5,0) ON CONFLICT(bot_id) DO NOTHING`), botID); err != nil {
		return false, err
	}
	query := `SELECT tokens,updated_at_ms FROM bot_send_limits WHERE bot_id=?`
	if s.postgres {
		query += ` FOR UPDATE`
	}
	var tokens float64
	var previous int64
	if err := tx.QueryRowContext(ctx, s.query(query), botID).Scan(&tokens, &previous); err != nil {
		return false, err
	}
	clock := `SELECT CAST((julianday('now')-2440587.5)*86400000 AS INTEGER)`
	if s.postgres {
		clock = `SELECT CAST(EXTRACT(EPOCH FROM clock_timestamp())*1000 AS BIGINT)`
	}
	var now int64
	if err := tx.QueryRowContext(ctx, clock).Scan(&now); err != nil {
		return false, err
	}
	tokens = min(5, tokens+float64(max(int64(0), now-previous))/1000)
	allowed := tokens >= 1
	if allowed {
		tokens--
	}
	if _, err := tx.ExecContext(ctx, s.query(`UPDATE bot_send_limits SET tokens=?,updated_at_ms=? WHERE bot_id=?`), tokens, max(now, previous), botID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return allowed, nil
}
