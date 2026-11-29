-- cotask: an agent belongs to a user in one team, and a runtime is unique for
-- its user.
--
-- agents.team_id is the team where the agent works. An existing agent goes
-- to the oldest team of its user (the team of the migration of teams), or to
-- the oldest team when its user is in no team. A deleted team leaves its
-- agents without a team: they are archived first, and their jobs stay.
--
-- agents.visibility: "private" (default) lets only the owner bind the agent;
-- "team" lets the owners and admins of the team bind it too.
--
-- runtimes were unique by (daemon_id, provider): a second user who sent the
-- daemon id of another user took over that runtime. The key now has the
-- user. SQLite cannot drop a UNIQUE constraint, so the table is copied, with
-- foreign keys off as the SQLite documentation tells for this change.
--
-- The values of agents.custom_env are encrypted by the server at its start
-- (COTASK_SECRETS_KEY), not by this file: SQL has no key.

PRAGMA foreign_keys = OFF;

BEGIN;

ALTER TABLE agents ADD COLUMN team_id TEXT REFERENCES teams(id) ON DELETE SET NULL;
ALTER TABLE agents ADD COLUMN visibility TEXT NOT NULL DEFAULT 'private'
    CHECK (visibility IN ('private', 'team'));

UPDATE agents SET team_id = COALESCE(
    (SELECT m.team_id FROM members m JOIN teams t ON t.id = m.team_id
      WHERE m.user_id = agents.user_id ORDER BY t.created_at, t.id LIMIT 1),
    (SELECT id FROM teams ORDER BY created_at, id LIMIT 1));

CREATE INDEX idx_agents_team ON agents(team_id, user_id);

CREATE TABLE runtimes_new (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    daemon_id    TEXT NOT NULL,                  -- stable machine id
    name         TEXT NOT NULL DEFAULT '',       -- device name
    provider     TEXT NOT NULL,                  -- claude | codex | cursor | opencode
    version      TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL DEFAULT 'offline',-- online | offline
    last_seen_at TEXT,
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL,
    UNIQUE(user_id, daemon_id, provider)
);
INSERT INTO runtimes_new (id, user_id, daemon_id, name, provider, version, status, last_seen_at, created_at, updated_at)
SELECT id, user_id, daemon_id, name, provider, version, status, last_seen_at, created_at, updated_at FROM runtimes;
DROP TABLE runtimes;
ALTER TABLE runtimes_new RENAME TO runtimes;
CREATE INDEX idx_runtimes_daemon ON runtimes(daemon_id);

COMMIT;

PRAGMA foreign_keys = ON;
