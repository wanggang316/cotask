package cli

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/gump/cotask/server/internal/models"
	"golang.org/x/term"
)

// --- priority mapping ---

// priorityNames maps the 0..4 scale to canonical lowercase names.
var priorityNames = map[models.Priority]string{
	models.PriorityNone:   "none",
	models.PriorityLow:    "low",
	models.PriorityMedium: "medium",
	models.PriorityHigh:   "high",
	models.PriorityUrgent: "urgent",
}

// priorityAliases maps user-supplied tokens (names, abbreviations, ints) to the
// numeric scale. Used when parsing --priority flags.
var priorityAliases = map[string]models.Priority{
	"none": models.PriorityNone, "0": models.PriorityNone, "no": models.PriorityNone,
	"low": models.PriorityLow, "1": models.PriorityLow, "l": models.PriorityLow,
	"medium": models.PriorityMedium, "2": models.PriorityMedium, "med": models.PriorityMedium, "m": models.PriorityMedium,
	"high": models.PriorityHigh, "3": models.PriorityHigh, "h": models.PriorityHigh,
	"urgent": models.PriorityUrgent, "4": models.PriorityUrgent, "u": models.PriorityUrgent,
}

// ParsePriority resolves a name, abbreviation or integer to a Priority. It
// returns an error for unrecognized input.
func ParsePriority(s string) (models.Priority, error) {
	key := strings.ToLower(strings.TrimSpace(s))
	if p, ok := priorityAliases[key]; ok {
		return p, nil
	}
	if n, err := strconv.Atoi(key); err == nil && models.Priority(n).Valid() {
		return models.Priority(n), nil
	}
	return 0, fmt.Errorf("invalid priority %q (use none|low|medium|high|urgent or 0-4)", s)
}

// PriorityName returns the canonical lowercase name for a priority value.
func PriorityName(p models.Priority) string {
	if n, ok := priorityNames[p]; ok {
		return n
	}
	return "none"
}

// prioritySymbols are compact single-glyph indicators used in table output.
var prioritySymbols = map[models.Priority]string{
	models.PriorityNone:   "·",
	models.PriorityLow:    "▁",
	models.PriorityMedium: "▄",
	models.PriorityHigh:   "▆",
	models.PriorityUrgent: "█",
}

// --- status helpers ---

// statusLabels are short display labels for table output.
var statusLabels = map[models.TaskStatus]string{
	models.StatusBacklog:    "backlog",
	models.StatusTodo:       "todo",
	models.StatusInProgress: "in progress",
	models.StatusDone:       "done",
	models.StatusCanceled:   "canceled",
}

func statusLabel(s models.TaskStatus) string {
	if l, ok := statusLabels[s]; ok {
		return l
	}
	return string(s)
}

// --- color ---

// colorEnabled reports whether ANSI color should be emitted. Disabled when
// NO_COLOR is set, or when stdout is not a TTY.
var colorEnabled = computeColorEnabled()

func computeColorEnabled() bool {
	if _, ok := os.LookupEnv("NO_COLOR"); ok {
		return false
	}
	return term.IsTerminal(int(os.Stdout.Fd()))
}

const (
	ansiReset  = "\033[0m"
	ansiDim    = "\033[2m"
	ansiBold   = "\033[1m"
	ansiRed    = "\033[31m"
	ansiYellow = "\033[33m"
	ansiBlue   = "\033[34m"
	ansiGreen  = "\033[32m"
	ansiGray   = "\033[90m"
	ansiCyan   = "\033[36m"
)

// colorize wraps s in the given ANSI code when color is enabled.
func colorize(code, s string) string {
	if !colorEnabled || code == "" {
		return s
	}
	return code + s + ansiReset
}

// priorityColor returns the ANSI code used to render a priority.
func priorityColor(p models.Priority) string {
	switch p {
	case models.PriorityUrgent:
		return ansiRed
	case models.PriorityHigh:
		return ansiYellow
	case models.PriorityMedium:
		return ansiBlue
	case models.PriorityLow:
		return ansiGray
	default:
		return ansiDim
	}
}

// statusColor returns the ANSI code used to render a status.
func statusColor(s models.TaskStatus) string {
	switch s {
	case models.StatusInProgress:
		return ansiYellow
	case models.StatusDone:
		return ansiGreen
	case models.StatusCanceled:
		return ansiGray
	case models.StatusTodo:
		return ansiBlue
	default:
		return ansiDim
	}
}

// renderPriority returns the colored symbol + name for a priority.
func renderPriority(p models.Priority) string {
	sym := prioritySymbols[p]
	return colorize(priorityColor(p), sym+" "+PriorityName(p))
}

// renderStatus returns the colored status label.
func renderStatus(s models.TaskStatus) string {
	return colorize(statusColor(s), statusLabel(s))
}

// labelNames joins a task's labels into a comma-separated string.
func labelNames(labels []models.Label) string {
	if len(labels) == 0 {
		return ""
	}
	names := make([]string, len(labels))
	for i, l := range labels {
		names[i] = l.Name
	}
	return strings.Join(names, ",")
}

// truncate shortens s to at most n runes, appending an ellipsis when cut.
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n <= 1 {
		return string(r[:n])
	}
	return string(r[:n-1]) + "…"
}
