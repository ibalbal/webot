-- +goose Up

CREATE TABLE IF NOT EXISTS router_samples (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    bot_id TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
    customer_id TEXT NOT NULL DEFAULT '',
    sender_id TEXT NOT NULL DEFAULT '',
    route_source TEXT NOT NULL DEFAULT 'ai_router',
    user_input TEXT NOT NULL,
    context_json TEXT NOT NULL DEFAULT '[]',
    available_skills_json TEXT NOT NULL DEFAULT '[]',
    predicted_action TEXT NOT NULL DEFAULT '',
    predicted_skill_slug TEXT NOT NULL DEFAULT '',
    predicted_query TEXT NOT NULL DEFAULT '',
    predicted_json TEXT NOT NULL DEFAULT '{}',
    confidence REAL NOT NULL DEFAULT 0,
    model_name TEXT NOT NULL DEFAULT '',
    latency_ms INTEGER NOT NULL DEFAULT 0,
    execution_status TEXT NOT NULL DEFAULT '',
    label_status TEXT NOT NULL DEFAULT 'unreviewed',
    corrected_json TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_router_samples_bot_time ON router_samples(bot_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_router_samples_label ON router_samples(label_status, execution_status, created_at DESC);

-- +goose Down
DROP INDEX IF EXISTS idx_router_samples_label;
DROP INDEX IF EXISTS idx_router_samples_bot_time;
DROP TABLE IF EXISTS router_samples;
