package models

import "time"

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
