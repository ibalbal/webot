-- +goose Up
CREATE TABLE automation_rules (
    id TEXT PRIMARY KEY NOT NULL,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    bot_id TEXT NOT NULL,
    config TEXT NOT NULL CHECK (json_valid(config)),
    secret TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL,
    revision INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    FOREIGN KEY (bot_id,user_id) REFERENCES bots(id,user_id) ON DELETE CASCADE
);
CREATE INDEX automation_rule_order ON automation_rules(
    bot_id,user_id,json_extract(config,'$.priority'),created_at,id
);

-- Keep a receipt even if a rule is deleted while an inbound message is being
-- recovered. A second matching rule must not consume the same source message.
CREATE TABLE automation_rule_runs (
    id TEXT PRIMARY KEY NOT NULL,
    rule_id TEXT REFERENCES automation_rules(id) ON DELETE SET NULL,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    bot_id TEXT NOT NULL,
    revision INTEGER NOT NULL,
    message_id INTEGER NOT NULL CHECK (message_id > 0),
    sender TEXT NOT NULL,
    content TEXT NOT NULL,
    binding TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN (
        'pending','running','ready','queued','preparing','sending',
        'accepted','failed','skipped','cancelled','unknown'
    )),
    branch TEXT NOT NULL DEFAULT '',
    target TEXT NOT NULL DEFAULT '',
    http_status INTEGER NOT NULL DEFAULT 0,
    detail TEXT NOT NULL DEFAULT '',
    job_id TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    UNIQUE(bot_id,message_id),
    FOREIGN KEY (bot_id,user_id) REFERENCES bots(id,user_id) ON DELETE CASCADE
);
CREATE INDEX automation_run_log ON automation_rule_runs(rule_id,created_at DESC);
CREATE INDEX automation_run_due ON automation_rule_runs(created_at,id) WHERE status='pending';
CREATE INDEX automation_run_cleanup ON automation_rule_runs(status,updated_at);
CREATE UNIQUE INDEX automation_run_job ON automation_rule_runs(job_id) WHERE job_id<>'';

-- A worker can take time to call the remote endpoint. Check the rule version,
-- account and WeChat identity again at each irreversible boundary.
CREATE VIEW active_automation_runs AS
SELECT run.id,run.bot_id,run.status,run.created_at,run.job_id,run.binding
FROM automation_rule_runs run
JOIN automation_rules r ON r.id=run.rule_id AND r.user_id=run.user_id AND r.bot_id=run.bot_id
JOIN users u ON u.id=r.user_id
JOIN bots b ON b.id=r.bot_id AND b.user_id=r.user_id
WHERE r.enabled=1 AND r.revision=run.revision AND u.status='active'
  AND (b.provider<>'ilink' OR CASE WHEN json_valid(b.credentials)
    THEN run.binding=coalesce(json_extract(b.credentials,'$.ilink_user_id'),'') ELSE 0 END);

-- ReserveSendJob is the existing queue's transaction. Only one ready run may
-- attach a job. Reserve the delivery and record its ID in that same transaction.
-- +goose StatementBegin
CREATE TRIGGER automation_enqueue AFTER INSERT ON send_jobs
WHEN NEW.installation_id GLOB 'rule:*'
BEGIN
    SELECT RAISE(ABORT, 'stale automation run') WHERE NOT EXISTS (
        SELECT 1 FROM active_automation_runs WHERE id=substr(NEW.installation_id,6)
        AND bot_id=NEW.bot_id AND status='ready' AND created_at+900>NEW.created_at
    );
    UPDATE send_jobs SET expires_at=min(expires_at,(
        SELECT created_at+900 FROM automation_rule_runs WHERE id=substr(NEW.installation_id,6)
    )) WHERE id=NEW.id;
    UPDATE automation_rule_runs SET job_id=NEW.id,status=NEW.status,updated_at=NEW.created_at
        WHERE id=substr(NEW.installation_id,6);
END;
-- +goose StatementEnd

-- Prevent a stale worker from sending after a pause, edit, owner change or
-- expiry. Mark the task terminal so the ordinary queue won't retry it.
-- +goose StatementBegin
CREATE TRIGGER automation_authorize BEFORE UPDATE OF status ON send_jobs
WHEN NEW.installation_id GLOB 'rule:*' AND NEW.status='sending' AND (
    NEW.expires_at<=NEW.updated_at OR NOT EXISTS (
        SELECT 1 FROM active_automation_runs WHERE id=substr(NEW.installation_id,6)
        AND bot_id=NEW.bot_id AND status='preparing' AND job_id=NEW.id
        AND NOT EXISTS (
            SELECT 1 FROM bot_customers c WHERE c.bot_id=NEW.bot_id
              AND c.sender_id=json_extract(NEW.payload,'$.to')
              AND c.sender_id<>active_automation_runs.binding AND c.blocked=1
        )
    )
)
BEGIN
    UPDATE send_jobs SET status='failed',http_status=409,owner='',lease_until=0,
        payload='{}',response='{"ok":false,"error":"规则、账号、收件人授权或微信绑定已变化，或已超过发送时限"}',
        updated_at=NEW.updated_at WHERE id=NEW.id;
    SELECT RAISE(IGNORE);
END;
-- +goose StatementEnd

-- Record only state, never the provider response. http_status denotes the
-- upstream rule lookup and must not be replaced by the WeChat send status.
-- +goose StatementBegin
CREATE TRIGGER automation_send_result AFTER UPDATE OF status ON send_jobs
WHEN NEW.installation_id GLOB 'rule:*' AND NEW.status<>OLD.status
BEGIN
    UPDATE automation_rule_runs SET status=NEW.status,updated_at=NEW.updated_at,
        binding=CASE WHEN NEW.status IN ('accepted','failed','unknown') THEN '' ELSE binding END
    WHERE job_id=NEW.id AND job_id<>'' AND status<>'cancelled';
END;
-- +goose StatementEnd

-- A deleted account may leave its bot row in a legacy installation.
-- Remove unsubmitted payloads when its receipts are cascaded away.
-- +goose StatementBegin
CREATE TRIGGER automation_forget_job AFTER DELETE ON automation_rule_runs
WHEN OLD.status IN ('queued','preparing') AND OLD.job_id<>''
BEGIN
    UPDATE send_jobs SET status='failed',http_status=409,owner='',lease_until=0,
        payload='{}',response='{"ok":false,"error":"自动化规则已移除"}',updated_at=unixepoch()
    WHERE id=OLD.job_id AND bot_id=OLD.bot_id AND status IN ('queued','preparing');
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER automation_forget_job;
DROP TRIGGER automation_send_result;
DROP TRIGGER automation_authorize;
DROP TRIGGER automation_enqueue;
DROP VIEW active_automation_runs;
DROP TABLE automation_rule_runs;
DROP TABLE automation_rules;
