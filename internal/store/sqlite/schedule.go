package sqlite

import (
	"database/sql"

	"github.com/openilink/openilink-hub/internal/store"
)

var _ store.ScheduleStore = (*DB)(nil)

const scheduleSelect = `SELECT id,user_id,bot_id,revision,name,content,to_id,recipient,binding,
	frequency,local_date,local_time,weekday,timezone,enabled,next_run_at,
	last_run_at,last_job_id,last_status,last_error,created_at,updated_at FROM notification_schedules`

func scanSchedule(row interface{ Scan(...any) error }) (*store.Schedule, error) {
	var s store.Schedule
	if err := row.Scan(&s.ID, &s.UserID, &s.BotID, &s.Revision, &s.Name, &s.Content, &s.To, &s.Recipient,
		&s.Binding, &s.Frequency, &s.Date, &s.Time, &s.Weekday, &s.Timezone, &s.Enabled, &s.NextRunAt,
		&s.LastRunAt, &s.LastJobID, &s.LastStatus, &s.LastError, &s.CreatedAt, &s.UpdatedAt); err != nil {
		return nil, err
	}
	return &s, nil
}

func (db *DB) GetSchedule(userID, botID, id string) (*store.Schedule, error) {
	return scanSchedule(db.QueryRow(scheduleSelect+" WHERE user_id=? AND bot_id=? AND id=?", userID, botID, id))
}

func (db *DB) querySchedules(clause string, args ...any) ([]store.Schedule, error) {
	rows, err := db.Query(scheduleSelect+clause, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]store.Schedule, 0)
	for rows.Next() {
		s, err := scanSchedule(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, *s)
	}
	return items, rows.Err()
}

func (db *DB) ListSchedules(userID, botID string) ([]store.Schedule, error) {
	return db.querySchedules(" WHERE user_id=? AND bot_id=? ORDER BY created_at DESC,id", userID, botID)
}

func (db *DB) DueSchedules(now int64, limit int) ([]store.Schedule, error) {
	return db.querySchedules(" WHERE enabled=1 AND next_run_at<=? ORDER BY next_run_at,id LIMIT ?", now, limit)
}

func (db *DB) CreateSchedule(s *store.Schedule) error {
	_, err := db.Exec(`INSERT INTO notification_schedules
		(id,user_id,bot_id,name,content,to_id,recipient,binding,frequency,local_date,
		local_time,weekday,timezone,enabled,next_run_at,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, s.ID, s.UserID, s.BotID, s.Name, s.Content,
		s.To, s.Recipient, s.Binding, s.Frequency, s.Date, s.Time, s.Weekday, s.Timezone,
		s.Enabled, s.NextRunAt, s.CreatedAt, s.UpdatedAt)
	return err
}

func checkScheduleWrite(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return store.ErrScheduleConflict
	}
	return nil
}

// The job's transition from preparing to sending is conditional. Cancelling
// while it is preparing therefore also prevents an already claimed send.
func (db *DB) cancelScheduleJob(tx *sql.Tx, userID, botID, id string) error {
	_, err := tx.Exec(`UPDATE send_jobs SET status='failed', http_status=409,
		response='{"ok":false,"error":"定时任务已变更或停用"}', payload='{}',
		owner='', lease_until=0, updated_at=?
		WHERE bot_id=? AND status IN ('queued','preparing') AND id=(
			SELECT last_job_id FROM notification_schedules WHERE user_id=? AND bot_id=? AND id=?
		)`, db.now(), botID, userID, botID, id)
	return err
}

func (db *DB) UpdateSchedule(s *store.Schedule) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	err = checkScheduleWrite(tx.Exec(`UPDATE notification_schedules SET name=?, content=?, to_id=?,
		recipient=?, binding=?, frequency=?, local_date=?, local_time=?, weekday=?, timezone=?,
		enabled=?, next_run_at=?, pending_scope=NULL, updated_at=?, revision=revision+1
		WHERE user_id=? AND bot_id=? AND id=? AND revision=?`, s.Name, s.Content, s.To,
		s.Recipient, s.Binding, s.Frequency, s.Date, s.Time, s.Weekday, s.Timezone, s.Enabled,
		s.NextRunAt, s.UpdatedAt, s.UserID, s.BotID, s.ID, s.Revision))
	if err != nil {
		return err
	}
	if err := db.cancelScheduleJob(tx, s.UserID, s.BotID, s.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *DB) DeleteSchedule(userID, botID, id string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := db.cancelScheduleJob(tx, userID, botID, id); err != nil {
		return err
	}
	if err := checkScheduleWrite(tx.Exec("DELETE FROM notification_schedules WHERE user_id=? AND bot_id=? AND id=?", userID, botID, id)); err != nil {
		return err
	}
	return tx.Commit()
}

// Preparation is repeatable after a crash. The enqueue trigger consumes the
// scope and advances the revision only when the queue commits the actual job.
func (db *DB) PrepareScheduleRun(s *store.Schedule, scope string, next, deadline int64) error {
	return checkScheduleWrite(db.Exec(`UPDATE notification_schedules SET pending_scope=?,following_run_at=?,deadline=?
		WHERE id=? AND revision=? AND enabled=1 AND next_run_at=?`, scope, next, deadline, s.ID, s.Revision, s.NextRunAt))
}

func (db *DB) SkipScheduleRun(s *store.Schedule, next int64, status, reason string) error {
	return checkScheduleWrite(db.Exec(`UPDATE notification_schedules SET last_run_at=next_run_at,
		last_job_id='',last_status=?,last_error=?,next_run_at=?,enabled=?,pending_scope=NULL,
		updated_at=?,revision=revision+1 WHERE id=? AND revision=? AND enabled=1 AND next_run_at=?`,
		status, reason, next, next > 0, db.now(), s.ID, s.Revision, s.NextRunAt))
}

func (db *DB) ScheduleJobActive(botID, jobID string, now int64) (bool, error) {
	var ok bool
	err := db.QueryRow(`SELECT EXISTS(
		SELECT 1 FROM preparing_schedule_jobs WHERE bot_id=? AND id=? AND expires_at>?
	)`, botID, jobID, now).Scan(&ok)
	return ok, err
}
