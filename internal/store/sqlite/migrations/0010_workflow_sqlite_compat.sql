-- +goose Up
-- Older read-only SQLite clients parse all persistent triggers when opening
-- the schema. Use json_extract for the same scalar string fields so these
-- clients can still inspect unrelated tables and the deployment backup.
DROP TRIGGER workflow_enqueue;
-- +goose StatementBegin
CREATE TRIGGER workflow_enqueue AFTER INSERT ON send_jobs
WHEN NEW.installation_id GLOB 'flow:*'
BEGIN
    INSERT INTO workflow_deliveries(run_id,node_id,action,job_id,status)
    SELECT a.id,json_extract(n.value,'$.id'),json_extract(n.value,'$.type'),NEW.id,NEW.status
    FROM active_workflow_runs a JOIN json_each(a.graph,'$.nodes') n
    WHERE a.id=substr(NEW.installation_id,6,instr(substr(NEW.installation_id,6),':')-1)
        AND NEW.installation_id='flow:'||a.id||':'||(json_extract(n.value,'$.id'))
        AND a.bot_id=NEW.bot_id AND a.status='running' AND a.created_at+900>NEW.created_at
        AND json_extract(NEW.payload,'$.to')<>''
        AND json_extract(NEW.payload,'$.to')=CASE json_extract(n.value,'$.type')
            WHEN 'reply' THEN a.sender WHEN 'owner' THEN a.binding END;
    SELECT RAISE(ABORT,'stale workflow or invalid recipient') WHERE changes()<>1;
    UPDATE send_jobs SET expires_at=min(expires_at,(
        SELECT r.created_at+900 FROM workflow_runs r
        JOIN workflow_deliveries d ON d.run_id=r.id WHERE d.job_id=NEW.id
    )) WHERE id=NEW.id;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER workflow_enqueue;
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
