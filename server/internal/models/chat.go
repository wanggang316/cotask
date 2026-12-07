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
	Seq       int64           `json:"seq"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
	Author    string          `json:"author"`
	CreatedAt time.Time       `json:"createdAt"`
}

// ProjectBot is the state of the bot of a project, for the clients.
type ProjectBot struct {
	AgentID   *string `json:"agentId"`
	AgentName string  `json:"agentName"`
	// Status is idle, working, needs_input or error; see Project.BotStatus.
	Status  string         `json:"status"`
	Working bool           `json:"working"`
	JobID   string         `json:"jobId,omitempty"`
	Paused  string         `json:"paused,omitempty"`
	Limited bool           `json:"limited"`
	Ask     *ProjectBotAsk `json:"ask"`
}

// ProjectBotAsk is what the bot needs from a person.
type ProjectBotAsk struct {
	Status      string   `json:"status"`
	Text        string   `json:"text"`
	Options     []string `json:"options"`
	Recommended int      `json:"recommended"`
}
