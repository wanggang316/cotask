package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"strings"

	"github.com/gump/cotask/server/internal/models"
)

// claudeBackend drives the `claude` CLI in stream-json mode: a single user
// frame is written to stdin and the JSON event stream on stdout is translated
// into Msg/Result values. Tool-permission control requests are auto-approved.
type claudeBackend struct {
	execPath string
}

func (b *claudeBackend) Execute(ctx context.Context, prompt string, opts ExecOptions) (<-chan Msg, <-chan Result, error) {
	args := []string{
		"-p",
		"--output-format", "stream-json",
		"--input-format", "stream-json",
		"--verbose",
		"--permission-mode", "bypassPermissions",
	}
	if opts.Model != "" {
		args = append(args, "--model", opts.Model)
	}
	if opts.ThinkingLevel != "" {
		args = append(args, "--effort", opts.ThinkingLevel)
	}
	if opts.PriorSessionID != "" {
		args = append(args, "--resume", opts.PriorSessionID)
	}
	if strings.TrimSpace(opts.Instructions) != "" {
		args = append(args, "--append-system-prompt", opts.Instructions)
	}
	args = append(args, opts.CustomArgs...)

	cmd := exec.CommandContext(ctx, b.execPath, args...)
	if opts.WorkDir != "" {
		cmd.Dir = opts.WorkDir
	}
	if opts.Env != nil {
		cmd.Env = opts.Env
	}
	Isolate(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}

	msgs := make(chan Msg, 64)
	done := make(chan Result, 1)
	go b.run(ctx, cmd, stdin, stdout, prompt, opts, &stderr, msgs, done)
	return msgs, done, nil
}

func (b *claudeBackend) run(
	ctx context.Context,
	cmd *exec.Cmd,
	stdin io.WriteCloser,
	stdout io.Reader,
	prompt string,
	opts ExecOptions,
	stderr *bytes.Buffer,
	msgs chan<- Msg,
	done chan<- Result,
) {
	defer close(msgs)

	// Send the single user turn, then keep stdin open for control responses.
	if frame, err := json.Marshal(newUserFrame(prompt)); err == nil {
		_, _ = stdin.Write(append(frame, '\n'))
	}

	var result Result
	haveResult := false

	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)

scanLoop:
	for sc.Scan() {
		line := sc.Bytes()
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var env streamEnvelope
		if json.Unmarshal(line, &env) != nil {
			continue
		}
		switch env.Type {
		case "assistant":
			for _, blk := range parseBlocks(env.Message) {
				switch blk.Type {
				case "text":
					if blk.Text != "" {
						msgs <- Msg{Type: "text", Content: blk.Text, SessionID: env.SessionID}
					}
				case "thinking":
					if blk.Thinking != "" {
						msgs <- Msg{Type: "thinking", Content: blk.Thinking, SessionID: env.SessionID}
					}
				case "tool_use":
					msgs <- Msg{Type: "tool_use", Tool: blk.Name, Input: blk.Input, SessionID: env.SessionID}
				}
			}
		case "user":
			for _, blk := range parseBlocks(env.Message) {
				if blk.Type == "tool_result" {
					msgs <- Msg{Type: "tool_result", Output: textFromContent(blk.Content), SessionID: env.SessionID}
				}
			}
		case "system":
			if env.SessionID != "" {
				msgs <- Msg{Type: "status", Status: "system", SessionID: env.SessionID}
			}
		case "result":
			result = Result{SessionID: env.SessionID, Output: env.Result}
			if env.Usage != nil {
				result.Usage = []models.TaskUsage{env.Usage.toTaskUsage(opts.Model)}
			}
			if env.IsError {
				result.Status = "failed"
				result.Error = firstNonEmpty(env.Result, "claude reported an error")
			} else {
				result.Status = "completed"
			}
			haveResult = true
			break scanLoop
		case "control_request":
			if data, err := json.Marshal(buildControlResponse(env)); err == nil {
				_, _ = stdin.Write(append(data, '\n'))
			}
		}
	}

	// We have what we need; stop the process and reap it.
	_ = stdin.Close()
	_ = KillGroup(cmd)
	_ = cmd.Wait()

	if !haveResult {
		switch {
		case ctx.Err() != nil:
			result = Result{Status: "cancelled", Error: ctx.Err().Error(), SessionID: result.SessionID}
		default:
			result = Result{
				Status:    "failed",
				Error:     firstNonEmpty(strings.TrimSpace(stderr.String()), "claude exited without a result"),
				SessionID: result.SessionID,
			}
		}
	}
	done <- result
}

// streamEnvelope is the discriminated top-level shape of a stream-json line.
type streamEnvelope struct {
	Type      string          `json:"type"`
	Subtype   string          `json:"subtype"`
	SessionID string          `json:"session_id"`
	Message   json.RawMessage `json:"message"`
	Result    string          `json:"result"`
	IsError   bool            `json:"is_error"`
	Usage     *claudeUsage    `json:"usage"`
	RequestID string          `json:"request_id"`
	Request   json.RawMessage `json:"request"`
}

type claudeMessage struct {
	Role    string        `json:"role"`
	Content []claudeBlock `json:"content"`
}

type claudeBlock struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	Thinking string          `json:"thinking"`
	Name     string          `json:"name"`
	Input    json.RawMessage `json:"input"`
	Content  json.RawMessage `json:"content"`
}

type claudeUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
}

func (u claudeUsage) toTaskUsage(model string) models.TaskUsage {
	return models.TaskUsage{
		Provider:         "claude",
		Model:            model,
		InputTokens:      u.InputTokens,
		OutputTokens:     u.OutputTokens,
		CacheReadTokens:  u.CacheReadInputTokens,
		CacheWriteTokens: u.CacheCreationInputTokens,
	}
}

func parseBlocks(raw json.RawMessage) []claudeBlock {
	if len(raw) == 0 {
		return nil
	}
	var m claudeMessage
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m.Content
}

// textFromContent flattens a tool_result content field, which may be a plain
// string or an array of content blocks.
func textFromContent(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []claudeBlock
	if json.Unmarshal(raw, &blocks) == nil {
		var sb strings.Builder
		for _, b := range blocks {
			if b.Text != "" {
				sb.WriteString(b.Text)
			}
		}
		if sb.Len() > 0 {
			return sb.String()
		}
	}
	return string(raw)
}

type userFrame struct {
	Type    string `json:"type"`
	Message struct {
		Role    string              `json:"role"`
		Content []map[string]string `json:"content"`
	} `json:"message"`
}

func newUserFrame(prompt string) userFrame {
	var f userFrame
	f.Type = "user"
	f.Message.Role = "user"
	f.Message.Content = []map[string]string{{"type": "text", "text": prompt}}
	return f
}

type controlResponse struct {
	Type     string `json:"type"`
	Response struct {
		Subtype   string         `json:"subtype"`
		RequestID string         `json:"request_id"`
		Response  map[string]any `json:"response"`
	} `json:"response"`
}

// buildControlResponse auto-approves a tool-permission control request.
func buildControlResponse(env streamEnvelope) controlResponse {
	inner := map[string]any{"behavior": "allow"}
	if len(env.Request) > 0 {
		var rq struct {
			Input json.RawMessage `json:"input"`
		}
		if json.Unmarshal(env.Request, &rq) == nil && len(rq.Input) > 0 {
			inner["updatedInput"] = rq.Input
		}
	}
	var cr controlResponse
	cr.Type = "control_response"
	cr.Response.Subtype = "success"
	cr.Response.RequestID = env.RequestID
	cr.Response.Response = inner
	return cr
}
