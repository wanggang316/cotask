package daemon

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"regexp"
	"strings"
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

// discoverAgents probes PATH for the supported agent CLIs and resolves a
// version for each one found.
//
// A CLI that is on PATH but does not run, for example after an update that
// did not complete, is not usable: every turn would fail. Such a CLI comes
// back in broken, with the problem, and the daemon does not register it.
func discoverAgents() (found, broken []discovered) {
	for _, a := range agentBinaries {
		path, err := exec.LookPath(a.bin)
		if err != nil {
			continue
		}
		d := discovered{Provider: a.provider, ExecPath: path}
		if d.Version, err = detectVersion(path); err != nil {
			d.Problem = err.Error()
			broken = append(broken, d)
			continue
		}
		found = append(found, d)
	}
	return found, broken
}

// detectVersion runs `<cli> --version` and extracts the first semver token.
func detectVersion(path string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Stderr = &stderr
	out, err := cmd.Output()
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
