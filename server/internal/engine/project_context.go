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

// asciiCI converts every ASCII letter in word into an explicit [Aa] pair
// without Go RE2 (?i), avoiding Unicode simple case folding (U+212A 'K' and
// U+017F 'ſ'). Non-letter characters are escaped via regexp.QuoteMeta.
func asciiCI(word string) string {
	var b strings.Builder
	for i := 0; i < len(word); i++ {
		c := word[i]
		switch {
		case c >= 'a' && c <= 'z':
			b.WriteByte('[')
			b.WriteByte(c - 'a' + 'A')
			b.WriteByte(c)
			b.WriteByte(']')
		case c >= 'A' && c <= 'Z':
			b.WriteByte('[')
			b.WriteByte(c)
			b.WriteByte(c - 'A' + 'a')
			b.WriteByte(']')
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	return b.String()
}

func asciiCIAlt(words ...string) string {
	parts := make([]string, len(words))
	for i, w := range words {
		parts[i] = asciiCI(w)
	}
	return `(?:` + strings.Join(parts, "|") + `)`
}

var (
	// Explicit ASCII case-insensitive Unix top-level roots and diagnostic verbs
	// without Go RE2 (?i), preventing Unicode simple case folding from matching
	// U+212A (K) or U+017F (ſ).
	asciiKnownUnixRoots = asciiCIAlt("users", "home", "private", "var", "tmp", "opt", "volumes", "mnt", "srv", "etc", "root", "workspaces", "workspace")
	asciiHomeUnixRoots  = asciiCIAlt("users", "home", "volumes")
	asciiDiagPrefixes   = `(?:` + asciiCIAlt(
		"stat", "lstat", "fstat", "chdir", "open", "mkdirat", "mkdir", "rmdir",
		"unlink", "rename", "remove", "readlink", "symlink", "readdir", "scandir",
		"readfile", "writefile", "chmod", "chown", "realpath", "access", "fork/exec", "exec",
	) + `|` + asciiCI("git") + `(?:\s+` + asciiCIAlt("-c", "--git-dir", "--work-tree") + `)?)`

	// Safe allowlist for shared EventExec outcome identifiers.
	safeExecOutcomePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	// Strict positive RFC 3986 ASCII network URL base without (?i) Unicode case
	// folding (so [A-Za-z] never matches U+212A 'K' or U+017F 'ſ'), excluding
	// ?query, #fragment, Unicode spaces, CJK/Unicode punctuation, and diagnostic
	// delimiters (":", ",", ";", quotes, brackets), plus ASCII git SSH remotes.
	safeURLBasePattern = regexp.MustCompile(`(?:\b` + asciiCIAlt("https", "http", "ssh", "git") + `://(?:[A-Za-z0-9._~%-]+(?::[A-Za-z0-9._~%-]*)?@)?(?:[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)*|\[[0-9A-Fa-f:.]+\])(?::[0-9]{1,5})?(?:/[A-Za-z0-9._~%!$&*+=@-]*)*|\b` + asciiCI("git") + `@[A-Za-z0-9.-]+:[A-Za-z0-9._~%!$&*+=@/-]+)`)
	// UNC network share paths (e.g. \\server\Private Team\Quarterly Report.xlsx).
	uncHostPathPattern = regexp.MustCompile(`(^|[^A-Za-z0-9._\\/-])(\\\\[^\s\p{Z}"'<>|;:,]+\\[^\s\p{Z}"'<>|;:,]*(?:(?: +(?:[\p{L}\p{N}._-]+|\[[^:\n\r\]]+\]|\([^:\n\r()]+\)))+(?:\\[^\s\p{Z}"'<>|;:,]*)+)*(?:\\[^\s\p{Z}"'<>|;:,]*)*(?: +(?:[\p{L}\p{N}._-]+|\[[^:\n\r\]]+\]|\([^:\n\r()]+\)))*(?: +[\p{L}\p{N}._-]+\.[A-Za-z0-9]{1,10})?)`)
	// Diagnostic-prefixed absolute paths (may contain spaces, brackets, and Unicode up to ": " or quote).
	diagHostPathPattern = regexp.MustCompile(`((?:^|[^A-Za-z0-9._/-])` + asciiDiagPrefixes + `\s+)((?:/+[^:\n\r"']+)|(?:[A-Za-z]:[\\/][^:\n\r"']+)|(?:\\\\[^:\n\r"']+))`)
	// Quoted absolute paths (may contain spaces, Unicode, and repeated slashes).
	quotedHostPathPattern = regexp.MustCompile(`(["'])((?:/+[^"'\n\r/]+(?:/+[^"'\n\r]+)*)|(?:[A-Za-z]:[\\/][^"'\n\r]+)|(?:\\\\[^"'\n\r]+))(["'])`)
	// Joined short/long CLI flags immediately followed by an absolute path
	// (e.g. -I/opt/private/include, -isystem/opt/private/include, --sysroot=/opt/private),
	// preceded by start-of-string or any non-ASCII-alphanumeric rune (including ':', U+00A0, U+212A, U+017F, and Unicode).
	flagHostPathPattern = regexp.MustCompile(`((?:^|[^A-Za-z0-9])-{1,2}[A-Za-z][A-Za-z0-9_-]*=?)((?:/+[^\s\p{Z}"'<>|;:,/]+(?:(?:/+[^\s\p{Z}"'<>|;:,/]*)|(?:(?: +(?:[\p{L}\p{N}._-]+|\[[^:\n\r\]]+\]|\([^:\n\r()]+\)))+(?:/+[^\s\p{Z}"'<>|;:,/]+)+))*(?:(?: +[\p{L}\p{N}._-]+)*\.[\p{L}\p{N}]{1,10})?)|(?:[A-Za-z]:[\\/][^\s\p{Z}"'<>|;:,]+)|(?:\\\\[^\s\p{Z}"'<>|;:,]+))`)
	// Spaced user/volume root paths such as /Users/Full Middle Name/private.
	spacedHomePathPattern = regexp.MustCompile(`(^|[^A-Za-z0-9._/-])(/+` + asciiHomeUnixRoots + `/+[\p{L}\p{N}._-]+(?: +(?:[\p{L}\p{N}._-]+|\[[^:\n\r\]]+\]|\([^:\n\r()]+\))){1,6}(?:/+[^\s\p{Z}"'<>|;:,]+)*(?: +[\p{L}\p{N}._-]+\.[A-Za-z0-9]{1,10})?)`)
	// Unquoted Unix absolute paths with >= 2 segments (including repeated leading
	// and internal slashes "/+"), preceded by start-of-string or ANY
	// non-[A-Za-z0-9._-/] delimiter (including non-ASCII symbols such as "→", "：", "K", "ſ"),
	// supporting Unicode, adjacent/internal [...], balanced (...), path-internal "]"
	// before "/", multi-word spaces, and trailing spaced filenames.
	unixHostPathPattern = regexp.MustCompile(`(^|[^A-Za-z0-9._/-])(/+[^\s\p{Z}"'<>|;:,/]+(?:(?:/+[^\s\p{Z}"'<>|;:,/]+)|(?:(?: +(?:[\p{L}\p{N}._-]+|\[[^:\n\r\]]+\]|\([^:\n\r()]+\)))+(?:/+[^\s\p{Z}"'<>|;:,/]+)+))+(?:(?: +[\p{L}\p{N}._-]+)*\.[\p{L}\p{N}]{1,10}|(?: +[\p{L}\p{N}._-]+\.[\p{L}\p{N}]{1,10}))?)`)
	// Known single-segment top-level Unix roots (e.g. /tmp, /private, /var, /opt, /Users).
	unixKnownRootPattern = regexp.MustCompile(`(^|[^A-Za-z0-9._/-])(/+` + asciiKnownUnixRoots + `(?:(?:/+[^\s\p{Z}"'<>|;:,/]*)|(?:(?: +(?:[\p{L}\p{N}._-]+|\[[^:\n\r\]]+\]|\([^:\n\r()]+\)))+(?:/+[^\s\p{Z}"'<>|;:,/]+)+))*(?: +[\p{L}\p{N}._-]+\.[\p{L}\p{N}]{1,10})?)`)
	// Windows drive paths including Unicode, internal brackets, balanced parens, multi-word spaces, and trailing spaced filenames.
	winHostPathPattern = regexp.MustCompile(`(^|[^A-Za-z0-9._/-])([A-Za-z]:[\\/][^\s\p{Z}"'<>|;:,]*(?:(?: +(?:[\p{L}\p{N}._-]+|\[[^:\n\r\]]+\]|\([^:\n\r()]+\)))+(?:[\\/][^\s\p{Z}"'<>|;:,]*)+)*(?: +[\p{L}\p{N}._-]+\.[A-Za-z0-9]{1,10})?)`)
	// Conservative detector used by RedactSharedValue to suppress entire path-bearing keys/values.
	anyHostPathHintPattern = regexp.MustCompile(`(?:(?:^|[^A-Za-z0-9._/-])(?:\\\\[^\s\p{Z}\\]+\\[^\s\p{Z}\\]+|[A-Za-z]:[\\/]|/+[^\s\p{Z}"'<>|;:,/]+/+[^\s\p{Z}"'<>|;:,/]+|/+` + asciiKnownUnixRoots + `(?:$|[/\s\p{Z}"'<>|;:,\)\]]))|(?:(?:^|[^A-Za-z0-9])-{1,2}[A-Za-z][A-Za-z0-9_-]*=?(?:/+[^\s\p{Z}"'<>|;:,/]+|[A-Za-z]:[\\/]|\\\\)))`)
)

// trimToStrictASCIIURL truncates u before the first byte outside printable
// non-space ASCII (0x21..0x7e) so non-ASCII bytes can never be masked as URL data.
func trimToStrictASCIIURL(u string) (asciiURL, remainder string) {
	for i := 0; i < len(u); i++ {
		b := u[i]
		if b < 0x21 || b > 0x7e {
			return u[:i], u[i:]
		}
	}
	return u, ""
}

func replaceSafeURLBases(msg string, fn func(u string) string) string {
	return safeURLBasePattern.ReplaceAllStringFunc(msg, func(m string) string {
		u, rem := trimToStrictASCIIURL(m)
		if u == "" {
			return m
		}
		return fn(u) + rem
	})
}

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

// splitBalancedWrapper trims unmatched trailing closing wrapper characters (']',
// ')') from a matched path token so "failed [/custom/Full Name/private/file]"
// preserves its outer closing ']' while "open /dir]/private/file: denied" and
// "/data/team[Secret]/private/file" keep internal brackets inside the path.
func splitBalancedWrapper(path string) (trimmedPath, trailing string) {
	for len(path) > 0 {
		last := path[len(path)-1]
		if last == ']' && strings.Count(path, "]") > strings.Count(path, "[") {
			path = path[:len(path)-1]
			trailing = "]" + trailing
			continue
		}
		if last == ')' && strings.Count(path, ")") > strings.Count(path, "(") {
			path = path[:len(path)-1]
			trailing = ")" + trailing
			continue
		}
		break
	}
	return path, trailing
}

func replaceWithBalancedWrapper(re *regexp.Regexp, msg string) string {
	return re.ReplaceAllStringFunc(msg, func(m string) string {
		sub := re.FindStringSubmatchIndex(m)
		if len(sub) < 6 {
			return m
		}
		prefix := m[sub[2]:sub[3]]
		body := m[sub[4]:sub[5]]
		_, trailing := splitBalancedWrapper(body)
		return prefix + "<local-path>" + trailing
	})
}

func containsHostPath(s string, tc *Context, extraPaths ...string) bool {
	if s == "" {
		return false
	}
	// Check known configured local_path prefixes BEFORE masking URLs so query
	// parameters carrying configured paths (e.g. ?path=/data/team/secret) match.
	for _, p := range collectKnownPaths(tc, extraPaths...) {
		if strings.Contains(s, p) {
			return true
		}
	}
	// Mask only strict ASCII safe URL bases (keeping ?query, #fragment, and any
	// non-ASCII boundary exposed for path checks).
	masked := replaceSafeURLBases(s, func(string) string { return " " })
	if anyHostPathHintPattern.MatchString(masked) {
		return true
	}
	return RedactHostPaths(s, tc, extraPaths...) != s
}

// RedactHostPaths replaces known local workspace/resource paths and absolute
// host filesystem paths (Unix, Unicode, Windows drive, UNC, joined CLI flags,
// URL query paths, non-ASCII delimiters, adjacent/internal brackets, multi-space
// segments, and trailing spaced filenames) with "<local-path>" while preserving
// ordinary repository URLs and relative git refs.
func RedactHostPaths(msg string, tc *Context, extraPaths ...string) string {
	if msg == "" {
		return msg
	}
	known := collectKnownPaths(tc, extraPaths...)

	// Redact known configured local_path prefixes inside URL bases BEFORE URL
	// masking, choosing the earliest match start index (and longest prefix on tie)
	// so overlapping prefixes (e.g. /data/team and /secret/deeper against
	// https://host/data/team/secret/deeper) redact cleanly to https://host/<local-path>.
	// Ordinary repository URLs (https://github.com/org/repo) stay intact, and
	// everything after the ASCII URL base (?query, #fragment, Unicode spaces, CJK,
	// arrows, diagnostic punctuation) remains exposed for path redaction below.
	var maskedURLs []string
	msg = replaceSafeURLBases(msg, func(u string) string {
		redacted := u
		bestIdx := -1
		var bestPrefix string
		for _, p := range known {
			if idx := strings.Index(redacted, p); idx >= 0 {
				if bestIdx < 0 || idx < bestIdx || (idx == bestIdx && len(p) > len(bestPrefix)) {
					bestIdx = idx
					bestPrefix = p
				}
			}
		}
		if bestIdx >= 0 {
			prefix := redacted[:bestIdx]
			if strings.HasPrefix(bestPrefix, "/") && !strings.HasSuffix(prefix, "/") {
				prefix += "/"
			}
			redacted = prefix + "<local-path>"
		}
		idx := len(maskedURLs)
		maskedURLs = append(maskedURLs, redacted)
		return fmt.Sprintf("\x00COTASK_URL_%d\x00", idx)
	})

	// Replace all known prefixes in a single leftmost-first (earliest-start,
	// longest-on-tie) pass so overlapping prefixes never produce double
	// "<local-path><local-path>" substitutions. Consumes full subpath
	// continuations including adjacent [...], internal brackets, balanced
	// parenthesized suffixes such as "(copy)" or "(1)", multi-word spaces,
	// trailing spaced filenames, and extensionless spaced final names before
	// immediate or whitespace-separated diagnostic delimiters (preserving the
	// horizontal whitespace and delimiter verbatim).
	if len(known) > 0 {
		quoted := make([]string, len(known))
		for i, p := range known {
			quoted[i] = regexp.QuoteMeta(p)
		}
		knownAlt := `(?:` + strings.Join(quoted, "|") + `)`
		plainWord := `[._-]*[\p{L}\p{N}][\p{L}\p{N}._-]*`
		groupSeg := `(?:\[[^:\n\r\[\]]+\]|\([^:\n\r()]+\))`
		spacedWord := `(?:` + plainWord + `(?:` + groupSeg + `(?:\.[\p{L}\p{N}._-]+)?)*|` + groupSeg + `+(?:\.[\p{L}\p{N}._-]+)?)`
		subpath := `(?:[\\/]+[^\s\p{Z}"'<>|;:,]*(?:(?: +` + spacedWord + `)+(?:[\\/]+[^\s\p{Z}"'<>|;:,]*)+)*)`
		tailDelim := `($|[\n\r:;,"'\)\]|→⇒←↔➜—–•·]|[ \t\p{Z}]+(?:$|[\n\r:;,"'\)\]|→⇒←↔➜—–•·]|->|=>|--?(?:[ \t\p{Z}\r\n]|$)))`
		reWithSpacedTail := regexp.MustCompile(`(` + knownAlt + `(?:(?:\[[^\n\r\]]+\])*` + subpath + `)+)(?: +` + spacedWord + `)+` + tailDelim)
		msg = reWithSpacedTail.ReplaceAllStringFunc(msg, func(m string) string {
			sub := reWithSpacedTail.FindStringSubmatchIndex(m)
			if len(sub) < 6 {
				return m
			}
			delim := m[sub[4]:sub[5]]
			body := m[:sub[4]]
			_, trailing := splitBalancedWrapper(body)
			return "<local-path>" + trailing + delim
		})
		re := regexp.MustCompile(`(` + knownAlt + `(?:(?:\[[^\n\r\]]+\])|` + subpath + `)*)(?:(?: +` + spacedWord + `)* +(?:` + plainWord + `(?:` + groupSeg + `)*|` + groupSeg + `+)\.[\p{L}\p{N}]{1,10}|(?: +[\p{L}\p{N}._-]+)*\.[\p{L}\p{N}]{1,10})?`)
		msg = re.ReplaceAllStringFunc(msg, func(m string) string {
			_, trailing := splitBalancedWrapper(m)
			return "<local-path>" + trailing
		})
	}
	msg = replaceWithBalancedWrapper(flagHostPathPattern, msg)
	msg = replaceWithBalancedWrapper(uncHostPathPattern, msg)
	msg = replaceWithBalancedWrapper(diagHostPathPattern, msg)
	msg = quotedHostPathPattern.ReplaceAllString(msg, "${1}<local-path>${3}")
	msg = replaceWithBalancedWrapper(spacedHomePathPattern, msg)
	msg = replaceWithBalancedWrapper(unixHostPathPattern, msg)
	msg = replaceWithBalancedWrapper(unixKnownRootPattern, msg)
	msg = replaceWithBalancedWrapper(winHostPathPattern, msg)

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
