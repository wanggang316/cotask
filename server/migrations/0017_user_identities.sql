-- cotask: sign-in with Google. A user can have no password: such a user
-- signs in only with a linked identity. A user has the URL of an avatar.
-- An identity links the account of a provider (the subject) to one user.
--
-- SQLite cannot drop the NOT NULL constraint of a column, so this migration
-- copies the table of users. Foreign keys are off while the table is copied,
-- as the SQLite documentation tells for this change.

PRAGMA foreign_keys = OFF;

BEGIN;

CREATE TABLE users_new (
    id            TEXT PRIMARY KEY,
    email         TEXT NOT NULL UNIQUE,
    name          TEXT NOT NULL DEFAULT '',
    password_hash TEXT,
    avatar_url    TEXT NOT NULL DEFAULT '',
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL
);
INSERT INTO users_new (id, email, name, password_hash, created_at, updated_at)
SELECT id, email, name, NULLIF(password_hash, ''), created_at, updated_at FROM users;
DROP TABLE users;
ALTER TABLE users_new RENAME TO users;

CREATE TABLE user_identities (
    provider   TEXT NOT NULL,
    subject    TEXT NOT NULL,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    email      TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    UNIQUE (provider, subject)
);
CREATE INDEX idx_user_identities_user ON user_identities(user_id);

COMMIT;

PRAGMA foreign_keys = ON;
