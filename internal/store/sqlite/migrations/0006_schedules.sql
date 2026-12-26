-- +goose Up
CREATE TABLE notification_schedules (
    id TEXT PRIMARY KEY NOT NULL,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    bot_id TEXT NOT NULL,
    revision INTEGER NOT NULL DEFAULT 1,
    name TEXT NOT NULL,
    content TEXT NOT NULL,
    to_id TEXT NOT NULL,
    recipient TEXT NOT NULL,
    binding TEXT NOT NULL,
    frequency TEXT NOT NULL CHECK (frequency IN ('once','daily','weekdays','weekly')),
    local_date TEXT NOT NULL,
    local_time TEXT NOT NULL,
    weekday INTEGER NOT NULL,
    timezone TEXT NOT NULL,
    enabled INTEGER NOT NULL,
    next_run_at INTEGER NOT NULL,
    last_run_at INTEGER NOT NULL DEFAULT 0,
    last_job_id TEXT NOT NULL DEFAULT '',
    last_status TEXT NOT NULL DEFAULT '',
    last_error TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    pending_scope TEXT UNIQUE,
    following_run_at INTEGER NOT NULL DEFAULT 0,
    deadline INTEGER NOT NULL DEFAULT 0,
    FOREIGN KEY (bot_id, user_id) REFERENCES bots(id, user_id) ON DELETE CASCADE
);
CREATE INDEX idx_schedule_due ON notification_schedules(next_run_at, id) WHERE enabled = 1;
CREATE INDEX idx_schedule_bot ON notification_schedules(bot_id, user_id);
CREATE INDEX idx_schedule_last_job ON notification_schedules(last_job_id) WHERE last_job_id <> '';

-- A one-shot is already disabled at enqueue time. Its pending job is still
-- valid until its deadline, unless cancelled or the account/binding changes.
CREATE VIEW preparing_schedule_jobs AS
SELECT j.id, j.bot_id, j.expires_at FROM send_jobs j
JOIN notification_schedules s ON s.last_job_id=j.id AND s.bot_id=j.bot_id
JOIN users u ON u.id=s.user_id
JOIN bots b ON b.id=s.bot_id AND b.user_id=s.user_id
WHERE j.status='preparing' AND s.last_job_id<>'' AND u.status='active'
  AND (b.provider<>'ilink' OR s.binding=json_extract(b.credentials,'$.ilink_user_id'));

-- Close the gap between checking authorization in Go and claiming delivery.
-- RAISE(IGNORE) tells the queue that no row transitioned to sending.
-- +goose StatementBegin
CREATE TRIGGER schedule_authorize BEFORE UPDATE OF status ON send_jobs
WHEN NEW.installation_id GLOB 'schedule:*' AND NEW.status='sending'
  AND NOT EXISTS(SELECT 1 FROM preparing_schedule_jobs
      WHERE id=NEW.id AND bot_id=NEW.bot_id AND expires_at>NEW.updated_at)
BEGIN
    SELECT RAISE(IGNORE);
END;
-- +goose StatementEnd

-- The ordinary send queue owns reservation, capacity and idempotency. Consume
-- a prepared occurrence in the very same transaction as inserting its job.
-- A concurrent pause/edit/delete clears pending_scope and aborts stale inserts.
-- +goose StatementBegin
CREATE TRIGGER schedule_enqueue AFTER INSERT ON send_jobs
WHEN NEW.installation_id GLOB 'schedule:*'
BEGIN
    SELECT RAISE(ABORT, 'stale schedule occurrence') WHERE NOT EXISTS (
        SELECT 1 FROM notification_schedules AS s JOIN users u ON u.id=s.user_id
        WHERE s.pending_scope=NEW.installation_id AND s.bot_id=NEW.bot_id
          AND s.enabled=1 AND u.status='active' AND s.deadline>NEW.created_at
    );
    UPDATE send_jobs SET expires_at=(
        SELECT deadline FROM notification_schedules WHERE pending_scope=NEW.installation_id
    ) WHERE id=NEW.id;
    UPDATE notification_schedules SET
        last_job_id=NEW.id, last_status=NEW.status, last_error='', last_run_at=next_run_at,
        enabled=(following_run_at>0), next_run_at=following_run_at, pending_scope=NULL,
        updated_at=NEW.created_at, revision=revision+1
    WHERE pending_scope=NEW.installation_id;
END;
-- +goose StatementEnd

-- Keep terminal results after the queue cleans up its own old receipts.
-- +goose StatementBegin
CREATE TRIGGER schedule_result AFTER UPDATE OF status ON send_jobs
WHEN NEW.installation_id GLOB 'schedule:*' AND NEW.status <> OLD.status
BEGIN
    UPDATE notification_schedules SET last_status=NEW.status,
        last_error=CASE WHEN NEW.status IN ('failed','unknown') AND json_valid(NEW.response)
            THEN coalesce(json_extract(NEW.response,'$.error'),'') ELSE '' END
    WHERE last_job_id=NEW.id AND last_job_id<>'';
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER schedule_result;
DROP TRIGGER schedule_enqueue;
DROP TRIGGER schedule_authorize;
DROP VIEW preparing_schedule_jobs;
DROP TABLE notification_schedules;
