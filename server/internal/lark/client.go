// Package lark is a minimal Feishu/Lark Open Platform client: it mints and
// caches tenant access tokens per app, reads bot identity, and sends messages.
// Region selects the Open Platform host (feishu vs lark).
package lark

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

const (
	HostFeishu = "https://open.feishu.cn"
	HostLark   = "https://open.larksuite.com"
)

// Host resolves the Open Platform base URL for a region.
func Host(region string) string {
	if region == "lark" {
		return HostLark
	}
	return HostFeishu
}

// Client is safe for concurrent use; it caches a tenant access token per app_id.
type Client struct {
	http   *http.Client
	mu     sync.Mutex
	tokens map[string]tokenEntry
}

type tokenEntry struct {
	token   string
	expires time.Time
}

func NewClient() *Client {
	return &Client{
		http:   &http.Client{Timeout: 15 * time.Second},
		tokens: make(map[string]tokenEntry),
	}
}

// tenantAccessToken returns a cached or freshly-minted internal-app token.
func (c *Client) tenantAccessToken(ctx context.Context, region, appID, appSecret string) (string, error) {
	c.mu.Lock()
	if e, ok := c.tokens[appID]; ok && time.Until(e.expires) > 30*time.Second {
		tok := e.token
		c.mu.Unlock()
		return tok, nil
	}
	c.mu.Unlock()

	body, _ := json.Marshal(map[string]string{"app_id": appID, "app_secret": appSecret})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		Host(region)+"/open-apis/auth/v3/tenant_access_token/internal", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var out struct {
		Code              int    `json:"code"`
		Msg               string `json:"msg"`
		TenantAccessToken string `json:"tenant_access_token"`
		Expire            int    `json:"expire"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	if out.Code != 0 || out.TenantAccessToken == "" {
		return "", fmt.Errorf("lark: tenant_access_token failed: code=%d msg=%q", out.Code, out.Msg)
	}

	ttl := time.Duration(out.Expire) * time.Second
	if ttl <= 0 {
		ttl = 2 * time.Hour
	}
	c.mu.Lock()
	c.tokens[appID] = tokenEntry{token: out.TenantAccessToken, expires: time.Now().Add(ttl)}
	c.mu.Unlock()
	return out.TenantAccessToken, nil
}

// GetBotInfo returns the bot's open_id, validating the app credentials.
func (c *Client) GetBotInfo(ctx context.Context, region, appID, appSecret string) (string, error) {
	token, err := c.tenantAccessToken(ctx, region, appID, appSecret)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, Host(region)+"/open-apis/bot/v3/info", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var out struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Bot  struct {
			OpenID string `json:"open_id"`
		} `json:"bot"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	if out.Code != 0 {
		return "", fmt.Errorf("lark: bot info failed: code=%d msg=%q", out.Code, out.Msg)
	}
	return out.Bot.OpenID, nil
}

// SendText sends a plain-text message to a chat.
func (c *Client) SendText(ctx context.Context, region, appID, appSecret, chatID, text string) error {
	content, _ := json.Marshal(map[string]string{"text": text})
	return c.SendMessage(ctx, region, appID, appSecret, chatID, "chat_id", "text", string(content))
}

// SendMessage posts a message via the IM API. content must be the JSON string
// expected for msgType (e.g. {"text":"hi"} for text). receiveIDType is one of
// chat_id, open_id, user_id, union_id, email.
func (c *Client) SendMessage(ctx context.Context, region, appID, appSecret, receiveID, receiveIDType, msgType, content string) error {
	token, err := c.tenantAccessToken(ctx, region, appID, appSecret)
	if err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]string{
		"receive_id": receiveID,
		"msg_type":   msgType,
		"content":    content,
	})
	url := Host(region) + "/open-apis/im/v1/messages?receive_id_type=" + receiveIDType
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	var out struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return err
	}
	if out.Code != 0 {
		return fmt.Errorf("lark: send message failed: code=%d msg=%q", out.Code, out.Msg)
	}
	return nil
}
