package engine

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

var (
	// Diagnostic-prefixed absolute paths (may contain spaces up to ": " or quote).
	diagHostPathPattern = regexp.MustCompile(`(?i)((?:^|[\s"'=:(,])(?:stat|lstat|chdir|open|mkdir|mkdirat|rmdir|unlink|rename|remove|readlink|chmod|chown|realpath|git(?:\s+-C)?)\s+)((?:/[^:\n\r"']+)|(?:[a-z]:[\\/][^:\n\r"']+))`)
	// Quoted absolute paths (may contain spaces).
	quotedHostPathPattern = regexp.MustCompile(`(?i)(["'])((?:/[^"'\n\r/]+(?:/[^"'\n\r]+)*)|(?:[a-z]:[\\/][^"'\n\r]+))(["'])`)
	// Spaced user/volume root paths such as /Users/Full Name/private.
	spacedHomePathPattern = regexp.MustCompile(`(?i)(^|[\s"'=:(,])(/(?:Users|home|Volumes)/[A-Za-z0-9._-]+(?: [A-Za-z0-9._-]+){1,4}(?:/[^\s"'<>|;:,\)\]]+)*)`)
	// General Unix absolute paths with >= 2 segments (covers custom roots like /data/local/team)
	// without matching URLs (https://...) or relative refs (origin/main, cotask/eng-1).
	unixHostPathPattern = regexp.MustCompile(`(^|[\s"'=:(,])(/[A-Za-z0-9._-]+(?:/[^\s"'<>|;:,\)\]]+)+)`)
	// Known single-segment top-level Unix roots (e.g. /tmp, /private, /var, /opt, /Users).
	unixKnownRootPattern = regexp.MustCompile(`(?i)(^|[\s"'=:(,])(/(?:Users|home|private|var|tmp|opt|Volumes|mnt|srv|etc|root|workspaces?)(?:/[^\s"'<>|;:,\)\]]*)*)`)
	// Windows drive paths (e.g. C:\Users\alice\repo or D:/work/repo).
	winHostPathPattern = regexp.MustCompile(`(?i)(^|[\s"'=:(,])([a-z]:[\\/][^\s"'<>|;:,\)\]]*)`)
)

// RedactHostPaths replaces known local workspace/resource paths and absolute
// host filesystem paths in daemon/runtime failure messages with "<local-path>"
// before writing them to shared room events, attention reasons, or room status.
func RedactHostPaths(msg string, tc *Context, extraPaths ...string) string {
	if msg == "" {
		return msg
	}
	var known []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" && p != "/" {
			known = append(known, p)
		}
	}
	if tc != nil {
		if tc.Workspace != nil {
			add(tc.Workspace.Path)
			add(tc.Workspace.ManifestPath)
			for _, r := range tc.Workspace.Resources {
				add(r.Path)
			}
		}
		for _, pc := range tc.PendingCleanups {
			add(pc.Path)
			add(pc.Root)
		}
	}
	for _, p := range extraPaths {
		add(p)
	}
	// Replace longest known paths first so nested subpaths are redacted cleanly.
	sort.Slice(known, func(i, j int) bool { return len(known[i]) > len(known[j]) })
	for _, p := range known {
		msg = strings.ReplaceAll(msg, p, "<local-path>")
	}
	msg = diagHostPathPattern.ReplaceAllString(msg, "${1}<local-path>")
	msg = quotedHostPathPattern.ReplaceAllString(msg, "${1}<local-path>${3}")
	msg = spacedHomePathPattern.ReplaceAllString(msg, "${1}<local-path>")
	msg = unixHostPathPattern.ReplaceAllString(msg, "${1}<local-path>")
	msg = unixKnownRootPattern.ReplaceAllString(msg, "${1}<local-path>")
	msg = winHostPathPattern.ReplaceAllString(msg, "${1}<local-path>")
	return msg
}

// RedactSharedValue recursively sanitizes host filesystem paths from strings,
// maps, and slices before persisting them to shared room events.
func RedactSharedValue(v any, tc *Context, extraPaths ...string) any {
	switch x := v.(type) {
	case string:
		return RedactHostPaths(x, tc, extraPaths...)
	case map[string]any:
		if len(x) == 0 {
			return x
		}
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = RedactSharedValue(val, tc, extraPaths...)
		}
		return out
	case []any:
		if len(x) == 0 {
			return x
		}
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = RedactSharedValue(val, tc, extraPaths...)
		}
		return out
	case []string:
		if len(x) == 0 {
			return x
		}
		out := make([]string, len(x))
		for i, val := range x {
			out[i] = RedactHostPaths(val, tc, extraPaths...)
		}
		return out
	default:
		return v
	}
}

const (
	maxProjectOverviewRunes       = 8000
	projectOverviewTruncatedLabel = "\n[truncated]"
)

// FormatProjectOverview renders a fenced, UTF-8 rune-bounded "## Project overview"
// section containing the project's description and safe resource metadata.
// It never includes any user's local_path and returns "" when both description
// and resources are empty.
func FormatProjectOverview(description string, resources []ProjectResourceSummary) string {
	desc := strings.TrimSpace(description)
	if desc == "" && len(resources) == 0 {
		return ""
	}
	var body strings.Builder
	if desc != "" {
		body.WriteString(desc)
	}
	if len(resources) > 0 {
		if body.Len() > 0 {
			body.WriteString("\n\n")
		}
		body.WriteString("Resources:\n")
		for _, r := range resources {
			body.WriteString("- ")
			if r.IsPrimary {
				body.WriteString("[primary] ")
			}
			body.WriteString(r.Kind)
			if name := strings.TrimSpace(r.Name); name != "" {
				body.WriteString(": ")
				body.WriteString(name)
			}
			if r.RepoURL != "" {
				body.WriteString(" | repo: ")
				body.WriteString(r.RepoURL)
			}
			if r.BaseBranch != "" {
				body.WriteString(" | branch: ")
				body.WriteString(r.BaseBranch)
			}
			if len(r.SparsePaths) > 0 {
				body.WriteString(" | sparse: ")
				body.WriteString(strings.Join(r.SparsePaths, ", "))
			}
			if r.ExecutionMode != "" {
				body.WriteString(" | mode: ")
				body.WriteString(r.ExecutionMode)
			}
			body.WriteByte('\n')
		}
	}

	var buf [6]byte
	_, _ = rand.Read(buf[:])
	tag := "COTASK_TEXT_" + hex.EncodeToString(buf[:])
	prefix := "## Project overview\n\n<<" + tag + "\n"
	suffix := "\n" + tag + ">>"

	content := strings.TrimRight(body.String(), "\n")
	budget := maxProjectOverviewRunes - utf8.RuneCountInString(prefix) - utf8.RuneCountInString(suffix)
	if budget < 0 {
		budget = 0
	}
	if utf8.RuneCountInString(content) > budget {
		markerRunes := utf8.RuneCountInString(projectOverviewTruncatedLabel)
		keep := budget - markerRunes
		if keep < 0 {
			keep = 0
		}
		runes := []rune(content)
		content = string(runes[:keep]) + projectOverviewTruncatedLabel
	}
	return prefix + content + suffix
}

func formatWorkspaceSection(ws *Workspace) string {
	if ws == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n## Workspace\n\n")
	switch {
	case ws.ExecutionMode == "in_place":
		if ws.Git {
			fmt.Fprintf(&b, "The working directory is the local repository in place (no separate worktree). Branch: %s. Base branch: %s.\n", fence(ws.Branch), fence(ws.Base))
		} else {
			b.WriteString("The working directory is the local directory in place (no separate worktree).\n")
		}
	case ws.Git:
		fmt.Fprintf(&b, "The working directory is a git worktree of the repository. Branch: %s. Base branch: %s.\n", fence(ws.Branch), fence(ws.Base))
	default:
		b.WriteString("The working directory is an empty directory, not a git repository.\n")
	}
	if ws.ManifestPath != "" {
		b.WriteString("Resolved project resources manifest: read the JSON file at `$COTASK_PROJECT_RESOURCES` for resolved filesystem paths.\n")
	}
	var secondary []ProvisionedResource
	for _, r := range ws.Resources {
		if !r.IsPrimary && (r.Path != "" || r.ID != "") && r.Path != ws.Path {
			secondary = append(secondary, r)
		}
	}
	if len(secondary) > 0 {
		b.WriteString("\nAdditional project resources (see `$COTASK_PROJECT_RESOURCES` for paths):\n")
		for _, r := range secondary {
			mode := r.ExecutionMode
			if mode == "" {
				mode = "worktree"
			}
			idLabel := r.ID
			if idLabel == "" {
				idLabel = "resource"
			}
			fmt.Fprintf(&b, "- `%s` %s (%s, mode: `%s`)", idLabel, fence(r.Name), r.Kind, mode)
			if r.Branch != "" {
				fmt.Fprintf(&b, " branch: %s", fence(r.Branch))
			}
			if len(r.SparsePaths) > 0 {
				fmt.Fprintf(&b, " sparse: %s", fence(strings.Join(r.SparsePaths, ", ")))
			}
			b.WriteByte('\n')
		}
	}
	return b.String()
}
