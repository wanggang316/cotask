//go:build unix

package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A stopped turn must end although a child of the agent CLI still holds the
// output pipe.
func TestCancelStopsTheChildrenOfTheAgent(t *testing.T) {
	script := filepath.Join(t.TempDir(), "agent")
	body := "#!/bin/bash\necho started\nsleep 60 &\nwait\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, done, err := New("opencode", script).Execute(ctx, "prompt", ExecOptions{})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	cancel()
	select {
	case res := <-done:
		if res.Status != "cancelled" {
			t.Fatalf("status: %q (%s)", res.Status, res.Error)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("the turn did not end after the cancel: a child kept the output pipe open")
	}
}
