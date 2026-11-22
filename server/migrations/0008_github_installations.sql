-- cotask: installations of the GitHub App. The events of the App keep them
-- current; the server does not ask GitHub.
CREATE TABLE IF NOT EXISTS github_installations (
    id           INTEGER PRIMARY KEY,        -- the installation id of GitHub
    account      TEXT NOT NULL DEFAULT '',   -- login of the user or organization
    account_type TEXT NOT NULL DEFAULT '',   -- User | Organization
    avatar_url   TEXT NOT NULL DEFAULT '',
    all_repos    INTEGER NOT NULL DEFAULT 0, -- access to all repositories of the account
    suspended    INTEGER NOT NULL DEFAULT 0,
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS github_installation_repos (
    installation_id INTEGER NOT NULL REFERENCES github_installations(id) ON DELETE CASCADE,
    repo            TEXT NOT NULL COLLATE NOCASE, -- owner/name
    PRIMARY KEY (installation_id, repo)
);
