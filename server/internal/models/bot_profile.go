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

// BotSettings holds per-project bot operating mode and model/effort defaults.
type BotSettings struct {
	ProjectID            string     `json:"projectId"`
	CodeWorkMode         string     `json:"codeWorkMode"` // delegate | direct
	AskMode              string     `json:"askMode"`      // structured | chat
	DefaultModel         string     `json:"defaultModel"`
	DefaultThinkingLevel string     `json:"defaultThinkingLevel"`
	UpdatedAt            *time.Time `json:"updatedAt,omitempty"`
}

// BotWorkItem summarizes an active or recent task dispatch under a project.
type BotWorkItem struct {
	TaskID     string    `json:"taskId"`
	Identifier string    `json:"identifier"`
	Title      string    `json:"title"`
	State      string    `json:"state"`
	Status     string    `json:"status"`
	RoomStatus string    `json:"roomStatus"`
	Role       string    `json:"role,omitempty"`
	JobID      string    `json:"jobId,omitempty"`
	JobStatus  string    `json:"jobStatus,omitempty"`
	AgentID    string    `json:"agentId,omitempty"`
	AgentName  string    `json:"agentName,omitempty"`
	Branch     string    `json:"branch,omitempty"`
	PRNumber   int       `json:"prNumber,omitempty"`
	PRURL      string    `json:"prUrl,omitempty"`
	PRState    string    `json:"prState,omitempty"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// BotChat represents a project bot topic chat separate from the Home Channel.
type BotChat struct {
	ID        string     `json:"id"`
	ProjectID string     `json:"projectId"`
	Title     string     `json:"title"`
	Status    string     `json:"status"`    // open | closed
	ResultsTo string     `json:"resultsTo"` // none | channel
	Working   bool       `json:"working"`
	BotStatus string     `json:"botStatus"`
	LastAsk   string     `json:"lastAsk,omitempty"`
	LastSaid  string     `json:"lastSaid,omitempty"`
	CreatedBy *string    `json:"createdBy,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
	ClosedAt  *time.Time `json:"closedAt,omitempty"`
}

// MutedThread records an external chat/thread that the bot ignores until
// explicitly re-mentioned.
type MutedThread struct {
	ID             string    `json:"id"`
	TeamID         string    `json:"teamId"`
	ProjectID      *string   `json:"projectId,omitempty"`
	Source         string    `json:"source"`
	ExternalChatID string    `json:"externalChatId"`
	ThreadID       string    `json:"threadId"`
	Reason         string    `json:"reason,omitempty"`
	MutedByRole    string    `json:"mutedByRole"`
	CreatedAt      time.Time `json:"createdAt"`
}
