package models

import (
	"encoding/json"
	"time"
)

// ChatSession is a conversation with a single agent (immutable agent binding).
type ChatSession struct {
	ID        string    `json:"id"`
	AgentID   string    `json:"agentId"`
	Title     string    `json:"title"`
	Status    string    `json:"status"` // active | archived
	HasUnread bool      `json:"hasUnread"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ChatMessage is a durable transcript turn (user send or assistant reply).
type ChatMessage struct {
	ID            string    `json:"id"`
	ChatSessionID string    `json:"chatSessionId"`
	Role          string    `json:"role"` // user | assistant
	Content       string    `json:"content"`
	TaskID        *string   `json:"taskId"`
	FailureReason *string   `json:"failureReason"`
	ElapsedMs     *int64    `json:"elapsedMs"`
	CreatedAt     time.Time `json:"createdAt"`
}

// ChannelEvent is one entry of the channel of a project: a message of a
// person or of the bot, something the bot did, a notice that woke it, or a
// proposal of the bot.
type ChannelEvent struct {
	Parts     json.RawMessage `json:"parts,omitempty"`
	Seq       int64           `json:"seq"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
	Author    string          `json:"author"`
	CreatedAt time.Time       `json:"createdAt"`
}

// ProjectBot is the state of the bot of a project, for the clients.
type ProjectBot struct {
	OwnerWork map[string]string `json:"ownerWork,omitempty"`
	AgentID   *string           `json:"agentId"`
	AgentName string            `json:"agentName"`
	// AgentProvider is the provider of the agent, for its brand mark.
	AgentProvider string `json:"agentProvider"`
	// Status is idle, working, needs_input or error; see Project.BotStatus.
	Status  string         `json:"status"`
	Working bool           `json:"working"`
	JobID   string         `json:"jobId,omitempty"`
	Paused  string         `json:"paused,omitempty"`
	Limited bool           `json:"limited"`
	Ask     *ProjectBotAsk `json:"ask"`
}

// BotOutput is the output of the running turn of a bot so far: its text and
// a short line for each step. The loading bubble of the channel shows it; the
// history of the channel does not keep it.
type BotOutput struct {
	// JobID is the running turn, empty when no turn runs.
	JobID string `json:"jobId"`
	// ChatID is the topic chat of the running turn, empty for Home Channel.
	ChatID string          `json:"chatId,omitempty"`
	Lines  []BotOutputLine `json:"lines"`
}

// BotOutputLine is one entry of the output of a turn. Kind is "text" (Markdown
// that the agent wrote) or "step" (a short line on what the agent does).
// Seq orders the lines; a line with a known seq replaces the earlier one.
type BotOutputLine struct {
	Seq  int    `json:"seq"`
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// ProjectBotAsk is what the bot needs from a person.
type ProjectBotAsk struct {
	Status      string               `json:"status"`
	Text        string               `json:"text"`
	Options     []string             `json:"options"`
	Recommended int                  `json:"recommended"`
	Questions   []StructuredQuestion `json:"questions,omitempty"`
}
