-- +goose Up
-- Route metadata only. The message itself stays in its existing, scoped inbox.
CREATE TABLE message_debug (
    message_id INTEGER PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,
    route TEXT NOT NULL,
    status TEXT NOT NULL,
    detail TEXT NOT NULL,
    duration_ms INTEGER NOT NULL,
    replayable INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX messages_debug_inbound ON messages(bot_id,id DESC)
    WHERE direction='inbound' AND group_id='';
-- +goose Down
DROP INDEX messages_debug_inbound;
DROP TABLE message_debug;
