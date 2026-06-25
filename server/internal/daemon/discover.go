package daemon

import (
	"context"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/gump/cotask/server/internal/models"
)

// discovered is a local agent CLI found on PATH.
type discovered struct {
	Provider string
	ExecPath string
	Version  string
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
func discoverAgents() []discovered {
	var out []discovered
	for _, a := range agentBinaries {
		path, err := exec.LookPath(a.bin)
		if err != nil {
			continue
		}
		out = append(out, discovered{
			Provider: a.provider,
			ExecPath: path,
			Version:  detectVersion(path),
		})
	}
	return out
}

// detectVersion runs `<cli> --version` and extracts the first semver token.
func detectVersion(path string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return ""
	}
	if m := semverRe.FindString(string(out)); m != "" {
		return m
	}
	return strings.TrimSpace(string(out))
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
