package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gump/cotask/server/internal/models"
)

// apiClient is a typed HTTP client for the server's /api/daemon/* endpoints. It
// authenticates with the user's saved JWT (Authorization: Bearer).
type apiClient struct {
	baseURL string
	token   string
	http    *http.Client
}

func newAPIClient(baseURL, token string) *apiClient {
	return &apiClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		http:    &http.Client{Timeout: 60 * time.Second},
	}
}

// apiError carries a non-2xx response status and the server's error message.
type apiError struct {
	StatusCode int
	Message    string
}

func (e *apiError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("request failed with status %d", e.StatusCode)
	}
	return fmt.Sprintf("%s (status %d)", e.Message, e.StatusCode)
}

func (c *apiClient) do(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		reader = bytes.NewReader(buf)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("connect to %s: %w", c.baseURL, err)
	}
	defer resp.Body.Close()

	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := ""
		var env struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &env) == nil {
			msg = env.Error
		}
		return &apiError{StatusCode: resp.StatusCode, Message: msg}
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}

// Register announces the daemon's runtimes to the server.
func (c *apiClient) Register(ctx context.Context, req models.RegisterRequest) (*models.RegisterResponse, error) {
	var res models.RegisterResponse
	err := c.do(ctx, http.MethodPost, "/daemon/register", req, &res)
	return &res, err
}

// AddRuntimes adds the runtimes that the daemon found after its
// registration. It does not fail the jobs of the daemon.
func (c *apiClient) AddRuntimes(ctx context.Context, req models.RegisterRequest) (*models.RegisterResponse, error) {
	var res models.RegisterResponse
	err := c.do(ctx, http.MethodPost, "/daemon/runtimes", req, &res)
	return &res, err
}

// Heartbeat keeps the daemon's runtimes marked online.
func (c *apiClient) Heartbeat(ctx context.Context, runtimeIDs []string) (*models.HeartbeatResponse, error) {
	var res models.HeartbeatResponse
	err := c.do(ctx, http.MethodPost, "/daemon/heartbeat", models.HeartbeatRequest{RuntimeIDs: runtimeIDs}, &res)
	return &res, err
}

// Claim atomically claims the next queued task for a runtime, or returns nil.
func (c *apiClient) Claim(ctx context.Context, runtimeID string) (*models.ClaimedTask, error) {
	var res models.ClaimResponse
	if err := c.do(ctx, http.MethodPost, "/daemon/runtimes/"+runtimeID+"/tasks/claim", struct{}{}, &res); err != nil {
		return nil, err
	}
	return res.Task, nil
}

// Start marks a claimed task as running.
func (c *apiClient) Start(ctx context.Context, taskID string) error {
	return c.do(ctx, http.MethodPost, "/daemon/tasks/"+taskID+"/start", struct{}{}, nil)
}

// Session pins the agent resume pointer onto the task's chat session.
func (c *apiClient) Session(ctx context.Context, taskID, sessionID, workDir string) error {
	return c.do(ctx, http.MethodPost, "/daemon/tasks/"+taskID+"/session", models.SessionRequest{
		SessionID: sessionID,
		WorkDir:   workDir,
	}, nil)
}

// PostMessages persists and publishes a batch of streamed timeline entries.
func (c *apiClient) PostMessages(ctx context.Context, taskID string, batch models.TaskMessageBatch) error {
	return c.do(ctx, http.MethodPost, "/daemon/tasks/"+taskID+"/messages", batch, nil)
}

// Status reports the task's current status for cancel polling.
func (c *apiClient) Status(ctx context.Context, taskID string) (string, error) {
	var res models.StatusResponse
	err := c.do(ctx, http.MethodGet, "/daemon/tasks/"+taskID+"/status", nil, &res)
	return res.Status, err
}

// Inputs returns the messages of people that the running turn did not accept
// yet.
func (c *apiClient) Inputs(ctx context.Context, taskID string) ([]models.TurnInput, error) {
	var res models.TurnInputsResponse
	err := c.do(ctx, http.MethodGet, "/daemon/tasks/"+taskID+"/input", nil, &res)
	return res.Inputs, err
}

// AckInputs tells the server that the agent accepted inputs.
func (c *apiClient) AckInputs(ctx context.Context, taskID string, ids []string) error {
	return c.do(ctx, http.MethodPost, "/daemon/tasks/"+taskID+"/input/ack", models.TurnInputAck{IDs: ids}, nil)
}

type usageRequest struct {
	Usage []models.TaskUsage `json:"usage"`
}

// Usage records token consumption for the task.
func (c *apiClient) Usage(ctx context.Context, taskID string, usage []models.TaskUsage) error {
	return c.do(ctx, http.MethodPost, "/daemon/tasks/"+taskID+"/usage", usageRequest{Usage: usage}, nil)
}

// Complete finalizes the task with the agent's output.
func (c *apiClient) Complete(ctx context.Context, taskID string, req models.CompleteRequest) error {
	return c.do(ctx, http.MethodPost, "/daemon/tasks/"+taskID+"/complete", req, nil)
}

// Fail finalizes the task with an error.
func (c *apiClient) Fail(ctx context.Context, taskID string, req models.FailRequest) error {
	return c.do(ctx, http.MethodPost, "/daemon/tasks/"+taskID+"/fail", req, nil)
}
