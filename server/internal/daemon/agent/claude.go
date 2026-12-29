package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/gump/cotask/server/internal/models"
)

// claudeBackend drives the `claude` CLI in stream-json mode: the prompt is a
// user frame on stdin and the JSON event stream on stdout is translated into
// Msg/Result values. Inputs that arrive while the turn runs are more user
// frames; the CLI replays each frame that it takes, and only a replayed input
// is reported as accepted. Tool-permission control requests are
// auto-approved.
type claudeBackend struct {
	execPath string
}

func filterReadOnlyClaudeArgs(customArgs []string) []string {
	out := make([]string, 0, len(customArgs))
	skipNext := false
	for _, a := range customArgs {
		if skipNext {
			skipNext = false
			continue
		}
		switch a {
		case "--dangerously-skip-permissions", "--allow-dangerously-skip-permissions", "--strict-mcp-config":
			continue
		case "--permission-mode", "--tools", "--allowedTools", "--allowed-tools",
			"--disallowedTools", "--disallowed-tools", "--add-dir", "--settings",
			"--mcp-config", "--permission-prompt-tool":
			skipNext = true
			continue
		}
		if strings.HasPrefix(a, "--permission-mode=") ||
			strings.HasPrefix(a, "--tools=") ||
			strings.HasPrefix(a, "--allowedTools=") ||
			strings.HasPrefix(a, "--allowed-tools=") ||
			strings.HasPrefix(a, "--disallowedTools=") ||
			strings.HasPrefix(a, "--disallowed-tools=") ||
			strings.HasPrefix(a, "--add-dir=") ||
			strings.HasPrefix(a, "--settings=") ||
			strings.HasPrefix(a, "--mcp-config=") ||
			strings.HasPrefix(a, "--permission-prompt-tool=") {
			continue
		}
		out = append(out, a)
	}
	return out
}

func claudeArgs(opts ExecOptions) []string {
	args := []string{
		"-p",
		"--output-format", "stream-json",
		"--input-format", "stream-json",
		"--verbose",
	}
	if !opts.ReadOnly {
		args = append(args, "--permission-mode", "bypassPermissions")
	}
	if opts.Input != nil {
		args = append(args, "--replay-user-messages")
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
	if opts.ReadOnly {
		args = append(args, filterReadOnlyClaudeArgs(opts.CustomArgs)...)
		// Enforce read-only tool restrictions after user custom arguments so
		// custom flags cannot re-enable shell or file-mutating tools.
		args = append(args,
			"--permission-mode", "default",
			"--tools", "Read,Glob,Grep",
			"--allowedTools", "Read,Glob,Grep",
			"--disallowedTools", "Bash,Edit,Write,MultiEdit,NotebookEdit",
		)
	} else {
		args = append(args, opts.CustomArgs...)
	}
	return args
}

func (b *claudeBackend) Execute(ctx context.Context, prompt string, opts ExecOptions) (<-chan Msg, <-chan Result, error) {
	args := claudeArgs(opts)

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

	// Send the user turn, then keep stdin open for control responses and
	// for the inputs that arrive while the turn runs.
	in := &claudeStdin{w: stdin}
	in.write(newUserFrame(prompt))
	stop := make(chan struct{})
	defer close(stop)
	if opts.Input != nil {
		go in.forward(ctx, stop, opts.Input)
	}

	var result Result
	var usage []models.TaskUsage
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
			// With --replay-user-messages the CLI repeats each user frame
			// that it took; that confirms an input.
			if env.IsReplay {
				for _, acc := range in.confirm(userText(env.Message)) {
					msgs <- Msg{Type: "status", Status: StatusInputAccepted, InputID: acc.ID, SessionID: env.SessionID}
				}
			}
		case "system":
			if env.SessionID != "" {
				msgs <- Msg{Type: "status", Status: "system", SessionID: env.SessionID}
			}
		case "result":
			result = Result{SessionID: env.SessionID, Output: env.Result}
			if env.Usage != nil {
				usage = append(usage, env.Usage.toTaskUsage(opts.Model))
			}
			result.Usage = usage
			if env.IsError {
				result.Status = "failed"
				result.Error = firstNonEmpty(env.Result, "claude reported an error")
			} else {
				result.Status = "completed"
			}
			haveResult = true
			if in.endQuery() {
				break scanLoop
			}
		case "control_request":
			in.write(buildControlResponse(env, opts.ReadOnly))
		}
	}

	// We have what we need; stop the process and reap it.
	in.finish()
	_ = KillGroup(cmd)
	_ = cmd.Wait()

	if !haveResult {
		switch {
		case ctx.Err() != nil:
			result = Result{Status: "cancelled", Error: ctx.Err().Error(), SessionID: result.SessionID}
		default:
			result = Result{
				Status:    "failed",
				Error:     FailureReason(stderr.String(), "claude exited without a result"),
				SessionID: result.SessionID,
			}
		}
	}
	done <- result
}

// streamEnvelope is the discriminated top-level shape of a stream-json line.
type streamEnvelope struct {
	Type      string          `json:"type"`
	IsReplay  bool            `json:"isReplay"`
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

// userText returns the text of a user message: a string, or its text
// blocks. A tool result has none.
func userText(raw json.RawMessage) string {
	var m struct {
		Content json.RawMessage `json:"content"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &m) != nil || len(m.Content) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(m.Content, &s) == nil {
		return s
	}
	var blocks []claudeBlock
	if json.Unmarshal(m.Content, &blocks) != nil {
		return ""
	}
	var sb strings.Builder
	for _, b := range blocks {
		if b.Type == "text" {
			sb.WriteString(b.Text)
		}
	}
	return sb.String()
}

// claudeStdin writes the frames of one turn to the CLI. It writes inputs only
// until a query finishes with no follow-up waiting for a replay.
type claudeStdin struct {
	mu      sync.Mutex
	writeMu sync.Mutex
	w       io.WriteCloser
	closed  bool
	// pending are the inputs that the CLI has not replayed yet.
	pending     []Input
	replayTimer *time.Timer
}

func (s *claudeStdin) write(v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	// Keep frames intact without blocking replay handling on a full pipe.
	// Closing the pipe at the end of the turn interrupts a blocked write.
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, _ = s.w.Write(append(data, '\n'))
}

// forward writes the inputs of the turn until the run stops.
func (s *claudeStdin) forward(ctx context.Context, stop <-chan struct{}, inputs <-chan Input) {
	for {
		select {
		case <-stop:
			return
		case <-ctx.Done():
			return
		case in, ok := <-inputs:
			if !ok {
				return
			}
			s.mu.Lock()
			if s.closed {
				s.mu.Unlock()
				return
			}
			s.pending = append(s.pending, in)
			s.mu.Unlock()
			s.write(newUserFrame(in.Text))
		}
	}
}

// confirm removes and returns the pending inputs that a replayed user
// message contains. The CLI can join queued messages into one; the text of
// each input includes its channel sequence number.
func (s *claudeStdin) confirm(text string) []Input {
	if text == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var done []Input
	kept := s.pending[:0]
	for _, in := range s.pending {
		if strings.Contains(text, in.Text) {
			done = append(done, in)
		} else {
			kept = append(kept, in)
		}
	}
	s.pending = kept
	if len(done) > 0 {
		s.stopReplayTimer()
	}
	return done
}

// endQuery leaves stdin open when a follow-up is waiting. Its replay starts
// the next query in this process, which can take more input and control frames.
func (s *claudeStdin) endQuery() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopReplayTimer()
	if len(s.pending) == 0 || s.closed {
		s.closeLocked()
		return true
	}
	// A CLI can drop an input and then wait for EOF. Once the grace period
	// expires, unconfirmed messages stay on the server for the next turn.
	var timer *time.Timer
	timer = time.AfterFunc(3*time.Second, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.replayTimer == timer {
			s.closeLocked()
		}
	})
	s.replayTimer = timer
	return false
}

func (s *claudeStdin) stopReplayTimer() {
	if s.replayTimer != nil {
		s.replayTimer.Stop()
		s.replayTimer = nil
	}
}

func (s *claudeStdin) closeLocked() {
	if !s.closed {
		s.closed = true
		_ = s.w.Close()
	}
}

func (s *claudeStdin) finish() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopReplayTimer()
	s.closeLocked()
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

// buildControlResponse answers a tool-permission control request. In read-only
// mode only Read, Glob, and Grep are permitted; all other tools are denied.
func buildControlResponse(env streamEnvelope, readOnly bool) controlResponse {
	inner := map[string]any{"behavior": "allow"}
	var rq struct {
		ToolName string          `json:"tool_name"`
		Input    json.RawMessage `json:"input"`
	}
	if len(env.Request) > 0 {
		_ = json.Unmarshal(env.Request, &rq)
	}
	if readOnly {
		switch rq.ToolName {
		case "Read", "Glob", "Grep":
			if len(rq.Input) > 0 {
				inner["updatedInput"] = rq.Input
			}
		default:
			inner = map[string]any{
				"behavior": "deny",
				"message":  "read-only scan denies non-read tools",
			}
		}
	} else if len(rq.Input) > 0 {
		inner["updatedInput"] = rq.Input
	}
	var cr controlResponse
	cr.Type = "control_response"
	cr.Response.Subtype = "success"
	cr.Response.RequestID = env.RequestID
	cr.Response.Response = inner
	return cr
}
