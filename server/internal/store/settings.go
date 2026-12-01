package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/gump/cotask/server/internal/models"
)

// NullStr is a tri-state for nullable string columns under PATCH semantics:
// Present=false leaves the column unchanged; Present=true with Value=nil sets
// it to NULL; Present=true with a non-nil Value sets that value.
type NullStr struct {
	Value   *string
	Present bool
}

// SettingsPatch carries a partial settings update. Nil non-nullable pointers
// and !Present nullable fields are left unchanged. Preferences, when non-nil,
// is shallow-merged into the stored JSON blob.
type SettingsPatch struct {
	Theme              *string
	DisplayName        *string
	ProfileDescription *string
	Language           NullStr
	Timezone           NullStr
	AvatarURL          NullStr
	Preferences        map[string]any
}

// rowQuerier is satisfied by both *sql.DB and *sql.Tx, letting getSettings run
// inside or outside a transaction.
type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// GetSettings returns the user's settings, or models.DefaultSettings when no
// row exists yet.
func (s *Store) GetSettings(ctx context.Context, userID string) (models.UserSettings, error) {
	return getSettings(ctx, s.db, userID)
}

func getSettings(ctx context.Context, q rowQuerier, userID string) (models.UserSettings, error) {
	row := q.QueryRowContext(ctx,
		`SELECT theme, language, timezone, display_name, avatar_url, profile_description, preferences, updated_at
		   FROM user_settings WHERE user_id = ?`, userID)
	var (
		theme, displayName, profile, prefs, updated string
		language, timezone, avatar                  sql.NullString
	)
	err := row.Scan(&theme, &language, &timezone, &displayName, &avatar, &profile, &prefs, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return models.DefaultSettings(), nil
	}
	if err != nil {
		return models.UserSettings{}, err
	}
	out := models.UserSettings{
		Theme:              theme,
		Language:           strPtr(language),
		Timezone:           strPtr(timezone),
		DisplayName:        displayName,
		AvatarURL:          strPtr(avatar),
		ProfileDescription: profile,
		Preferences:        map[string]any{},
		UpdatedAt:          parseTime(updated),
	}
	if prefs != "" {
		_ = json.Unmarshal([]byte(prefs), &out.Preferences)
		if out.Preferences == nil {
			out.Preferences = map[string]any{}
		}
	}
	return out, nil
}

// UpdateSettings applies a partial update, upserting the row. Preferences are
// shallow-merged onto the existing blob.
func (s *Store) UpdateSettings(ctx context.Context, userID string, patch SettingsPatch) (models.UserSettings, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return models.UserSettings{}, err
	}
	defer tx.Rollback()

	cur, err := getSettings(ctx, tx, userID)
	if err != nil {
		return models.UserSettings{}, err
	}

	if patch.Theme != nil {
		cur.Theme = *patch.Theme
	}
	if patch.DisplayName != nil {
		cur.DisplayName = *patch.DisplayName
	}
	if patch.ProfileDescription != nil {
		cur.ProfileDescription = *patch.ProfileDescription
	}
	if patch.Language.Present {
		cur.Language = patch.Language.Value
	}
	if patch.Timezone.Present {
		cur.Timezone = patch.Timezone.Value
	}
	if patch.AvatarURL.Present {
		cur.AvatarURL = patch.AvatarURL.Value
	}
	if patch.Preferences != nil {
		if cur.Preferences == nil {
			cur.Preferences = map[string]any{}
		}
		for k, v := range patch.Preferences {
			cur.Preferences[k] = v
		}
	}

	prefsJSON, err := json.Marshal(cur.Preferences)
	if err != nil {
		return models.UserSettings{}, err
	}
	now := nowStr()
	_, err = tx.ExecContext(ctx,
		`INSERT INTO user_settings
		   (user_id, theme, language, timezone, display_name, avatar_url, profile_description, preferences, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(user_id) DO UPDATE SET
		   theme=excluded.theme, language=excluded.language, timezone=excluded.timezone,
		   display_name=excluded.display_name, avatar_url=excluded.avatar_url,
		   profile_description=excluded.profile_description, preferences=excluded.preferences,
		   updated_at=excluded.updated_at`,
		userID, cur.Theme, nullStr(cur.Language), nullStr(cur.Timezone), cur.DisplayName,
		nullStr(cur.AvatarURL), cur.ProfileDescription, string(prefsJSON), now)
	if err != nil {
		return models.UserSettings{}, err
	}
	// The avatar of the settings is the avatar of the user that the team
	// sees. Clearing it lets the next sign-in with Google set the picture
	// of the account.
	if patch.AvatarURL.Present {
		avatar := ""
		if patch.AvatarURL.Value != nil {
			avatar = strings.TrimSpace(*patch.AvatarURL.Value)
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE users SET avatar_url = ?, updated_at = ? WHERE id = ?`, avatar, now, userID); err != nil {
			return models.UserSettings{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return models.UserSettings{}, err
	}
	cur.UpdatedAt = parseTime(now)
	return cur, nil
}
