-- cotask: push notifications on iOS. A device of a person registers its APNs
-- token; a needs-input notification queues a push in the same transaction,
-- and a worker sends it after the commit. See docs/plans/ios-push.md.

CREATE TABLE IF NOT EXISTS push_devices (
    token       TEXT PRIMARY KEY,                -- APNs device token, hex
    user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    environment TEXT NOT NULL,                   -- development | production
    bundle_id   TEXT NOT NULL DEFAULT '',
    created_at  TEXT NOT NULL,
    updated_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_push_devices_user ON push_devices(user_id);

CREATE TABLE IF NOT EXISTS push_outbox (
    id              TEXT PRIMARY KEY,
    user_id         TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    team_id         TEXT NOT NULL,
    task_id         TEXT NOT NULL,
    notification_id TEXT NOT NULL DEFAULT '',
    title           TEXT NOT NULL,
    body            TEXT NOT NULL,
    attempts        INTEGER NOT NULL DEFAULT 0,
    next_at         TEXT NOT NULL,               -- not sent before this time
    created_at      TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_push_outbox_next ON push_outbox(next_at);
