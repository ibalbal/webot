-- +goose Up

-- WeBot v2 clean SQLite schema

CREATE TABLE IF NOT EXISTS users (
    id            TEXT PRIMARY KEY,
    username      TEXT NOT NULL UNIQUE,
    email         TEXT NOT NULL DEFAULT '',
    display_name  TEXT NOT NULL DEFAULT '',
    password_hash TEXT NOT NULL DEFAULT '',
    role          TEXT NOT NULL DEFAULT 'member',
    status        TEXT NOT NULL DEFAULT 'active',
    created_at    INTEGER NOT NULL DEFAULT (unixepoch()),
    updated_at    INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE INDEX IF NOT EXISTS idx_users_email ON users(email) WHERE email != '';

CREATE TABLE IF NOT EXISTS sessions (
    token      TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL,
    created_at INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(user_id);

CREATE TABLE IF NOT EXISTS credentials (
    id               TEXT PRIMARY KEY,
    user_id          TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name             TEXT NOT NULL DEFAULT 'Passkey',
    public_key       BLOB NOT NULL,
    attestation_type TEXT NOT NULL DEFAULT '',
    transport        TEXT NOT NULL DEFAULT '[]',
    sign_count       INTEGER NOT NULL DEFAULT 0,
    backup_eligible  INTEGER NOT NULL DEFAULT 0,
    backup_state     INTEGER NOT NULL DEFAULT 0,
    created_at       INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE INDEX IF NOT EXISTS idx_credentials_user ON credentials(user_id);

CREATE TABLE IF NOT EXISTS system_config (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL DEFAULT '',
    updated_at INTEGER NOT NULL DEFAULT (unixepoch())
);

CREATE TABLE IF NOT EXISTS bots (
    id                 TEXT PRIMARY KEY,
    user_id            TEXT NOT NULL,
    provider           TEXT NOT NULL DEFAULT 'ilink',
    provider_id        TEXT NOT NULL DEFAULT '',
    name               TEXT NOT NULL DEFAULT '',
    display_name       TEXT NOT NULL DEFAULT '',
    credentials        TEXT NOT NULL DEFAULT '{}',
    sync_state         TEXT NOT NULL DEFAULT '{}',
    status             TEXT NOT NULL DEFAULT 'disconnected',
    ai_enabled         INTEGER NOT NULL DEFAULT 0,
    ai_model           TEXT NOT NULL DEFAULT '',
    ai_control_enabled INTEGER NOT NULL DEFAULT 0,
    menu_header        TEXT NOT NULL DEFAULT '',
    menu_footer        TEXT NOT NULL DEFAULT '',
    fallback_mode      TEXT NOT NULL DEFAULT 'ai',
    fallback_reply     TEXT NOT NULL DEFAULT '',
    msg_count          INTEGER NOT NULL DEFAULT 0,
    last_msg_at        INTEGER,
    reminder_hours     INTEGER NOT NULL DEFAULT 0,
    last_reminded_at   INTEGER,
    created_at         INTEGER NOT NULL DEFAULT (unixepoch()),
    updated_at         INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE INDEX IF NOT EXISTS idx_bots_user ON bots(user_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_bots_provider_id ON bots(provider, provider_id) WHERE provider_id != '';

CREATE TABLE IF NOT EXISTS messages (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    bot_id         TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
    direction      TEXT NOT NULL,
    seq            INTEGER,
    message_id     INTEGER,
    from_user_id   TEXT NOT NULL DEFAULT '',
    to_user_id     TEXT NOT NULL DEFAULT '',
    client_id      TEXT NOT NULL DEFAULT '',
    create_time_ms INTEGER,
    update_time_ms INTEGER,
    delete_time_ms INTEGER,
    session_id     TEXT NOT NULL DEFAULT '',
    group_id       TEXT NOT NULL DEFAULT '',
    message_type   INTEGER NOT NULL DEFAULT 0,
    message_state  INTEGER NOT NULL DEFAULT 0,
    item_list      TEXT NOT NULL DEFAULT '[]',
    context_token  TEXT NOT NULL DEFAULT '',
    media_status   TEXT NOT NULL DEFAULT '',
    media_keys     TEXT NOT NULL DEFAULT '{}',
    raw            TEXT,
    processed_at   INTEGER,
    created_at     INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE INDEX IF NOT EXISTS idx_messages_bot ON messages(bot_id, id);
CREATE INDEX IF NOT EXISTS idx_messages_seq ON messages(bot_id, seq) WHERE seq IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_messages_from ON messages(bot_id, from_user_id) WHERE from_user_id != '';
CREATE UNIQUE INDEX IF NOT EXISTS idx_messages_bot_msgid ON messages(bot_id, message_id) WHERE message_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_messages_unprocessed ON messages(bot_id, id) WHERE direction = 'inbound' AND processed_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_messages_context_24h ON messages(bot_id, direction, from_user_id, created_at) WHERE context_token != '';

CREATE TABLE IF NOT EXISTS send_jobs (
    id              TEXT PRIMARY KEY,
    installation_id TEXT NOT NULL DEFAULT '',
    bot_id          TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
    key_hash        TEXT NOT NULL,
    fingerprint     TEXT NOT NULL,
    payload         TEXT NOT NULL,
    status          TEXT NOT NULL CHECK(status IN ('queued','preparing','sending','accepted','failed','unknown')),
    owner           TEXT NOT NULL DEFAULT '',
    attempts        INTEGER NOT NULL DEFAULT 0,
    http_status     INTEGER NOT NULL DEFAULT 0,
    response        TEXT NOT NULL DEFAULT '{}',
    created_at      BIGINT NOT NULL,
    available_at    BIGINT NOT NULL,
    expires_at      BIGINT NOT NULL,
    lease_until     BIGINT NOT NULL DEFAULT 0,
    updated_at      BIGINT NOT NULL,
    UNIQUE(installation_id, key_hash)
);
CREATE INDEX IF NOT EXISTS send_jobs_due ON send_jobs(status, available_at);
CREATE INDEX IF NOT EXISTS send_jobs_recovery ON send_jobs(status, lease_until);
CREATE INDEX IF NOT EXISTS send_jobs_retention ON send_jobs(updated_at);
CREATE UNIQUE INDEX IF NOT EXISTS send_jobs_active_bot ON send_jobs(bot_id) WHERE status IN ('preparing','sending');
CREATE INDEX IF NOT EXISTS send_jobs_bot_recent ON send_jobs(bot_id, created_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS bot_send_limits (
    bot_id        TEXT PRIMARY KEY REFERENCES bots(id) ON DELETE CASCADE,
    tokens        REAL NOT NULL,
    updated_at_ms BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS ai_control_state (
    id      INTEGER PRIMARY KEY CHECK(id=1),
    version BIGINT NOT NULL,
    payload TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS skills (
    id               TEXT PRIMARY KEY,
    slug             TEXT NOT NULL UNIQUE,
    name             TEXT NOT NULL,
    category         TEXT NOT NULL DEFAULT '',
    description      TEXT NOT NULL DEFAULT '',
    usage_hint       TEXT NOT NULL DEFAULT '',
    triggers_json    TEXT NOT NULL DEFAULT '[]',
    skill_type       TEXT NOT NULL DEFAULT 'http',
    config_json      TEXT NOT NULL DEFAULT '{}',
    access_level     TEXT NOT NULL DEFAULT 'all',
    daily_free_limit INTEGER NOT NULL DEFAULT 0,
    vip_daily_limit  INTEGER NOT NULL DEFAULT 0,
    cost_points      INTEGER NOT NULL DEFAULT 0,
    deny_reply       TEXT NOT NULL DEFAULT '',
    require_query    INTEGER NOT NULL DEFAULT 0,
    sort_order       INTEGER NOT NULL DEFAULT 0,
    enabled          INTEGER NOT NULL DEFAULT 1,
    show_in_menu     INTEGER NOT NULL DEFAULT 1,
    created_at       INTEGER NOT NULL DEFAULT (unixepoch()),
    updated_at       INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE INDEX IF NOT EXISTS idx_skills_sort ON skills(sort_order, created_at);

CREATE TABLE IF NOT EXISTS bot_skills (
    bot_id           TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
    skill_id         TEXT NOT NULL REFERENCES skills(id) ON DELETE CASCADE,
    enabled          INTEGER,
    show_in_menu     INTEGER,
    sort_order       INTEGER,
    daily_free_limit INTEGER,
    vip_daily_limit  INTEGER,
    cost_points      INTEGER,
    updated_at       INTEGER NOT NULL DEFAULT (unixepoch()),
    PRIMARY KEY (bot_id, skill_id)
);

CREATE TABLE IF NOT EXISTS bot_customers (
    id             TEXT PRIMARY KEY,
    bot_id         TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
    sender_id      TEXT NOT NULL,
    remark         TEXT NOT NULL DEFAULT '',
    plan           TEXT NOT NULL DEFAULT 'free',
    vip_expires_at INTEGER NOT NULL DEFAULT 0,
    points         INTEGER NOT NULL DEFAULT 0,
    blocked        INTEGER NOT NULL DEFAULT 0,
    first_seen_at  INTEGER NOT NULL DEFAULT (unixepoch()),
    last_active_at INTEGER NOT NULL DEFAULT (unixepoch()),
    UNIQUE(bot_id, sender_id)
);
CREATE INDEX IF NOT EXISTS idx_bot_customers_bot ON bot_customers(bot_id, last_active_at DESC);

CREATE TABLE IF NOT EXISTS redemption_codes (
    id           TEXT PRIMARY KEY,
    bot_id       TEXT NOT NULL DEFAULT '',
    code         TEXT NOT NULL UNIQUE,
    reward_type  TEXT NOT NULL,
    reward_value INTEGER NOT NULL,
    max_uses     INTEGER NOT NULL DEFAULT 1,
    used_count   INTEGER NOT NULL DEFAULT 0,
    expires_at   INTEGER NOT NULL DEFAULT 0,
    note         TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE INDEX IF NOT EXISTS idx_redemption_codes_bot ON redemption_codes(bot_id, created_at DESC);

CREATE TABLE IF NOT EXISTS skill_usage_logs (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    bot_id        TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
    customer_id   TEXT NOT NULL DEFAULT '',
    skill_id      TEXT NOT NULL DEFAULT '',
    skill_slug    TEXT NOT NULL DEFAULT '',
    trigger_text  TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL DEFAULT 'ok',
    billed_type   TEXT NOT NULL DEFAULT 'free',
    cost_points   INTEGER NOT NULL DEFAULT 0,
    latency_ms    INTEGER NOT NULL DEFAULT 0,
    error_message TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE INDEX IF NOT EXISTS idx_skill_usage_lookup ON skill_usage_logs(bot_id, customer_id, skill_id, created_at);
CREATE INDEX IF NOT EXISTS idx_skill_usage_bot_time ON skill_usage_logs(bot_id, created_at DESC);

-- +goose Down
DROP TABLE IF EXISTS skill_usage_logs;
DROP TABLE IF EXISTS redemption_codes;
DROP TABLE IF EXISTS bot_customers;
DROP TABLE IF EXISTS bot_skills;
DROP TABLE IF EXISTS skills;
DROP TABLE IF EXISTS ai_control_state;
DROP TABLE IF EXISTS bot_send_limits;
DROP TABLE IF EXISTS send_jobs;
DROP TABLE IF EXISTS messages;
DROP TABLE IF EXISTS bots;
DROP TABLE IF EXISTS system_config;
DROP TABLE IF EXISTS credentials;
DROP TABLE IF EXISTS sessions;
DROP TABLE IF EXISTS users;
