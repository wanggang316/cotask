package engine

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

var (
	// Safe allowlist for shared EventExec outcome identifiers.
	safeExecOutcomePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	// Safe network URLs and git SSH remotes masked temporarily so path redaction never alters them.
	safeURLPattern = regexp.MustCompile(`(?i)(?:\b(?:https?|ssh|git)://[^\s"'<>|;,\)\]\[]+|\bgit@[A-Za-z0-9._-]+:[^\s"'<>|;,\)\]\[]+)`)
	// UNC network share paths (e.g. \\server\Private Team\Quarterly Report.xlsx), stopping at closing delimiters.
	uncHostPathPattern = regexp.MustCompile(`(^|[\s"'=:(,\[\{])(\\\\[^\s"'<>|;:,\)\]\[]+\\[^\s"'<>|;:,\)\]\[]*(?:(?: +(?:[\p{L}\p{N}._-]+|\[[^:\n\r\]]+\]))+(?:\\[^\s"'<>|;:,\)\]\[]*)+)*(?:\\[^\s"'<>|;:,\)\]\[]*)*(?: +(?:[\p{L}\p{N}._-]+|\[[^:\n\r\]]+\]))*(?: +[\p{L}\p{N}._-]+\.[A-Za-z0-9]{1,10})?)`)
	// Diagnostic-prefixed absolute paths (may contain spaces and Unicode up to ": ", quote, or closing bracket).
	diagHostPathPattern = regexp.MustCompile(`(?i)((?:^|[\s"'=:(,\[\{])(?:stat|lstat|chdir|open|mkdir|mkdirat|rmdir|unlink|rename|remove|readlink|chmod|chown|realpath|git(?:\s+-C)?)\s+)((?:/[^:\n\r"'\)\]]+)|(?:[a-z]:[\\/][^:\n\r"'\)\]]+)|(?:\\\\[^:\n\r"'\)\]]+))`)
	// Quoted absolute paths (may contain spaces and Unicode).
	quotedHostPathPattern = regexp.MustCompile(`(?i)(["'])((?:/[^"'\n\r/]+(?:/[^"'\n\r]+)*)|(?:[a-z]:[\\/][^"'\n\r]+)|(?:\\\\[^"'\n\r]+))(["'])`)
	// Spaced user/volume root paths such as /Users/Full Middle Name/private.
	spacedHomePathPattern = regexp.MustCompile(`(?i)(^|[\s"'=:(,\[\{])(/(?:Users|home|Volumes)/[\p{L}\p{N}._-]+(?: +(?:[\p{L}\p{N}._-]+|\[[^:\n\r\]]+\])){1,6}(?:/[^\s"'<>|;:,\)\]\[]+)*(?: +[\p{L}\p{N}._-]+\.[A-Za-z0-9]{1,10})?)`)
	// Unquoted Unix absolute paths with >= 2 segments, supporting Unicode letters/digits,
	// bracket delimiters, internal balanced [...], multi-word spaces, and trailing spaced filenames.
	unixHostPathPattern = regexp.MustCompile(`(^|[\s"'=:(,\[\{])(/[\p{L}\p{N}._-]+(?:(?:/[^\s"'<>|;:,\)\]\[]+)|(?:(?: +(?:[\p{L}\p{N}._-]+|\[[^:\n\r\]]+\]))+(?:/[^\s"'<>|;:,\)\]\[]+)+))+(?:(?: +[\p{L}\p{N}._-]+)*\.[\p{L}\p{N}]{1,10}|(?: +[\p{L}\p{N}._-]+\.[\p{L}\p{N}]{1,10}))?)`)
	// Known single-segment top-level Unix roots (e.g. /tmp, /private, /var, /opt, /Users).
	unixKnownRootPattern = regexp.MustCompile(`(?i)(^|[\s"'=:(,\[\{])(/(?:Users|home|private|var|tmp|opt|Volumes|mnt|srv|etc|root|workspaces?)(?:(?:/[^\s"'<>|;:,\)\]\[]*)|(?:(?: +(?:[\p{L}\p{N}._-]+|\[[^:\n\r\]]+\]))+(?:/[^\s"'<>|;:,\)\]\[]+)+))*(?: +[\p{L}\p{N}._-]+\.[\p{L}\p{N}]{1,10})?)`)
	// Windows drive paths including Unicode, internal brackets, multi-word spaces, and trailing spaced filenames.
	winHostPathPattern = regexp.MustCompile(`(?i)(^|[\s"'=:(,\[\{])([a-z]:[\\/][^\s"'<>|;:,\)\]\[]*(?:(?: +(?:[\p{L}\p{N}._-]+|\[[^:\n\r\]]+\]))+(?:[\\/][^\s"'<>|;:,\)\]\[]*)+)*(?: +[\p{L}\p{N}._-]+\.[\p{L}\p{N}]{1,10})?)`)
	// Conservative detector used by RedactSharedValue to suppress entire path-bearing keys/values.
	anyHostPathHintPattern = regexp.MustCompile(`(?i)(?:^|[\s"'=:(,\[\{])(?:\\\\[^\s\\]+\\[^\s\\]+|[a-z]:[\\/]|/[\p{L}\p{N}._-]+/[\p{L}\p{N}._-]+|/(?:Users|home|private|var|tmp|opt|Volumes|mnt|srv|etc|root|workspaces?)(?:$|[/\s"'<>|;:,\)\]]))`)
)

// SafeExecOutcome validates a command step's outcome for shared EventExec
// events against a strict identifier allowlist, returning "completed" for any
// non-identifier or path-bearing value while preserving internal routing.
func SafeExecOutcome(outcome string) string {
	trimmed := strings.TrimSpace(outcome)
	if safeExecOutcomePattern.MatchString(trimmed) {
		return trimmed
	}
	return "completed"
}

func collectKnownPaths(tc *Context, extraPaths ...string) []string {
	var known []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		p = strings.TrimRight(p, `/\`)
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
	sort.Slice(known, func(i, j int) bool { return len(known[i]) > len(known[j]) })
	return known
}

func containsHostPath(s string, tc *Context, extraPaths ...string) bool {
	if s == "" {
		return false
	}
	masked := safeURLPattern.ReplaceAllString(s, " ")
	for _, p := range collectKnownPaths(tc, extraPaths...) {
		if strings.Contains(masked, p) {
			return true
		}
	}
	if anyHostPathHintPattern.MatchString(masked) {
		return true
	}
	return RedactHostPaths(s, tc, extraPaths...) != s
}

// RedactHostPaths replaces known local workspace/resource paths and absolute
// host filesystem paths (Unix, Unicode, Windows drive, UNC, bracketed, quoted,
// multi-space segments, and trailing spaced filenames) with "<local-path>" while
// preserving safe URLs and relative git refs.
func RedactHostPaths(msg string, tc *Context, extraPaths ...string) string {
	if msg == "" {
		return msg
	}
	// Mask safe URLs and git SSH remotes first so path redaction preserves them.
	var maskedURLs []string
	msg = safeURLPattern.ReplaceAllStringFunc(msg, func(u string) string {
		idx := len(maskedURLs)
		maskedURLs = append(maskedURLs, u)
		return fmt.Sprintf("\x00COTASK_URL_%d\x00", idx)
	})

	known := collectKnownPaths(tc, extraPaths...)
	// Replace longest known paths first, consuming full subpath continuations
	// (including internal balanced [...], multi-word spaces, Unicode, and spaced filenames).
	for _, p := range known {
		re := regexp.MustCompile(regexp.QuoteMeta(p) + `(?:[\\/][^\s"'<>|;:,\)\]\[]*(?:(?: +(?:[\p{L}\p{N}._-]+|\[[^:\n\r\]]+\]))+(?:[\\/][^\s"'<>|;:,\)\]\[]*)+)*)*(?:(?: +[\p{L}\p{N}._-]+)*\.[\p{L}\p{N}]{1,10})?($|[\s"'<>|;:,\)\]])`)
		msg = re.ReplaceAllString(msg, "<local-path>${1}")
	}
	msg = uncHostPathPattern.ReplaceAllString(msg, "${1}<local-path>")
	msg = diagHostPathPattern.ReplaceAllString(msg, "${1}<local-path>")
	msg = quotedHostPathPattern.ReplaceAllString(msg, "${1}<local-path>${3}")
	msg = spacedHomePathPattern.ReplaceAllString(msg, "${1}<local-path>")
	msg = unixHostPathPattern.ReplaceAllString(msg, "${1}<local-path>")
	msg = unixKnownRootPattern.ReplaceAllString(msg, "${1}<local-path>")
	msg = winHostPathPattern.ReplaceAllString(msg, "${1}<local-path>")

	for idx, u := range maskedURLs {
		msg = strings.ReplaceAll(msg, fmt.Sprintf("\x00COTASK_URL_%d\x00", idx), u)
	}
	return msg
}

// SafeWorkspaceErrorCategory maps unstructured daemon workspace failure text to
// a safe, constant, path-free error category for shared attention reasons and
// room status details while keeping raw daemon diagnostics owner-only.
func SafeWorkspaceErrorCategory(status, rawErr string) string {
	if status == JobCancelled {
		return "the workspace job was stopped"
	}
	low := strings.ToLower(strings.TrimSpace(rawErr))
	if low == "" {
		return "the workspace job was stopped"
	}
	switch {
	case strings.Contains(low, "permission denied"):
		return "permission denied accessing workspace"
	case strings.Contains(low, "no such file") || strings.Contains(low, "does not exist") || strings.Contains(low, "not found"):
		return "workspace directory or repository was not found"
	case strings.Contains(low, "not a directory"):
		return "workspace path is not a directory"
	case strings.Contains(low, "symlink"):
		return "workspace path uses a disallowed symlink"
	case strings.Contains(low, "overlap") || strings.Contains(low, "filesystem root") || strings.Contains(low, "volume root"):
		return "workspace path violates storage boundaries"
	case strings.Contains(low, "sparse"):
		return "sparse checkout configuration failed"
	case strings.Contains(low, "timed out") || strings.Contains(low, "deadline exceeded"):
		return "workspace preparation timed out"
	case strings.Contains(low, "git ") || strings.Contains(low, "worktree") || strings.Contains(low, "clone") || strings.Contains(low, "branch"):
		return "git workspace operation failed"
	default:
		return "workspace preparation failed; inspect daemon logs for details"
	}
}

// SafeDaemonJobError maps unstructured daemon job errors exclusively to
// constant, allowlisted, path-free diagnostic categories for shared room events,
// attention reasons, and status details. Raw job.Error strings are never echoed
// into shared state and remain owner-only on agent_tasks.error.
func SafeDaemonJobError(kind JobKind, status, rawErr string, _ *Context, _ ...string) string {
	if kind == JobWorkspace {
		return SafeWorkspaceErrorCategory(status, rawErr)
	}
	if status == JobCancelled {
		if kind == JobExec {
			return "the command was stopped"
		}
		return "the turn was stopped"
	}
	trimmed := strings.TrimSpace(rawErr)
	if trimmed == "" {
		if kind == JobExec {
			return "the command was stopped"
		}
		return ""
	}
	if trimmed == HeartbeatExpired {
		return HeartbeatExpired
	}
	low := strings.ToLower(trimmed)
	switch {
	case strings.Contains(low, "daemon restarted"):
		return "daemon restarted"
	case strings.Contains(low, "timed out") || strings.Contains(low, "deadline exceeded"):
		if kind == JobExec {
			return "the command timed out"
		}
		return "the turn timed out"
	case strings.Contains(low, "unauthorized") || strings.Contains(low, "authentication") || strings.Contains(low, "status 401"):
		return "authentication failed"
	case strings.Contains(low, "permission denied") || strings.Contains(low, "forbidden") || strings.Contains(low, "status 403"):
		return "permission denied"
	case strings.Contains(low, "no such file") || strings.Contains(low, "does not exist") || strings.Contains(low, "not found"):
		return "file or directory not found"
	case strings.Contains(low, "git ") || strings.Contains(low, "worktree") || strings.Contains(low, "clone"):
		return "git operation failed"
	default:
		if kind == JobExec {
			return "the command failed"
		}
		return "the agent turn failed"
	}
}

func redactStructuredString(s string, tc *Context, extraPaths ...string) string {
	if containsHostPath(s, tc, extraPaths...) {
		return "<local-path>"
	}
	return s
}

// RedactSharedValue normalizes structured payloads into standard JSON values
// (map[string]any, []any, string, bool, float64, nil) and recursively sanitizes
// both map keys and string values. Any key or leaf string containing a host
// path is conservatively suppressed to "<local-path>" so partial filenames or
// bracketed path segments never leak into shared room events.
func RedactSharedValue(v any, tc *Context, extraPaths ...string) any {
	if v == nil {
		return nil
	}
	switch x := v.(type) {
	case string:
		return redactStructuredString(x, tc, extraPaths...)
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return v
	case map[string]any:
		if len(x) == 0 {
			return x
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make(map[string]any, len(x))
		for _, k := range keys {
			rk := redactStructuredString(k, tc, extraPaths...)
			if _, exists := out[rk]; exists {
				for n := 2; ; n++ {
					cand := fmt.Sprintf("%s#%d", rk, n)
					if _, dup := out[cand]; !dup {
						rk = cand
						break
					}
				}
			}
			out[rk] = RedactSharedValue(x[k], tc, extraPaths...)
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
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return redactStructuredString(fmt.Sprint(v), tc, extraPaths...)
		}
		var normalized any
		if err := json.Unmarshal(b, &normalized); err != nil {
			return redactStructuredString(string(b), tc, extraPaths...)
		}
		return RedactSharedValue(normalized, tc, extraPaths...)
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
