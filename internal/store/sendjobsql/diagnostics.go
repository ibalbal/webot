package sendjobsql

import "context"

func (s *Repository) SendJobStats(ctx context.Context, botID string) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, s.query(`SELECT status,COUNT(*) FROM send_jobs WHERE bot_id=? GROUP BY status`), botID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := make(map[string]int64)
	for rows.Next() {
		var status string
		var count int64
		if err := rows.Scan(&status, &count); err != nil {
			return nil, err
		}
		counts[status] = count
	}
	return counts, rows.Err()
}
