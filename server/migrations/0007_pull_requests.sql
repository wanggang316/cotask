-- cotask: pull requests of tasks. A webhook of GitHub keeps them current.
CREATE TABLE IF NOT EXISTS pull_requests (
    id         TEXT PRIMARY KEY,
    task_id    TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    repo       TEXT NOT NULL,              -- owner/name
    number     INTEGER NOT NULL,
    url        TEXT NOT NULL,
    title      TEXT NOT NULL DEFAULT '',
    state      TEXT NOT NULL DEFAULT 'open', -- open | closed | merged
    draft      INTEGER NOT NULL DEFAULT 0,
    head_ref   TEXT NOT NULL DEFAULT '',
    base_ref   TEXT NOT NULL DEFAULT '',
    head_sha   TEXT NOT NULL DEFAULT '',
    additions  INTEGER NOT NULL DEFAULT 0,
    deletions  INTEGER NOT NULL DEFAULT 0,
    -- live is 1 after a webhook event: the state is current. A pull request
    -- that only a delivery named has a link and no live state.
    live       INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(repo, number)
);
CREATE INDEX IF NOT EXISTS idx_pull_requests_task ON pull_requests(task_id);
CREATE INDEX IF NOT EXISTS idx_pull_requests_sha ON pull_requests(head_sha);

-- The checks of the head commit of a pull request, one row for each check.
CREATE TABLE IF NOT EXISTS pull_request_checks (
    pull_request_id TEXT NOT NULL REFERENCES pull_requests(id) ON DELETE CASCADE,
    sha             TEXT NOT NULL,
    name            TEXT NOT NULL,
    status          TEXT NOT NULL,         -- pending | success | failure
    PRIMARY KEY (pull_request_id, sha, name)
);
