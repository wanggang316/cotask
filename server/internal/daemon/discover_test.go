//go:build unix

package daemon

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/gump/cotask/server/internal/models"
)

// A CLI that the daemon did not register at its start, for example because
// it did not answer in time, is added by a later probe. The probe adds it
// through the endpoint that keeps the running jobs, and the claim and
// heartbeat loops use it from then on.
func TestReprobeAddsACLIFoundAfterTheStart(t *testing.T) {
	dir := t.TempDir()
	for _, bin := range []string{"claude", "codex"} {
		script := "#!/bin/sh\necho '" + bin + " 1.2.3'\n"
		if err := os.WriteFile(filepath.Join(dir, bin), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)

	var mu sync.Mutex
	var calls []models.RegisterRequest
	fail := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/daemon/runtimes" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var req models.RegisterRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, req)
		if fail {
			http.Error(w, `{"error":"down"}`, http.StatusServiceUnavailable)
			return
		}
		var out models.RegisterResponse
		for _, rr := range req.Runtimes {
			out.Runtimes = append(out.Runtimes, models.Runtime{ID: "rt-" + rr.Provider, Provider: rr.Provider})
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()

	d := &daemonRun{
		client:   newAPIClient(srv.URL, "token"),
		logger:   log.New(io.Discard, "", 0),
		register: models.RegisterRequest{DaemonID: "dmn-1", DeviceName: "Mac"},
	}
	d.runtimes.add([]models.Runtime{{ID: "rt-claude", Provider: "claude"}}, map[string]string{"claude": filepath.Join(dir, "claude")})
	ctx := context.Background()

	// The server is not available: the CLI is not added, and the next probe
	// tries again.
	d.reprobe(ctx)
	if ids, _ := d.runtimes.snapshot(); len(ids) != 1 {
		t.Fatalf("a failed add must not add the runtime: %v", ids)
	}

	mu.Lock()
	fail = false
	mu.Unlock()
	d.reprobe(ctx)
	mu.Lock()
	if len(calls) != 2 {
		t.Fatalf("calls: %+v", calls)
	}
	last := calls[1]
	mu.Unlock()
	if last.DaemonID != "dmn-1" || last.DeviceName != "Mac" || len(last.Runtimes) != 1 ||
		last.Runtimes[0].Provider != "codex" || last.Runtimes[0].Version != "1.2.3" {
		t.Fatalf("only the missing CLI must be sent: %+v", last)
	}
	ids, managed := d.runtimes.snapshot()
	if len(ids) != 2 || ids[1] != "rt-codex" || len(managed) != 2 ||
		managed[1] != (managedRuntime{id: "rt-codex", provider: "codex", execPath: filepath.Join(dir, "codex")}) {
		t.Fatalf("ids %v, managed %+v", ids, managed)
	}

	// Nothing is missing now: the probe does not call the server.
	d.reprobe(ctx)
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 2 {
		t.Fatalf("a probe with nothing new must not call the server: %+v", calls)
	}
}
