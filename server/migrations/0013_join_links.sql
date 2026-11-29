-- cotask: join links. A person who has the link of a team joins it with the
-- role of the link. The code is the secret of the link: 128 random bits or
-- more. A link is valid until it expires, is used up or is disabled.
--
-- expires_at is in the fixed-width form of the store, so that the server can
-- compare it with the time as text.

CREATE TABLE join_links (
    id          TEXT PRIMARY KEY,
    team_id     TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    code        TEXT NOT NULL UNIQUE,
    role        TEXT NOT NULL CHECK (role IN ('admin', 'member')),
    created_by  TEXT REFERENCES users(id) ON DELETE SET NULL,
    expires_at  TEXT,
    max_uses    INTEGER CHECK (max_uses IS NULL OR max_uses > 0),
    use_count   INTEGER NOT NULL DEFAULT 0,
    disabled_at TEXT,
    created_at  TEXT NOT NULL
);
CREATE INDEX idx_join_links_team ON join_links(team_id);
