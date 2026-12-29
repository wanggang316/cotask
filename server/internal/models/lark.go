package models

import "time"

// LarkBinding is a Feishu/Lark custom bot/app bound to the workspace. The app
// secret is stored encrypted and never serialized; the webhook routes inbound
// events by AppID. Region selects the Open Platform host (feishu vs lark).
type LarkBinding struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	AppID         string    `json:"appId"`
	BotOpenID     string    `json:"botOpenId"`
	DefaultChatID string    `json:"defaultChatId"`
	Region        string    `json:"region"` // feishu | lark
	AgentID       *string   `json:"agentId"`
	ProjectID     *string   `json:"projectId,omitempty"`
	Status        string    `json:"status"` // active | revoked
	WebhookURL    string    `json:"webhookUrl"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}
