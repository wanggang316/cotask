package engine

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf8"
)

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
			fmt.Fprintf(&b, "The working directory is the local repository in place (no separate worktree). Branch: `%s`. Base branch: `%s`.\n", ws.Branch, ws.Base)
		} else {
			b.WriteString("The working directory is the local directory in place (no separate worktree).\n")
		}
	case ws.Git:
		fmt.Fprintf(&b, "The working directory is a git worktree of the repository. Branch: `%s`. Base branch: `%s`.\n", ws.Branch, ws.Base)
	default:
		b.WriteString("The working directory is an empty directory, not a git repository.\n")
	}
	if ws.ManifestPath != "" {
		fmt.Fprintf(&b, "Resolved project resources manifest: `$COTASK_PROJECT_RESOURCES` (`%s`).\n", ws.ManifestPath)
	}
	var secondary []ProvisionedResource
	for _, r := range ws.Resources {
		if r.Path != "" && r.Path != ws.Path {
			secondary = append(secondary, r)
		}
	}
	if len(secondary) > 0 {
		b.WriteString("\nAdditional project resources:\n")
		for _, r := range secondary {
			fmt.Fprintf(&b, "- %s (%s): `%s`", fence(r.Name), r.Kind, r.Path)
			if len(r.SparsePaths) > 0 {
				fmt.Fprintf(&b, " (sparse: %s)", strings.Join(r.SparsePaths, ", "))
			}
			b.WriteByte('\n')
		}
	}
	return b.String()
}
