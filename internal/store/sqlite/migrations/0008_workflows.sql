-- +goose Up
-- Only the draft and current publication need credentials. Historical graphs
-- contain no credential values, so restoring a version cannot revive a key.
CREATE TABLE workflows (
    id TEXT PRIMARY KEY NOT NULL,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    bot_id TEXT NOT NULL,
    revision INTEGER NOT NULL DEFAULT 1,
    version INTEGER NOT NULL DEFAULT 0,
    enabled INTEGER NOT NULL DEFAULT 0,
    draft TEXT NOT NULL CHECK (json_valid(draft)),
    secrets TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(secrets)),
    live_secrets TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(live_secrets)),
    token_hash TEXT NOT NULL DEFAULT '',
    next_run_at INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    FOREIGN KEY (bot_id,user_id) REFERENCES bots(id,user_id) ON DELETE CASCADE
);
CREATE INDEX workflows_by_bot ON workflows(bot_id,user_id);
CREATE INDEX workflows_due ON workflows(next_run_at,id) WHERE enabled=1 AND next_run_at>0;

CREATE TABLE workflow_versions (
    workflow_id TEXT NOT NULL REFERENCES workflows(id) ON DELETE CASCADE,
    version INTEGER NOT NULL,
    graph TEXT NOT NULL CHECK (json_valid(graph)),
    created_at INTEGER NOT NULL,
    PRIMARY KEY (workflow_id,version)
);

-- A receipt outlives deletion of its workflow to deduplicate inbound recovery.
-- The sender, message and webhook payload are temporary worker input only.
CREATE TABLE workflow_runs (
    id TEXT PRIMARY KEY NOT NULL CHECK (id<>'' AND instr(id,':')=0),
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    bot_id TEXT NOT NULL,
    workflow_id TEXT REFERENCES workflows(id) ON DELETE SET NULL,
    version INTEGER NOT NULL,
    source TEXT NOT NULL CHECK (source IN ('message','schedule','webhook')),
    event_key TEXT NOT NULL CHECK (event_key<>''),
    message_id INTEGER NOT NULL DEFAULT 0,
    sender TEXT NOT NULL DEFAULT '',
    binding TEXT NOT NULL DEFAULT '',
    content TEXT NOT NULL DEFAULT '',
    payload TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN (
        'pending','running','succeeded','failed','unknown','cancelled'
    )),
    detail TEXT NOT NULL DEFAULT '',
    steps TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(steps)),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    UNIQUE (bot_id,event_key),
    FOREIGN KEY (bot_id,user_id) REFERENCES bots(id,user_id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX workflow_message ON workflow_runs(bot_id,message_id) WHERE message_id>0;
CREATE INDEX workflow_recent ON workflow_runs(bot_id,user_id,created_at DESC);
CREATE INDEX workflow_history ON workflow_runs(workflow_id,created_at DESC);
CREATE INDEX workflow_pending ON workflow_runs(created_at,id) WHERE status='pending';
CREATE INDEX workflow_inflight ON workflow_runs(bot_id,status);
CREATE INDEX workflow_cleanup ON workflow_runs(status,updated_at);

-- Recovery can race a configuration change between matching and insertion.
-- Once either automation mechanism owns a message the other must stand down.
-- +goose StatementBegin
CREATE TRIGGER workflow_no_rule_duplicate BEFORE INSERT ON workflow_runs
WHEN NEW.message_id>0 AND EXISTS (
    SELECT 1 FROM automation_rule_runs WHERE bot_id=NEW.bot_id AND message_id=NEW.message_id
)
BEGIN
    SELECT RAISE(IGNORE);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER rule_no_workflow_duplicate BEFORE INSERT ON automation_rule_runs
WHEN EXISTS (
    SELECT 1 FROM workflow_runs WHERE bot_id=NEW.bot_id AND message_id=NEW.message_id AND message_id>0
)
BEGIN
    SELECT RAISE(IGNORE);
END;
-- +goose StatementEnd

-- A workflow can queue multiple notifications. Keep delivery outcomes separate
-- from the interpreter's trace so fast deliveries cannot be lost on step save.
CREATE TABLE workflow_deliveries (
    run_id TEXT NOT NULL REFERENCES workflow_runs(id) ON DELETE CASCADE,
    node_id TEXT NOT NULL,
    action TEXT NOT NULL,
    job_id TEXT NOT NULL UNIQUE,
    status TEXT NOT NULL,
    PRIMARY KEY (run_id,node_id)
);

CREATE VIEW active_workflow_runs AS
SELECT r.id,r.bot_id,r.created_at,r.status,r.sender,r.binding,v.graph
FROM workflow_runs r
JOIN workflows w ON w.id=r.workflow_id AND w.user_id=r.user_id AND w.bot_id=r.bot_id
JOIN workflow_versions v ON v.workflow_id=w.id AND v.version=w.version
JOIN users u ON u.id=w.user_id
JOIN bots b ON b.id=w.bot_id AND b.user_id=w.user_id
WHERE w.enabled=1 AND w.version=r.version AND u.status='active'
    AND (b.provider<>'ilink' OR CASE WHEN json_valid(b.credentials)
        THEN r.binding=coalesce(json_extract(b.credentials,'$.ilink_user_id'),'') ELSE 0 END);

-- The node's recipient must match the published action. Reserve its single
-- delivery in the same transaction as the ordinary queue's idempotency key.
-- +goose StatementBegin
CREATE TRIGGER workflow_enqueue AFTER INSERT ON send_jobs
WHEN NEW.installation_id GLOB 'flow:*'
BEGIN
    INSERT INTO workflow_deliveries(run_id,node_id,action,job_id,status)
    SELECT a.id,n.value->>'id',n.value->>'type',NEW.id,NEW.status
    FROM active_workflow_runs a JOIN json_each(a.graph,'$.nodes') n
    WHERE a.id=substr(NEW.installation_id,6,instr(substr(NEW.installation_id,6),':')-1)
        AND NEW.installation_id='flow:'||a.id||':'||(n.value->>'id')
        AND a.bot_id=NEW.bot_id AND a.status='running' AND a.created_at+900>NEW.created_at
        AND json_extract(NEW.payload,'$.to')<>''
        AND json_extract(NEW.payload,'$.to')=CASE n.value->>'type'
            WHEN 'reply' THEN a.sender WHEN 'owner' THEN a.binding END;
    SELECT RAISE(ABORT,'stale workflow or invalid recipient') WHERE changes()<>1;
    UPDATE send_jobs SET expires_at=min(expires_at,(
        SELECT r.created_at+900 FROM workflow_runs r
        JOIN workflow_deliveries d ON d.run_id=r.id WHERE d.job_id=NEW.id
    )) WHERE id=NEW.id;
END;
-- +goose StatementEnd

-- A later failed node must not cancel an earlier successfully queued action.
-- A pause, re-publication, expiry or loss of authorization must prevent it.
-- +goose StatementBegin
CREATE TRIGGER workflow_authorize BEFORE UPDATE OF status ON send_jobs
WHEN NEW.installation_id GLOB 'flow:*' AND NEW.status='sending' AND (
    NEW.expires_at<=NEW.updated_at OR NOT EXISTS (
        SELECT 1 FROM workflow_deliveries d JOIN active_workflow_runs a ON a.id=d.run_id
        WHERE d.job_id=NEW.id AND d.status='preparing' AND a.bot_id=NEW.bot_id
            AND a.status IN ('running','succeeded','failed') AND NOT EXISTS (
                SELECT 1 FROM bot_customers c WHERE c.bot_id=a.bot_id
                    AND c.sender_id=json_extract(NEW.payload,'$.to')
                    AND c.sender_id<>a.binding AND c.blocked=1
            )
    )
)
BEGIN
    UPDATE send_jobs SET status='failed',http_status=409,owner='',lease_until=0,
        payload='{}',response='{"ok":false,"error":"工作流、账号、收件人授权或绑定已变化，或已超过发送时限"}',
        updated_at=NEW.updated_at WHERE id=NEW.id;
    SELECT RAISE(IGNORE);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER workflow_delivery_result AFTER UPDATE OF status ON send_jobs
WHEN NEW.installation_id GLOB 'flow:*' AND NEW.status<>OLD.status
BEGIN
    UPDATE workflow_deliveries SET status=NEW.status WHERE job_id=NEW.id;
    UPDATE workflow_runs SET binding='', updated_at=max(updated_at,NEW.updated_at)
        WHERE id=(SELECT run_id FROM workflow_deliveries WHERE job_id=NEW.id)
        AND status NOT IN ('pending','running') AND NOT EXISTS (
            SELECT 1 FROM workflow_deliveries WHERE run_id=workflow_runs.id
                AND status IN ('queued','preparing','sending')
        );
END;
-- +goose StatementEnd

-- Account deletion may leave a legacy bot row and its jobs behind.
-- +goose StatementBegin
CREATE TRIGGER workflow_forget_delivery AFTER DELETE ON workflow_deliveries
WHEN OLD.status IN ('queued','preparing')
BEGIN
    UPDATE send_jobs SET status='failed',http_status=409,owner='',lease_until=0,
        payload='{}',response='{"ok":false,"error":"工作流已移除"}',updated_at=unixepoch()
    WHERE id=OLD.job_id AND status IN ('queued','preparing');
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER workflow_forget_delivery;
DROP TRIGGER workflow_delivery_result;
DROP TRIGGER workflow_authorize;
DROP TRIGGER workflow_enqueue;
DROP VIEW active_workflow_runs;
DROP TABLE workflow_deliveries;
DROP TRIGGER rule_no_workflow_duplicate;
DROP TRIGGER workflow_no_rule_duplicate;
DROP TABLE workflow_runs;
DROP TABLE workflow_versions;
DROP TABLE workflows;
