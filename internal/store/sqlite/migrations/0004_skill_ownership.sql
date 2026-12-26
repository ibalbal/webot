-- +goose Up

-- The old schema never recorded a skill creator. A bot override is not proof
-- of ownership. Keep exactly one copy of private configuration under the first
-- administrator, falling back to a sole user. Without either, NULL ownership
-- quarantines legacy private records until an operator can assign them.
CREATE TEMP TABLE legacy_skill_owner AS
SELECT COALESCE(
    (SELECT id FROM users WHERE role IN ('superadmin', 'admin') ORDER BY created_at, rowid LIMIT 1),
    (SELECT MIN(id) FROM users HAVING COUNT(*) = 1)
) AS id;

-- Rebuild both sides of the FK to remove the old database-wide UNIQUE(slug).
ALTER TABLE bot_skills RENAME TO legacy_bot_skills;
ALTER TABLE skills RENAME TO legacy_skills;
DROP INDEX idx_skills_sort;

CREATE TABLE skills (
    id               TEXT PRIMARY KEY,
    slug             TEXT NOT NULL,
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
    updated_at       INTEGER NOT NULL DEFAULT (unixepoch()),
    owner_id         TEXT REFERENCES users(id) ON DELETE CASCADE,
    UNIQUE (owner_id, slug)
);
CREATE UNIQUE INDEX idx_skills_builtin_slug ON skills(slug) WHERE skill_type = 'builtin' AND owner_id IS NULL;
CREATE INDEX idx_skills_sort ON skills(sort_order, created_at);

CREATE TABLE bot_skills (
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

INSERT INTO skills
SELECT s.*, CASE WHEN s.skill_type = 'builtin' AND s.id IN ('builtin-ai-chat', 'builtin-ai-control')
                 THEN NULL ELSE (SELECT id FROM legacy_skill_owner) END
FROM legacy_skills s;

-- Keep overrides only for skills the bot can still use.
INSERT INTO bot_skills
SELECT bs.* FROM legacy_bot_skills bs
JOIN skills s ON s.id = bs.skill_id JOIN bots b ON b.id = bs.bot_id
WHERE s.owner_id = b.user_id OR (s.owner_id IS NULL AND s.skill_type = 'builtin'
    AND s.id IN ('builtin-ai-chat', 'builtin-ai-control'));

DROP TABLE legacy_bot_skills;
DROP TABLE legacy_skills;

ALTER TABLE redemption_codes ADD COLUMN owner_id TEXT REFERENCES users(id) ON DELETE CASCADE;
UPDATE redemption_codes SET owner_id = CASE
    WHEN bot_id = '' THEN (SELECT id FROM legacy_skill_owner)
    ELSE (SELECT u.id FROM bots b JOIN users u ON u.id = b.user_id WHERE b.id = redemption_codes.bot_id)
END;
CREATE INDEX idx_redemption_codes_owner ON redemption_codes(owner_id, created_at DESC);
DROP TABLE legacy_skill_owner;

-- +goose Down
-- Restoring the shared schema would expose private skills, allow duplicate
-- slugs to collide and make codes global again. Restore a pre-upgrade backup.
CREATE TEMP TABLE refuse_unsafe_shared_skills_rollback (restore_pre_upgrade_backup INTEGER CHECK (restore_pre_upgrade_backup = 1));
INSERT INTO refuse_unsafe_shared_skills_rollback VALUES (0);
