-- cotask: the name that a person gives a machine. The daemon reports the
-- device name of the machine each time it registers; a name here wins over it,
-- and the daemon does not change it. A machine is the daemon id of a user, as
-- in runtimes and machine_tokens.
CREATE TABLE IF NOT EXISTS machine_names (
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    daemon_id  TEXT NOT NULL,
    name       TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (user_id, daemon_id)
);
