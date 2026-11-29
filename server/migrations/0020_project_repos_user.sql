-- cotask: the repository path of a project is on the machine of one user.
--
-- project_repos was keyed by (project_id, daemon_id). Since 0014 a daemon id
-- names a machine only with its user, so two users who send the same daemon
-- id shared one path, and each overwrote the path of the other. The key now
-- has the user.
--
-- An existing path goes to each member of the team of the project who has a
-- runtime with its daemon id: these users used the path before. A path that
-- no such user has is dropped, because no job of the project can go to its
-- machine.

BEGIN;

CREATE TABLE project_repos_new (
    project_id  TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    daemon_id   TEXT NOT NULL,
    root        TEXT NOT NULL,
    base_branch TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (project_id, user_id, daemon_id)
);
INSERT INTO project_repos_new (project_id, user_id, daemon_id, root, base_branch)
SELECT DISTINCT pr.project_id, r.user_id, pr.daemon_id, pr.root, pr.base_branch
  FROM project_repos pr
  JOIN projects p ON p.id = pr.project_id
  JOIN runtimes r ON r.daemon_id = pr.daemon_id
  JOIN members m ON m.team_id = p.team_id AND m.user_id = r.user_id;
DROP TABLE project_repos;
ALTER TABLE project_repos_new RENAME TO project_repos;

COMMIT;
