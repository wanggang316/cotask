-- cotask: 1:N project resources (git repositories with optional cone sparse
-- checkout paths and per-user/per-daemon local directories with worktree or
-- in-place execution mode). Backfills existing projects.repo_url and
-- project_repos rows cleanly with explicit ASCII whitespace normalization.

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
        (kind = 'local_directory' AND user_id IS NOT NULL AND daemon_id IS NOT NULL AND TRIM(daemon_id, ' ' || char(9) || char(10) || char(11) || char(12) || char(13)) <> '' AND repo_url = '')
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
INSERT INTO project_resources (
    id, project_id, kind, name, repo_url, base_branch, sparse_paths,
    user_id, daemon_id, local_path, execution_mode, is_primary, position, created_at, updated_at
)
SELECT
    'res-git-' || id,
    id,
    'git_repo',
    'primary',
    TRIM(COALESCE(repo_url, ''), ' ' || char(9) || char(10) || char(11) || char(12) || char(13)),
    TRIM(COALESCE(repo_branch, ''), ' ' || char(9) || char(10) || char(11) || char(12) || char(13)),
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
 WHERE TRIM(COALESCE(repo_url, ''), ' ' || char(9) || char(10) || char(11) || char(12) || char(13)) <> ''
   AND NOT EXISTS (
       SELECT 1 FROM project_resources pr
        WHERE pr.id = 'res-git-' || projects.id
           OR (pr.project_id = projects.id AND pr.kind = 'git_repo' AND pr.is_primary = 1)
   );

-- Normalize legacy projects.repo_url / repo_branch whitespace for backfilled rows.
UPDATE projects
   SET repo_url    = TRIM(COALESCE(repo_url, ''), ' ' || char(9) || char(10) || char(11) || char(12) || char(13)),
       repo_branch = TRIM(COALESCE(repo_branch, ''), ' ' || char(9) || char(10) || char(11) || char(12) || char(13))
 WHERE repo_url <> TRIM(COALESCE(repo_url, ''), ' ' || char(9) || char(10) || char(11) || char(12) || char(13))
    OR COALESCE(repo_branch, '') <> TRIM(COALESCE(repo_branch, ''), ' ' || char(9) || char(10) || char(11) || char(12) || char(13));

-- Backfill existing per-user/per-daemon project_repos rows deterministically.
-- When whitespace-padded daemon_id values collide after normalization, the exact
-- unpadded row wins is_primary = 1 and any extra rows are preserved as
-- non-primary entries in deterministic order instead of being dropped silently.
WITH normalized AS (
    SELECT
        project_id,
        user_id,
        daemon_id AS raw_daemon_id,
        TRIM(COALESCE(daemon_id, ''), ' ' || char(9) || char(10) || char(11) || char(12) || char(13)) AS norm_daemon_id,
        TRIM(COALESCE(root, ''), ' ' || char(9) || char(10) || char(11) || char(12) || char(13)) AS norm_root,
        TRIM(COALESCE(base_branch, ''), ' ' || char(9) || char(10) || char(11) || char(12) || char(13)) AS norm_branch
      FROM project_repos
     WHERE TRIM(COALESCE(root, ''), ' ' || char(9) || char(10) || char(11) || char(12) || char(13)) <> ''
       AND TRIM(COALESCE(daemon_id, ''), ' ' || char(9) || char(10) || char(11) || char(12) || char(13)) <> ''
),
ranked AS (
    SELECT
        project_id,
        user_id,
        raw_daemon_id,
        norm_daemon_id,
        norm_root,
        norm_branch,
        ROW_NUMBER() OVER (
            PARTITION BY project_id, user_id, norm_daemon_id
            ORDER BY CASE WHEN raw_daemon_id = norm_daemon_id THEN 0 ELSE 1 END,
                     raw_daemon_id ASC,
                     norm_root ASC
        ) AS rn
      FROM normalized
)
INSERT INTO project_resources (
    id, project_id, kind, name, repo_url, base_branch, sparse_paths,
    user_id, daemon_id, local_path, execution_mode, is_primary, position, created_at, updated_at
)
SELECT
    'res-local-' || hex(project_id) || '-' || hex(user_id) || '-' || hex(norm_daemon_id) ||
        CASE WHEN rn = 1 THEN '' ELSE '-' || rn END,
    project_id,
    'local_directory',
    CASE WHEN rn = 1 THEN 'local' ELSE 'local-' || rn END,
    '',
    norm_branch,
    '[]',
    user_id,
    norm_daemon_id,
    norm_root,
    'worktree',
    CASE WHEN rn = 1 THEN 1 ELSE 0 END,
    rn - 1,
    strftime('%Y-%m-%dT%H:%M:%SZ', 'now'),
    strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
  FROM ranked
 WHERE NOT EXISTS (
     SELECT 1 FROM project_resources pr
      WHERE pr.id = 'res-local-' || hex(ranked.project_id) || '-' || hex(ranked.user_id) || '-' || hex(ranked.norm_daemon_id) ||
            CASE WHEN ranked.rn = 1 THEN '' ELSE '-' || ranked.rn END
 );

-- Reconcile legacy project_repos keys with the normalized primary local_directory rows.
DELETE FROM project_repos;

INSERT INTO project_repos (project_id, user_id, daemon_id, root, base_branch)
SELECT project_id, user_id, daemon_id, local_path, base_branch
  FROM project_resources
 WHERE kind = 'local_directory' AND is_primary = 1;
