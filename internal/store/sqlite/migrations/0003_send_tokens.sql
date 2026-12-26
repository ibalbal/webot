-- +goose Up

-- SQLite requires an exact unique key for the composite foreign key.
CREATE UNIQUE INDEX idx_bots_send_token_owner ON bots(id, user_id);
CREATE TABLE bot_send_tokens (
    bot_id     TEXT PRIMARY KEY NOT NULL,
    user_id    TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE CHECK (token_hash <> ''),
    suffix     TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    FOREIGN KEY (bot_id, user_id) REFERENCES bots(id, user_id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE bot_send_tokens;
DROP INDEX idx_bots_send_token_owner;
