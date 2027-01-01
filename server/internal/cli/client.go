package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gump/cotask/server/internal/models"
)

// Client is a small typed HTTP client for the cotask REST API. Methods mirror
// the backend endpoints and return decoded models.* values.
type Client struct {
	BaseURL string // e.g. http://localhost:8080/api
	Token   string // bearer token, may be empty for public endpoints
	Team    string // id or slug of the team of team-scoped requests
	HTTP    *http.Client
}

// NewClient builds a Client with a sane default timeout.
func NewClient(baseURL, token string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   token,
		HTTP:    &http.Client{Timeout: 30 * time.Second},
	}
}

// APIError is returned for non-2xx responses, carrying the status code and the
// server-supplied message (from the {"error": ...} envelope when present).
type APIError struct {
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("request failed with status %d", e.StatusCode)
	}
	return e.Message
}

// do performs an HTTP request, encoding body as JSON (when non-nil) and
// decoding a successful response into out (when non-nil). Non-2xx responses are
// turned into an *APIError.
func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		reader = bytes.NewReader(buf)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	c.authorize(req)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("connect to %s: %w", c.BaseURL, err)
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
		return c.apiError(resp.StatusCode, msg)
	}

	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}

// authorize sets the headers that select the user, the turn and the team of
// a request.
func (c *Client) authorize(req *http.Request) {
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	// A command that an agent runs during a turn is an action of that agent,
	// not of the person whose login the CLI uses.
	if turn := os.Getenv("COTASK_TURN_TOKEN"); turn != "" {
		req.Header.Set("X-Cotask-Turn-Token", turn)
	}
	if c.Team != "" {
		req.Header.Set(teamHeader, c.Team)
	}
}

// apiError builds the error of a failed response. A team-scoped request
// without a team tells how to select one.
func (c *Client) apiError(status int, msg string) *APIError {
	if status == http.StatusBadRequest && c.Team == "" && strings.Contains(msg, teamHeader) {
		msg = "no team selected: run `cotask team list` and `cotask team use <slug>`, or pass --team (or set COTASK_TEAM)"
	}
	return &APIError{StatusCode: status, Message: msg}
}

// --- Teams ---

func (c *Client) ListTeams(ctx context.Context) ([]models.Team, error) {
	var out []models.Team
	err := c.do(ctx, http.MethodGet, "/teams", nil, &out)
	return out, err
}

// GetTeam finds a team of the user by id or slug.
func (c *Client) GetTeam(ctx context.Context, ref string) (*models.Team, error) {
	var t models.Team
	err := c.do(ctx, http.MethodGet, "/teams/"+url.PathEscape(ref), nil, &t)
	return &t, err
}

// --- Auth ---

// AuthResult is the {token, user} envelope returned by register and login.
type AuthResult struct {
	Token string       `json:"token"`
	User  *models.User `json:"user"`
}

func (c *Client) Register(ctx context.Context, email, password, name string) (*AuthResult, error) {
	var res AuthResult
	err := c.do(ctx, http.MethodPost, "/auth/register", map[string]string{
		"email": email, "password": password, "name": name,
	}, &res)
	return &res, err
}

func (c *Client) Login(ctx context.Context, email, password string) (*AuthResult, error) {
	var res AuthResult
	err := c.do(ctx, http.MethodPost, "/auth/login", map[string]string{
		"email": email, "password": password,
	}, &res)
	return &res, err
}

func (c *Client) Me(ctx context.Context) (*models.User, error) {
	var u models.User
	err := c.do(ctx, http.MethodGet, "/auth/me", nil, &u)
	return &u, err
}

// AuthStatus reports whether the instance has been initialized.
func (c *Client) AuthStatus(ctx context.Context) (bool, error) {
	var res struct {
		Initialized bool `json:"initialized"`
	}
	err := c.do(ctx, http.MethodGet, "/auth/status", nil, &res)
	return res.Initialized, err
}

func (c *Client) ListUsers(ctx context.Context) ([]models.User, error) {
	var out []models.User
	err := c.do(ctx, http.MethodGet, "/users", nil, &out)
	return out, err
}

// --- Projects ---

func (c *Client) ListProjects(ctx context.Context, includeArchived bool) ([]models.Project, error) {
	path := "/projects"
	if includeArchived {
		path += "?includeArchived=true"
	}
	var out []models.Project
	err := c.do(ctx, http.MethodGet, path, nil, &out)
	return out, err
}

// ProjectInput is the create payload for a project. Omitted fields are encoded
// as empty strings, which the backend tolerates (deriving a key when blank).
type ProjectInput struct {
	Key         string `json:"key,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Color       string `json:"color,omitempty"`
	Icon        string `json:"icon,omitempty"`
	RepoURL       string `json:"repoUrl,omitempty"`
	RepoBranch    string `json:"repoBranch,omitempty"`
	PRMergePolicy string `json:"prMergePolicy,omitempty"`
}

func (c *Client) CreateProject(ctx context.Context, in ProjectInput) (*models.Project, error) {
	var p models.Project
	err := c.do(ctx, http.MethodPost, "/projects", in, &p)
	return &p, err
}

func (c *Client) GetProject(ctx context.Context, id string) (*models.Project, error) {
	var p models.Project
	err := c.do(ctx, http.MethodGet, "/projects/"+id, nil, &p)
	return &p, err
}

// --- Labels ---

func (c *Client) ListLabels(ctx context.Context) ([]models.Label, error) {
	var out []models.Label
	err := c.do(ctx, http.MethodGet, "/labels", nil, &out)
	return out, err
}

func (c *Client) CreateLabel(ctx context.Context, name, color string) (*models.Label, error) {
	var l models.Label
	err := c.do(ctx, http.MethodPost, "/labels", map[string]string{
		"name": name, "color": color,
	}, &l)
	return &l, err
}

// --- Tasks ---

// TaskQuery captures the supported task-list filters. Zero values are omitted
// from the query string.
type TaskQuery struct {
	Statuses   []string
	Priorities []int
	ProjectID  string
	NoProject       bool
	AssigneeID      string
	AssigneeAgentID string
	Labels          []string
	Search     string
	SortBy     string
	SortDir    string
	Limit      int
	Offset     int
}

// buildQuery renders the TaskQuery into a URL-encoded query string (without the
// leading "?"). It is exported-by-test via the package and kept pure so it can
// be unit tested without a server.
func (q TaskQuery) buildQuery() string {
	v := url.Values{}
	for _, s := range q.Statuses {
		v.Add("status", s)
	}
	for _, p := range q.Priorities {
		v.Add("priority", strconv.Itoa(p))
	}
	if q.NoProject {
		v.Set("noProject", "true")
	} else if q.ProjectID != "" {
		v.Set("projectId", q.ProjectID)
	}
	if q.AssigneeID != "" {
		v.Set("assigneeId", q.AssigneeID)
	}
	if q.AssigneeAgentID != "" {
		v.Set("assigneeAgentId", q.AssigneeAgentID)
	}
	for _, l := range q.Labels {
		v.Add("label", l)
	}
	if q.Search != "" {
		v.Set("search", q.Search)
	}
	if q.SortBy != "" {
		v.Set("sortBy", q.SortBy)
	}
	if q.SortDir != "" {
		v.Set("sortDir", q.SortDir)
	}
	if q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	if q.Offset > 0 {
		v.Set("offset", strconv.Itoa(q.Offset))
	}
	return v.Encode()
}

func (c *Client) ListTasks(ctx context.Context, q TaskQuery) ([]models.Task, error) {
	path := "/tasks"
	if qs := q.buildQuery(); qs != "" {
		path += "?" + qs
	}
	var out []models.Task
	err := c.do(ctx, http.MethodGet, path, nil, &out)
	return out, err
}

// TaskInput is the create payload for a task.
type TaskInput struct {
	Part        int      `json:"part,omitempty"`
	SourceText  string   `json:"sourceText,omitempty"`
	SourceSeq   int64    `json:"sourceSeq,omitempty"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	DoneMeans   string   `json:"doneMeans,omitempty"`
	WaitingNote string   `json:"waitingNote,omitempty"`
	Status      string   `json:"status,omitempty"`
	Priority    int      `json:"priority"`
	ProjectID   *string  `json:"projectId,omitempty"`
	ParentID    *string  `json:"parentId,omitempty"`
	StateID         *string `json:"stateId,omitempty"`
	AssigneeID      *string `json:"assigneeId,omitempty"`
	AssigneeAgentID *string `json:"assigneeAgentId,omitempty"`
	CloseOnMerge    *bool   `json:"closeOnMerge,omitempty"`
	Estimate    *int     `json:"estimate,omitempty"`
	DueDate     *string  `json:"dueDate,omitempty"`
	LabelIDs    []string `json:"labelIds,omitempty"`
}

func (c *Client) CreateTask(ctx context.Context, in TaskInput) (*models.Task, error) {
	var t models.Task
	err := c.do(ctx, http.MethodPost, "/tasks", in, &t)
	return &t, err
}

func (c *Client) GetTask(ctx context.Context, id string) (*models.Task, error) {
	var t models.Task
	err := c.do(ctx, http.MethodGet, "/tasks/"+id, nil, &t)
	return &t, err
}

// UpdateTask sends a PATCH with the given presence map. Callers build the map so
// only changed fields are present; explicit nil clears a field server-side.
func (c *Client) UpdateTask(ctx context.Context, id string, fields map[string]any) (*models.Task, error) {
	var t models.Task
	err := c.do(ctx, http.MethodPatch, "/tasks/"+id, fields, &t)
	return &t, err
}
