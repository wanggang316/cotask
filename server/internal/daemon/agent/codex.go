package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"strings"

	"github.com/gump/cotask/server/internal/models"
)

// codexBackend drives `codex exec --json`: the prompt is an argument and the
// JSON event stream on stdout is translated into Msg/Result values.
//
// The turn runs in codex's workspace-write sandbox with network access, so
// that the agent can run `cotask deliver`, push and call `gh`, but cannot
// write outside its workspace. A git worktree keeps its index and objects in
// the repository it belongs to, so that directory is writable too. A person
// who wants a different sandbox sets it in the agent's CLI arguments.
type codexBackend struct {
	execPath string
}

// codexEvent is one line of the JSON stream.
type codexEvent struct {
	Type     string     `json:"type"`
	ThreadID string     `json:"thread_id"`
	Message  string     `json:"message"`
	Item     *codexItem `json:"item"`
	Error    *struct {
		Message string `json:"message"`
	} `json:"error"`
	Usage *struct {
		InputTokens       int `json:"input_tokens"`
		CachedInputTokens int `json:"cached_input_tokens"`
		CacheWriteTokens  int `json:"cache_write_input_tokens"`
		OutputTokens      int `json:"output_tokens"`
	} `json:"usage"`
}

type codexItem struct {
	ID               string          `json:"id"`
	Type             string          `json:"type"`
	Text             string          `json:"text"`
	Command          string          `json:"command"`
	AggregatedOutput string          `json:"aggregated_output"`
	ExitCode         *int            `json:"exit_code"`
	Changes          json.RawMessage `json:"changes"`
	Message          string          `json:"message"`
}

// setsSandbox reports whether the agent's own arguments choose a sandbox, in
// which case the backend adds none.
func setsSandbox(args []string) bool {
	for _, a := range args {
		if a == "--sandbox" || a == "-s" || strings.HasPrefix(a, "--sandbox=") ||
			a == "--dangerously-bypass-approvals-and-sandbox" || strings.Contains(a, "sandbox_mode") {
			return true
		}
	}
	return false
}

func filterReadOnlyCodexArgs(customArgs []string) []string {
	out := make([]string, 0, len(customArgs))
	for i := 0; i < len(customArgs); i++ {
		a := customArgs[i]
		switch a {
		case "--dangerously-bypass-approvals-and-sandbox", "--full-auto", "--yolo":
			continue
		case "-s", "--sandbox", "-a", "--ask-for-approval", "--add-dir":
			if i+1 < len(customArgs) {
				i++
			}
			continue
		case "-c", "--config":
			if i+1 < len(customArgs) {
				val := strings.ToLower(customArgs[i+1])
				if strings.Contains(val, "sandbox") || strings.Contains(val, "approval") {
					i++
					continue
				}
			}
		}
		lower := strings.ToLower(a)
		if strings.HasPrefix(lower, "--sandbox=") ||
			strings.HasPrefix(lower, "--ask-for-approval=") ||
			strings.HasPrefix(lower, "--add-dir=") ||
			(strings.HasPrefix(lower, "--config=") && (strings.Contains(lower, "sandbox") || strings.Contains(lower, "approval"))) ||
			strings.Contains(lower, "sandbox_mode") {
			continue
		}
		out = append(out, a)
	}
	return out
}

func codexArgs(prompt string, opts ExecOptions) []string {
	args := []string{"exec"}
	if opts.PriorSessionID != "" {
		args = append(args, "resume", opts.PriorSessionID)
	}
	args = append(args, "--json", "--skip-git-repo-check")
	if !opts.ReadOnly && !setsSandbox(opts.CustomArgs) {
		args = append(args,
			"-c", `sandbox_mode="workspace-write"`,
			"-c", "sandbox_workspace_write.network_access=true")
		if len(opts.WritableDirs) > 0 {
			roots, _ := json.Marshal(opts.WritableDirs)
			args = append(args, "-c", "sandbox_workspace_write.writable_roots="+string(roots))
		}
	}
	if opts.Model != "" {
		args = append(args, "-m", opts.Model)
	}
	if opts.ThinkingLevel != "" {
		args = append(args, "-c", `model_reasoning_effort="`+opts.ThinkingLevel+`"`)
	}
	if opts.ReadOnly {
		args = append(args, filterReadOnlyCodexArgs(opts.CustomArgs)...)
		// Enforce read-only sandbox after user custom arguments so custom flags
		// cannot override sandbox or approval restrictions.
		args = append(args, "--sandbox", "read-only", "-c", `sandbox_mode="read-only"`)
	} else {
		args = append(args, opts.CustomArgs...)
	}
	// codex has no flag for a system prompt, so the agent's instructions lead
	// the prompt of a new session. A resumed session already has them.
	if strings.TrimSpace(opts.Instructions) != "" && opts.PriorSessionID == "" {
		prompt = strings.TrimSpace(opts.Instructions) + "\n\n" + prompt
	}
	return append(args, prompt)
}

func (b *codexBackend) Execute(ctx context.Context, prompt string, opts ExecOptions) (<-chan Msg, <-chan Result, error) {
	cmd := exec.CommandContext(ctx, b.execPath, codexArgs(prompt, opts)...)
	if opts.WorkDir != "" {
		cmd.Dir = opts.WorkDir
	}
	if opts.Env != nil {
		cmd.Env = opts.Env
	}
	Isolate(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}

	msgs := make(chan Msg, 64)
	done := make(chan Result, 1)
	go func() {
		defer close(msgs)
		result := Result{}
		completed := false

		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
		for sc.Scan() {
			var ev codexEvent
			if json.Unmarshal(bytes.TrimSpace(sc.Bytes()), &ev) != nil {
				continue
			}
			switch ev.Type {
			case "thread.started":
				result.SessionID = ev.ThreadID
				msgs <- Msg{Type: "status", SessionID: ev.ThreadID}
			case "item.started":
				if it := ev.Item; it != nil && it.Type == "command_execution" {
					input, _ := json.Marshal(map[string]string{"command": it.Command})
					msgs <- Msg{Type: "tool_use", Tool: "shell", Input: input}
				}
			case "item.completed":
				it := ev.Item
				if it == nil {
					continue
				}
				switch it.Type {
				case "agent_message":
					result.Output = it.Text
					msgs <- Msg{Type: "text", Content: it.Text}
				case "reasoning":
					msgs <- Msg{Type: "thinking", Content: it.Text}
				case "command_execution":
					msgs <- Msg{Type: "tool_result", Tool: "shell", Output: it.AggregatedOutput}
				case "file_change":
					msgs <- Msg{Type: "tool_use", Tool: "edit", Input: it.Changes}
				case "error":
					msgs <- Msg{Type: "error", Content: firstNonEmpty(it.Message, it.Text)}
				}
			case "turn.completed":
				completed = true
				if u := ev.Usage; u != nil {
					result.Usage = []models.TaskUsage{{
						Provider:         "codex",
						Model:            opts.Model,
						InputTokens:      u.InputTokens,
						OutputTokens:     u.OutputTokens,
						CacheReadTokens:  u.CachedInputTokens,
						CacheWriteTokens: u.CacheWriteTokens,
					}}
				}
			case "turn.failed":
				if ev.Error != nil {
					result.Error = ev.Error.Message
				}
			case "error":
				result.Error = ev.Message
				msgs <- Msg{Type: "error", Content: ev.Message}
			}
		}
		waitErr := cmd.Wait()

		switch {
		case ctx.Err() != nil:
			result.Status, result.Error = "cancelled", ctx.Err().Error()
		case completed && waitErr == nil:
			result.Status = "completed"
		default:
			result.Status = "failed"
			result.Error = firstNonEmpty(result.Error, FailureReason(stderr.String(), errString(waitErr)), "codex exited without a result")
		}
		done <- result
	}()
	return msgs, done, nil
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
