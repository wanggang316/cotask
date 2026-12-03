-- cotask: the inbox. A notification tells a person about the activity of a
-- task that they follow. A person has at most one notification for a task:
-- new activity updates it, makes it unread again and brings it back when it
-- was deleted or snoozed.

CREATE TABLE IF NOT EXISTS notifications (
    id             TEXT PRIMARY KEY,
    team_id        TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    user_id        TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    task_id        TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    -- needs_input | comment | assigned | completed | canceled | pull_request | subtask
    type           TEXT NOT NULL,
    actor_kind     TEXT NOT NULL DEFAULT 'system', -- user | agent | system
    actor_id       TEXT NOT NULL DEFAULT '',       -- a user or an agent
    actor_name     TEXT NOT NULL DEFAULT '',
    text           TEXT NOT NULL DEFAULT '',
    created_at     TEXT NOT NULL,                  -- of the latest activity
    -- The time the notification shows at: the latest activity, or the end of
    -- a snooze. A notification with sort_at in the future is snoozed.
    sort_at        TEXT NOT NULL,
    snoozed_until  TEXT,
    read_at        TEXT,
    archived_at    TEXT,                           -- deleted from the inbox
    UNIQUE(user_id, task_id)
);
CREATE INDEX IF NOT EXISTS idx_notifications_inbox ON notifications(user_id, team_id, sort_at);

-- A person follows a task when they created it, are its assignee or wrote in
-- its room. A row here overrides that: subscribed 1 follows the task, 0 does
-- not.
CREATE TABLE IF NOT EXISTS task_subscriptions (
    task_id    TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    subscribed INTEGER NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (task_id, user_id)
);
