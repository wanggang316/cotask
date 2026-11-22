-- cotask: machines connect with a credential that the server makes, not with
-- the password of a person.

-- A connect code is in the connect command that the web app shows. It works
-- one time and for a short time: the command stays in the history of a shell.
CREATE TABLE IF NOT EXISTS connect_codes (
    code_hash  TEXT PRIMARY KEY,                -- SHA-256 of the code
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    used_at    TEXT
);

-- The token of a machine: the CLI and the daemon of one machine send it. The
-- server gives it in exchange for a connect code. A machine has one token
-- that is not revoked.
CREATE TABLE IF NOT EXISTS machine_tokens (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash   TEXT NOT NULL UNIQUE,          -- SHA-256 of the token
    daemon_id    TEXT NOT NULL,                 -- the machine, as in runtimes
    name         TEXT NOT NULL DEFAULT '',      -- device name
    created_at   TEXT NOT NULL,
    last_used_at TEXT,
    revoked_at   TEXT
);

CREATE INDEX IF NOT EXISTS idx_machine_tokens_daemon ON machine_tokens(user_id, daemon_id);
