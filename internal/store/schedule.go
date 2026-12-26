package store

import "errors"

const ScheduleScopePrefix = "schedule:"

var ErrScheduleConflict = errors.New("schedule changed or removed")

// Schedule records local calendar rules separately from UTC execution times.
// Recipient and Binding pin the original destination and sending identity.
type Schedule struct {
	ID         string `json:"id"`
	BotID      string `json:"bot_id"`
	UserID     string `json:"-"`
	Revision   int64  `json:"-"`
	Name       string `json:"name"`
	Content    string `json:"content"`
	To         string `json:"to"`
	Recipient  string `json:"-"`
	Binding    string `json:"-"`
	Frequency  string `json:"frequency"`
	Date       string `json:"date"`
	Time       string `json:"time"`
	Weekday    int    `json:"weekday"`
	Timezone   string `json:"timezone"`
	Enabled    bool   `json:"enabled"`
	NextRunAt  int64  `json:"next_run_at"`
	LastRunAt  int64  `json:"last_run_at"`
	LastJobID  string `json:"last_job_id"`
	LastStatus string `json:"last_status"`
	LastError  string `json:"last_error"`
	CreatedAt  int64  `json:"created_at"`
	UpdatedAt  int64  `json:"updated_at"`
}

type ScheduleStore interface {
	ListSchedules(userID, botID string) ([]Schedule, error)
	GetSchedule(userID, botID, id string) (*Schedule, error)
	CreateSchedule(*Schedule) error
	UpdateSchedule(*Schedule) error
	DeleteSchedule(userID, botID, id string) error
	DueSchedules(now int64, limit int) ([]Schedule, error)
	PrepareScheduleRun(s *Schedule, scope string, next, deadline int64) error
	SkipScheduleRun(s *Schedule, next int64, status, reason string) error
	ScheduleJobActive(botID, jobID string, now int64) (bool, error)
}
