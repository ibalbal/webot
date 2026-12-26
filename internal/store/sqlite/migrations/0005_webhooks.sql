-- +goose Up
CREATE TABLE bot_webhooks (
    id TEXT PRIMARY KEY,
    bot_id TEXT NOT NULL,
    user_id TEXT NOT NULL,
    url TEXT NOT NULL,
    secret TEXT NOT NULL,
    events TEXT NOT NULL CHECK(json_valid(events)),
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL,
    FOREIGN KEY (bot_id,user_id) REFERENCES bots(id,user_id) ON DELETE CASCADE
);
CREATE INDEX webhooks_bot ON bot_webhooks(bot_id,enabled);

CREATE TABLE webhook_deliveries (
    id TEXT PRIMARY KEY DEFAULT (lower(hex(randomblob(16)))),
    hook_id TEXT NOT NULL REFERENCES bot_webhooks(id) ON DELETE CASCADE,
    event_id TEXT NOT NULL,
    event TEXT NOT NULL,
    data TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    attempts INTEGER NOT NULL DEFAULT 0,
    http_status INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    next_attempt_at INTEGER NOT NULL,
    UNIQUE(hook_id,event_id)
);
CREATE INDEX webhook_recent ON webhook_deliveries(hook_id,created_at DESC);
CREATE INDEX webhook_due ON webhook_deliveries(next_attempt_at) WHERE status IN ('pending','sending');
CREATE INDEX webhook_cleanup ON webhook_deliveries(updated_at) WHERE status NOT IN ('pending','sending');

-- Inserting one event into this view fans out to current subscribers within
-- the original transaction. No callback or other network I/O occurs here.
CREATE VIEW webhook_outbox(bot_id,event_id,event,data) AS SELECT NULL,NULL,NULL,NULL WHERE 0;
-- +goose StatementBegin
CREATE TRIGGER webhook_fanout INSTEAD OF INSERT ON webhook_outbox
BEGIN
    INSERT INTO webhook_deliveries(hook_id,event_id,event,data,created_at,updated_at,next_attempt_at)
    SELECT h.id, NEW.event_id, NEW.event, NEW.data, unixepoch(), unixepoch(), unixepoch()
    FROM bot_webhooks h JOIN users u ON u.id=h.user_id
    WHERE h.bot_id=NEW.bot_id AND h.enabled=1 AND u.status='active'
        AND EXISTS(SELECT 1 FROM json_each(h.events) WHERE value=NEW.event)
        AND NOT EXISTS(SELECT 1 FROM webhook_deliveries WHERE hook_id=h.id AND event_id=NEW.event_id);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER webhook_customer AFTER INSERT ON bot_customers
BEGIN
    INSERT INTO webhook_outbox VALUES (NEW.bot_id,'customer.'||NEW.id,'customer.created',
        json_object('customer_id',NEW.id,'sender_id',NEW.sender_id));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER webhook_job AFTER UPDATE OF status ON send_jobs
WHEN OLD.status NOT IN ('accepted','failed','unknown') AND NEW.status IN ('accepted','failed','unknown')
BEGIN
    INSERT INTO webhook_outbox VALUES (NEW.bot_id,'send.'||NEW.id,'send.'||NEW.status,
        json_object('job_id',NEW.id,'status',NEW.status,'http_status',NEW.http_status,'attempts',NEW.attempts));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER webhook_offline AFTER UPDATE OF status ON bots
WHEN NEW.status IN ('session_expired','disconnected','error') AND OLD.status NOT IN ('session_expired','disconnected','error')
BEGIN
    INSERT INTO webhook_outbox VALUES (NEW.id,'offline.'||lower(hex(randomblob(16))),'bot.offline',
        json_object('status',NEW.status));
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER webhook_offline;
DROP TRIGGER webhook_job;
DROP TRIGGER webhook_customer;
DROP TRIGGER webhook_fanout;
DROP VIEW webhook_outbox;
DROP TABLE webhook_deliveries;
DROP TABLE bot_webhooks;
