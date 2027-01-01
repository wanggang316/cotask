-- cotask: 1:N project resources (git repositories with optional cone sparse
-- checkout paths and per-user/per-daemon local directories with worktree or
-- in-place execution mode). Backfills existing projects.repo_url and
-- project_repos rows.

CREATE TABLE IF NOT EXISTS project_resources (
    id             TEXT PRIMARY KEY,
    project_id     TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    kind           TEXT NOT NULL CHECK (kind IN ('git_repo', 'local_directory')),
    name           TEXT NOT NULL,
    repo_url       TEXT NOT NULL DEFAULT '',
    base_branch    TEXT NOT NULL DEFAULT '',
    sparse_paths   TEXT NOT NULL DEFAULT '[]',
    user_id        TEXT REFERENCES users(id) ON DELETE CASCADE,
    daemon_id      TEXT,
    local_path     TEXT NOT NULL DEFAULT '',
    execution_mode TEXT NOT NULL DEFAULT 'worktree' CHECK (execution_mode IN ('worktree', 'in_place')),
    is_primary     INTEGER NOT NULL DEFAULT 0 CHECK (is_primary IN (0, 1)),
    position       INTEGER NOT NULL DEFAULT 0,
    created_at     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    CHECK (
        (kind = 'git_repo' AND user_id IS NULL AND daemon_id IS NULL AND local_path = '' AND execution_mode = 'worktree')
        OR
        (kind = 'local_directory' AND user_id IS NOT NULL AND daemon_id IS NOT NULL AND TRIM(daemon_id) <> '' AND repo_url = '')
    )
);

CREATE INDEX IF NOT EXISTS idx_project_resources_order
    ON project_resources (project_id, position, id);

CREATE INDEX IF NOT EXISTS idx_project_resources_local_scope
    ON project_resources (project_id, user_id, daemon_id)
    WHERE kind = 'local_directory';

CREATE UNIQUE INDEX IF NOT EXISTS uq_project_resources_primary_git
    ON project_resources (project_id)
    WHERE kind = 'git_repo' AND is_primary = 1;

CREATE UNIQUE INDEX IF NOT EXISTS uq_project_resources_primary_local
    ON project_resources (project_id, user_id, daemon_id)
    WHERE kind = 'local_directory' AND is_primary = 1;

-- Backfill existing project repo_url entries as primary git_repo resources.
INSERT OR IGNORE INTO project_resources (
    id, project_id, kind, name, repo_url, base_branch, sparse_paths,
    user_id, daemon_id, local_path, execution_mode, is_primary, position, created_at, updated_at
)
SELECT
    'res-git-' || id,
    id,
    'git_repo',
    'primary',
    TRIM(repo_url),
    TRIM(repo_branch),
    '[]',
    NULL,
    NULL,
    '',
    'worktree',
    1,
    0,
    created_at,
    updated_at
  FROM projects
 WHERE TRIM(repo_url) <> '';

-- Backfill existing per-user/per-daemon project_repos rows as primary local_directory resources.
INSERT OR IGNORE INTO project_resources (
    id, project_id, kind, name, repo_url, base_branch, sparse_paths,
    user_id, daemon_id, local_path, execution_mode, is_primary, position, created_at, updated_at
)
SELECT
    'res-local-' || hex(project_id) || '-' || hex(user_id) || '-' || hex(daemon_id),
    project_id,
    'local_directory',
    'local',
    '',
    TRIM(base_branch),
    '[]',
    user_id,
    TRIM(daemon_id),
    TRIM(root),
    'worktree',
    1,
    0,
    strftime('%Y-%m-%dT%H:%M:%SZ', 'now'),
    strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
  FROM project_repos
 WHERE TRIM(root) <> '' AND TRIM(daemon_id) <> '';
