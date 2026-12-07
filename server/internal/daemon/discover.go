package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gump/cotask/server/internal/daemon/agent"
	"github.com/gump/cotask/server/internal/models"
)

// discovered is a local agent CLI found on PATH.
type discovered struct {
	Provider string
	ExecPath string
	Version  string
	Problem  string // why a CLI on PATH does not run
}

// agentBinaries maps a CLI binary name to its cotask provider id.
var agentBinaries = []struct {
	bin      string
	provider string
}{
	{"claude", "claude"},
	{"codex", "codex"},
	{"cursor-agent", "cursor"},
	{"opencode", "opencode"},
}

var semverRe = regexp.MustCompile(`\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?`)

// versionTimeout bounds `<cli> --version`. It is long: a Node.js CLI on a
// cold machine, or a new binary that macOS scans on its first run, can take
// many seconds, and a CLI that misses it stays unregistered until the daemon
// starts again.
var versionTimeout = 30 * time.Second

// discoverAgents probes PATH for the supported agent CLIs, except the
// providers in skip, and resolves a version for each one found. The probes run at the same time, so the wait
// for a slow CLI does not add up. found and broken keep the order of
// agentBinaries.
//
// A CLI that is on PATH but does not run, for example after an update that
// did not complete, is not usable: every turn would fail. Such a CLI comes
// back in broken, with the problem, and the daemon does not register it.
func discoverAgents(skip map[string]bool) (found, broken []discovered) {
	probes := make([]*discovered, len(agentBinaries))
	var wg sync.WaitGroup
	for i, a := range agentBinaries {
		if skip[a.provider] {
			continue
		}
		path, err := exec.LookPath(a.bin)
		if err != nil {
			continue
		}
		d := &discovered{Provider: a.provider, ExecPath: path}
		probes[i] = d
		wg.Go(func() {
			var err error
			if d.Version, err = detectVersion(path); err != nil {
				d.Problem = err.Error()
			}
		})
	}
	wg.Wait()
	for _, d := range probes {
		switch {
		case d == nil:
		case d.Problem != "":
			broken = append(broken, *d)
		default:
			found = append(found, *d)
		}
	}
	return found, broken
}

// detectVersion runs `<cli> --version` and extracts the first semver token.
func detectVersion(path string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
	defer cancel()
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Stderr = &stderr
	// A CLI can start a child that keeps the output open after the CLI
	// itself is killed.
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("`%s --version` did not answer in %s", filepath.Base(path), versionTimeout)
	}
	if err != nil {
		return "", errors.New(agent.FailureReason(stderr.String(), err.Error()))
	}
	if m := semverRe.FindString(string(out)); m != "" {
		return m, nil
	}
	return strings.TrimSpace(string(out)), nil
}

func (d discovered) register() models.RuntimeRegister {
	return models.RuntimeRegister{
		Provider: d.Provider,
		Version:  d.Version,
		Name:     providerLabel(d.Provider),
	}
}

func providerLabel(p string) string {
	if p == "" {
		return p
	}
	return strings.ToUpper(p[:1]) + p[1:]
}
