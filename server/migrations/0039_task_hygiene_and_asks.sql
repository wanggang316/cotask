-- cotask: optimistic concurrency version, explicit done-means, external waiting
-- state with stale-wait checkback tracking, and forced close reason on tasks.

ALTER TABLE tasks ADD COLUMN version INTEGER NOT NULL DEFAULT 1;
ALTER TABLE tasks ADD COLUMN done_means TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN waiting_note TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN waiting_since TEXT;
ALTER TABLE tasks ADD COLUMN waiting_checked_at TEXT;
ALTER TABLE tasks ADD COLUMN close_reason TEXT NOT NULL DEFAULT '';
