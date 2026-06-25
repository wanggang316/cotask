package models

import "time"

// UserSettings is the per-user preference record. Stable scalars are explicit
// fields; evolving flags (notifications, integration toggles, chat/agent prefs)
// live in Preferences so new options need no schema change.
type UserSettings struct {
	Theme              string         `json:"theme"` // light | dark | system
	Language           *string        `json:"language"`
	Timezone           *string        `json:"timezone"`
	DisplayName        string         `json:"displayName"`
	AvatarURL          *string        `json:"avatarUrl"`
	ProfileDescription string         `json:"profileDescription"`
	Preferences        map[string]any `json:"preferences"`
	UpdatedAt          time.Time      `json:"updatedAt"`
}

// DefaultSettings is returned when a user has no settings row yet.
func DefaultSettings() UserSettings {
	return UserSettings{Theme: "system", Preferences: map[string]any{}}
}
