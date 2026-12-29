package agent

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

// genericBackend is a one-shot fallback for providers without a streaming
// parser. It runs `<cli> -p <prompt>` (or `<cli> run <prompt>` for opencode)
// and emits the whole stdout as a single final text Result.
type genericBackend struct {
	provider string
	execPath string
}

func (b *genericBackend) Execute(ctx context.Context, prompt string, opts ExecOptions) (<-chan Msg, <-chan Result, error) {
	if opts.ReadOnly {
		return nil, nil, fmt.Errorf("provider %q does not support read-only scans", b.provider)
	}
	var args []string
	if b.provider == "opencode" {
		args = []string{"run", prompt}
	} else {
		args = []string{"-p", prompt}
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

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}

	msgs := make(chan Msg, 8)
	done := make(chan Result, 1)
	go func() {
		defer close(msgs)
		out, _ := io.ReadAll(stdout)
		werr := cmd.Wait()
		text := string(out)
		if strings.TrimSpace(text) != "" {
			msgs <- Msg{Type: "text", Content: text}
		}
		if werr != nil {
			if ctx.Err() != nil {
				done <- Result{Status: "cancelled", Output: text, Error: ctx.Err().Error()}
				return
			}
			done <- Result{
				Status: "failed",
				Output: text,
				Error:  FailureReason(stderr.String(), werr.Error()),
			}
			return
		}
		done <- Result{Status: "completed", Output: text}
	}()
	return msgs, done, nil
}
