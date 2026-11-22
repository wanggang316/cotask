package store

import (
	"context"
	"strconv"

	"github.com/gump/cotask/server/internal/models"
)

// InstallationInput is what an event of GitHub says about an installation of
// the App. An empty or nil field keeps the stored value.
type InstallationInput struct {
	ID          int64
	Account     string
	AccountType string
	AvatarURL   string
	AllRepos    *bool
	Suspended   *bool
}

// UpsertInstallation stores an installation of the App.
func (s *Store) UpsertInstallation(ctx context.Context, in InstallationInput) error {
	now := nowStr()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO github_installations (id, account, account_type, avatar_url, all_repos, suspended, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   account      = CASE WHEN excluded.account      != '' THEN excluded.account      ELSE account      END,
		   account_type = CASE WHEN excluded.account_type != '' THEN excluded.account_type ELSE account_type END,
		   avatar_url   = CASE WHEN excluded.avatar_url   != '' THEN excluded.avatar_url   ELSE avatar_url   END,
		   all_repos    = COALESCE(?, all_repos),
		   suspended    = COALESCE(?, suspended),
		   updated_at   = excluded.updated_at`,
		in.ID, in.Account, in.AccountType, in.AvatarURL, in.AllRepos != nil && *in.AllRepos, in.Suspended != nil && *in.Suspended, now, now,
		in.AllRepos, in.Suspended)
	return err
}

// SetInstallationRepos replaces the repositories of an installation.
func (s *Store) SetInstallationRepos(ctx context.Context, id int64, repos []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM github_installation_repos WHERE installation_id = ?`, id); err != nil {
		return err
	}
	for _, repo := range repos {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO github_installation_repos (installation_id, repo) VALUES (?, ?)`, id, repo); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ChangeInstallationRepos adds and removes repositories of an installation.
func (s *Store) ChangeInstallationRepos(ctx context.Context, id int64, added, removed []string) error {
	for _, repo := range added {
		if _, err := s.db.ExecContext(ctx,
			`INSERT OR IGNORE INTO github_installation_repos (installation_id, repo) VALUES (?, ?)`, id, repo); err != nil {
			return err
		}
	}
	for _, repo := range removed {
		if _, err := s.db.ExecContext(ctx,
			`DELETE FROM github_installation_repos WHERE installation_id = ? AND repo = ?`, id, repo); err != nil {
			return err
		}
	}
	return nil
}

// DeleteInstallation removes an installation and its repositories.
func (s *Store) DeleteInstallation(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM github_installations WHERE id = ?`, id)
	return err
}

// ListInstallations returns the installations of the App, by account.
func (s *Store) ListInstallations(ctx context.Context) ([]models.GitHubInstallation, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, account, account_type, avatar_url, all_repos, suspended, created_at, updated_at
		   FROM github_installations ORDER BY account COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	out := []models.GitHubInstallation{}
	for rows.Next() {
		var in models.GitHubInstallation
		var created, updated string
		if err := rows.Scan(&in.ID, &in.Account, &in.AccountType, &in.AvatarURL, &in.AllRepos, &in.Suspended, &created, &updated); err != nil {
			rows.Close()
			return nil, err
		}
		in.CreatedAt, in.UpdatedAt = parseTime(created), parseTime(updated)
		in.Repos = []string{}
		in.ManageURL = "https://github.com/settings/installations/" + strconv.FormatInt(in.ID, 10)
		if in.AccountType == "Organization" {
			in.ManageURL = "https://github.com/organizations/" + in.Account + "/settings/installations/" + strconv.FormatInt(in.ID, 10)
		}
		out = append(out, in)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		repos, err := s.db.QueryContext(ctx,
			`SELECT repo FROM github_installation_repos WHERE installation_id = ? ORDER BY repo`, out[i].ID)
		if err != nil {
			return nil, err
		}
		for repos.Next() {
			var repo string
			if err := repos.Scan(&repo); err != nil {
				repos.Close()
				return nil, err
			}
			out[i].Repos = append(out[i].Repos, repo)
		}
		repos.Close()
		if err := repos.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}
