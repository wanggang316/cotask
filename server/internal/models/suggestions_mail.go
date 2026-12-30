package models

// LookAroundSettings configures periodic read-only scans by a project bot.
type LookAroundSettings struct {
	ProjectID   string  `json:"projectId"`
	Enabled     bool    `json:"enabled"`
	IntervalMin int     `json:"intervalMin"`
	Focus       string  `json:"focus"`
	LastAt      *string `json:"lastAt,omitempty"`
	NextAt      *string `json:"nextAt,omitempty"`
}

// ProposedTask holds the task draft attached to a proactive bot suggestion.
type ProposedTask struct {
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Priority    int    `json:"priority,omitempty"`
	DoneMeans   string `json:"doneMeans,omitempty"`
	StateName   string `json:"stateName,omitempty"`
}

// BotSuggestion is a read-only improvement suggestion created by a look-around scan.
type BotSuggestion struct {
	ID           string       `json:"id"`
	ProjectID    string       `json:"projectId"`
	DedupeKey    string       `json:"dedupeKey"`
	Title        string       `json:"title"`
	Rationale    string       `json:"rationale"`
	ProposedTask ProposedTask `json:"proposedTask"`
	Status       string       `json:"status"`
	TaskID       *string      `json:"taskId,omitempty"`
	SnoozedUntil *string      `json:"snoozedUntil,omitempty"`
	DecidedBy    *string      `json:"decidedBy,omitempty"`
	DecidedAt    *string      `json:"decidedAt,omitempty"`
	CreatedAt    string       `json:"createdAt"`
}

// TeamBot describes an active project bot discoverable across a team.
type TeamBot struct {
	ProjectID   string `json:"projectId"`
	ProjectKey  string `json:"projectKey"`
	ProjectName string `json:"projectName"`
	AgentID     string `json:"agentId"`
	AgentName   string `json:"agentName"`
	Purpose     string `json:"purpose"`
	Status      string `json:"status"`
}

// MailReply is one reply appended to a question or handoff mail thread.
type MailReply struct {
	Body      string  `json:"body"`
	ByRole    string  `json:"byRole"`
	ByUserID  *string `json:"byUserId,omitempty"`
	CreatedAt string  `json:"createdAt"`
}

// AgentMail represents typed cross-bot and multi-role coordination mail.
type AgentMail struct {
	ID            string      `json:"id"`
	TeamID        string      `json:"teamId"`
	Kind          string      `json:"kind"` // handoff | question | status
	FromRole      string      `json:"fromRole"`
	FromProjectID *string     `json:"fromProjectId,omitempty"`
	FromChatID    *string     `json:"fromChatId,omitempty"`
	FromTaskID    *string     `json:"fromTaskId,omitempty"`
	FromUserID    *string     `json:"fromUserId,omitempty"`
	ToProjectID   *string     `json:"toProjectId,omitempty"`
	ToChatID      *string     `json:"toChatId,omitempty"`
	ToTaskID      *string     `json:"toTaskId,omitempty"`
	Subject       string      `json:"subject"`
	Body          string      `json:"body"`
	Status        string      `json:"status"` // open | replied | closed
	Replies       []MailReply `json:"replies"`
	CreatedAt     string      `json:"createdAt"`
	RepliedAt     *string     `json:"repliedAt,omitempty"`
}
