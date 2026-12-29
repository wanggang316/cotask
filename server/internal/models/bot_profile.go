package models

import "time"

// BotCharter holds the durable per-project identity, operating habits, and
// safety guardrails of a project bot.
type BotCharter struct {
	ProjectID           string     `json:"projectId"`
	Purpose             string     `json:"purpose"`
	HowIWork            string     `json:"howIWork"`
	NeverRules          string     `json:"neverRules"`
	TrustedGitHubLogins []string   `json:"trustedGithubLogins"`
	Version             int64      `json:"version"`
	OnboardingState     string     `json:"onboardingState"` // pending | greeted | done
	UpdatedAt           *time.Time `json:"updatedAt,omitempty"`
	UpdatedBy           *string    `json:"updatedBy,omitempty"`
}

// BotMemoryFact is a single dated durable fact stored for a project bot.
type BotMemoryFact struct {
	ID            string     `json:"id"`
	ProjectID     string     `json:"projectId"`
	Content       string     `json:"content"`
	SourceRef     string     `json:"sourceRef,omitempty"`
	CreatedByRole string     `json:"createdByRole"`
	CreatedByID   *string    `json:"createdById,omitempty"`
	CreatedAt     time.Time  `json:"createdAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	ForgottenAt   *time.Time `json:"forgottenAt,omitempty"`
	ForgottenBy   string     `json:"forgottenBy,omitempty"`
}

// BotMemoryTopicSummary lists one durable topic note without its full body.
type BotMemoryTopicSummary struct {
	Slug      string    `json:"slug"`
	Title     string    `json:"title"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// BotMemoryTopic is a detailed Markdown topic note stored for a project bot.
type BotMemoryTopic struct {
	ID            string    `json:"id"`
	ProjectID     string    `json:"projectId"`
	Slug          string    `json:"slug"`
	Title         string    `json:"title"`
	Content       string    `json:"content"`
	SourceRef     string    `json:"sourceRef,omitempty"`
	CreatedByRole string    `json:"createdByRole"`
	CreatedByID   *string   `json:"createdById,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

// BotMemoryMatch is one hit from a bounded search across facts, topic notes,
// and closed project tasks.
type BotMemoryMatch struct {
	Kind      string    `json:"kind"` // fact | topic | task
	ID        string    `json:"id"`
	Ref       string    `json:"ref"`
	Title     string    `json:"title"`
	Snippet   string    `json:"snippet"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// BotMemorySnapshot returns durable memory facts, topic index, and optional
// search matches for a project bot.
type BotMemorySnapshot struct {
	Version int64                   `json:"version"`
	Facts   []BotMemoryFact         `json:"facts"`
	Topics  []BotMemoryTopicSummary `json:"topics"`
	Matches []BotMemoryMatch        `json:"matches,omitempty"`
}
