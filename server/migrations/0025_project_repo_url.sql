-- cotask: the GitHub repository of a project.
--
-- A project_repos row is the path of the repository on one machine. A project
-- can also name its repository by URL: a machine without a path then clones
-- it into its workspaces and makes the worktrees of the tasks from the clone.
-- repo_branch is the base branch; empty means the default branch of the
-- remote.
ALTER TABLE projects ADD COLUMN repo_url TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN repo_branch TEXT NOT NULL DEFAULT '';
