package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"
)

// The CLI is released from the main branch as GitHub releases tagged
// cli-v<version>, and published to the Homebrew tap wanggang316/tap.
const (
	releaseTagPrefix = "cli-v"
	brewFormula      = "wanggang316/tap/cotask"
	updateCheckEvery = 24 * time.Hour
)

// releasesURL lists the releases of the repository. Tests point it at a fake.
var releasesURL = "https://api.github.com/repos/wanggang316/cotask/releases?per_page=30"

// updateState is the cached answer of the last check, in ~/.cotask.
type updateState struct {
	CheckedAt time.Time `json:"checkedAt"`
	Latest    string    `json:"latest"`
}

func updateStatePath() (string, error) {
	home, err := cotaskHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "update-check.json"), nil
}

func readUpdateState() updateState {
	var s updateState
	path, err := updateStatePath()
	if err != nil {
		return s
	}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	return s
}

func writeUpdateState(s updateState) {
	path, err := updateStatePath()
	if err != nil {
		return
	}
	if data, err := json.Marshal(s); err == nil {
		_ = os.WriteFile(path, data, 0o600)
	}
}

// fetchLatestVersion asks GitHub for the newest published CLI release.
func fetchLatestVersion(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releasesURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "cotask-cli")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)
		return "", fmt.Errorf("release check: HTTP %d", resp.StatusCode)
	}
	var releases []struct {
		TagName    string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		return "", err
	}
	latest := ""
	for _, r := range releases {
		if r.Draft || r.Prerelease || !strings.HasPrefix(r.TagName, releaseTagPrefix) {
			continue
		}
		v := strings.TrimPrefix(r.TagName, releaseTagPrefix)
		if _, ok := parseVersion(v); !ok {
			continue
		}
		if latest == "" || compareVersions(v, latest) > 0 {
			latest = v
		}
	}
	if latest == "" {
		return "", fmt.Errorf("no cotask CLI release found")
	}
	return latest, nil
}

// Concurrent turns share a refresh. Waiters can leave at their own deadline.
var releaseCheck = make(chan struct{}, 1)

// latestVersion returns the newest release, from the cache when it is
// younger than a day, else from GitHub. force skips the cache.
func latestVersion(ctx context.Context, force bool) (string, error) {
	select {
	case releaseCheck <- struct{}{}:
		defer func() { <-releaseCheck }()
	case <-ctx.Done():
		return readUpdateState().Latest, ctx.Err()
	}
	s := readUpdateState()
	if !force && time.Since(s.CheckedAt) < updateCheckEvery {
		return s.Latest, nil
	}
	v, err := fetchLatestVersion(ctx)
	if err != nil {
		// A separate CLI process can refresh the cache while we wait.
		if newer := readUpdateState(); newer.CheckedAt.After(s.CheckedAt) {
			return newer.Latest, err
		}
		// Do not ask again on every command while GitHub is unreachable.
		s.CheckedAt = time.Now()
		writeUpdateState(s)
		return s.Latest, err
	}
	writeUpdateState(updateState{CheckedAt: time.Now(), Latest: v})
	return v, nil
}

// parseVersion reads "1.2.3" (a leading "v" is allowed) as three numbers.
func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// compareVersions returns -1, 0 or 1. An unparsable version sorts first.
func compareVersions(a, b string) int {
	va, okA := parseVersion(a)
	vb, okB := parseVersion(b)
	switch {
	case !okA && !okB:
		return 0
	case !okA:
		return -1
	case !okB:
		return 1
	}
	for i := range va {
		if va[i] != vb[i] {
			if va[i] < vb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// updateNotice is the line that tells a person a newer CLI exists, or "".
func updateNotice(current, latest string) string {
	if latest == "" || compareVersions(latest, current) <= 0 {
		return ""
	}
	if _, ok := parseVersion(current); !ok {
		return "" // a development build
	}
	return fmt.Sprintf("A new version of cotask is available: %s → %s. Run `cotask upgrade` to update.", current, latest)
}

// shouldCheckForUpdate is false for scripts, agents and CI: the notice is
// only for a person at a terminal, and COTASK_NO_UPDATE_CHECK turns it off.
func shouldCheckForUpdate(current string) bool {
	if os.Getenv("COTASK_NO_UPDATE_CHECK") != "" || os.Getenv("CI") != "" {
		return false
	}
	if _, ok := parseVersion(current); !ok {
		return false
	}
	return term.IsTerminal(int(os.Stderr.Fd()))
}

// isHomebrewInstall tells whether the running binary is one that Homebrew
// installed, so that `brew upgrade` updates it.
func isHomebrewInstall(exe string) bool {
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return strings.Contains(filepath.ToSlash(exe), "/Cellar/cotask/")
}
