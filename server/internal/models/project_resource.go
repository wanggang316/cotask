package models

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	ResourceKindGitRepo        = "git_repo"
	ResourceKindLocalDirectory = "local_directory"

	ExecutionModeWorktree = "worktree"
	ExecutionModeInPlace  = "in_place"

	MaxResourceNameRunes = 120
	MaxSparsePaths       = 64
)

// ProjectResource is a code repository or local directory attached to a project.
type ProjectResource struct {
	ID            string    `json:"id"`
	ProjectID     string    `json:"projectId"`
	Kind          string    `json:"kind"` // git_repo | local_directory
	Name          string    `json:"name"`
	RepoURL       string    `json:"repoUrl"`
	BaseBranch    string    `json:"baseBranch"`
	SparsePaths   []string  `json:"sparsePaths"`
	UserID        *string   `json:"userId,omitempty"`
	DaemonID      *string   `json:"daemonId,omitempty"`
	LocalPath     string    `json:"localPath"`
	ExecutionMode string    `json:"executionMode"` // worktree | in_place
	IsPrimary     bool      `json:"isPrimary"`
	Position      int       `json:"position"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

func ValidResourceKind(kind string) bool {
	return kind == ResourceKindGitRepo || kind == ResourceKindLocalDirectory
}

func ValidExecutionMode(mode string) bool {
	return mode == ExecutionModeWorktree || mode == ExecutionModeInPlace
}

// ValidateResourceName trims and validates a project resource name.
func ValidateResourceName(raw string) (string, error) {
	if hasControlChar(raw) {
		return "", errors.New("resource name must not contain control characters")
	}
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", errors.New("resource name is required")
	}
	if utf8.RuneCountInString(name) > MaxResourceNameRunes {
		return "", fmt.Errorf("resource name must be at most %d characters", MaxResourceNameRunes)
	}
	return name, nil
}

// NormalizeSparsePaths validates and deduplicates cone-mode relative paths.
func NormalizeSparsePaths(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return []string{}, nil
	}
	if len(raw) > MaxSparsePaths {
		return nil, fmt.Errorf("sparsePaths supports at most %d entries", MaxSparsePaths)
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, entry := range raw {
		if hasControlChar(entry) || strings.ContainsRune(entry, '\\') {
			return nil, fmt.Errorf("invalid sparse path %q", entry)
		}
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			return nil, errors.New("sparsePaths entries must not be empty")
		}
		if strings.HasPrefix(trimmed, "/") || hasWindowsDrivePrefix(trimmed) {
			return nil, fmt.Errorf("sparse path %q must be relative", entry)
		}
		if strings.Contains(trimmed, "//") {
			return nil, fmt.Errorf("sparse path %q must not contain empty segments", entry)
		}
		norm := strings.TrimSuffix(trimmed, "/")
		if norm == "" {
			return nil, fmt.Errorf("invalid sparse path %q", entry)
		}
		segs := strings.Split(norm, "/")
		for i, seg := range segs {
			if seg == "" || seg == "." || seg == ".." {
				return nil, fmt.Errorf("sparse path %q contains invalid segment %q", entry, seg)
			}
			if strings.HasPrefix(seg, "-") {
				return nil, fmt.Errorf("sparse path %q must not have segment starting with '-'", entry)
			}
			if i == 0 && strings.EqualFold(seg, ".git") {
				return nil, fmt.Errorf("sparse path %q must not reference .git", entry)
			}
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	return out, nil
}

// ValidateLocalPath verifies that raw is an absolute non-root directory path.
func ValidateLocalPath(raw string) (string, error) {
	if hasControlChar(raw) {
		return "", errors.New("localPath must not contain control characters")
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("localPath is required")
	}
	if strings.HasPrefix(s, "~") {
		return "", errors.New("localPath must be an absolute path")
	}
	if hasWindowsDrivePrefix(s) {
		if len(s) < 3 || (s[2] != '/' && s[2] != '\\') {
			return "", errors.New("localPath must be an absolute non-root path")
		}
		rest := strings.Trim(s[2:], "/\\")
		if rest == "" {
			return "", errors.New("localPath must not be a volume root")
		}
		normRest := path.Clean("/" + strings.ReplaceAll(rest, "\\", "/"))
		if normRest == "/" || normRest == "." {
			return "", errors.New("localPath must not be a volume root")
		}
		return s, nil
	}
	if !strings.HasPrefix(s, "/") {
		return "", errors.New("localPath must be an absolute path")
	}
	clean := path.Clean(s)
	if clean == "/" || clean == "." {
		return "", errors.New("localPath must not be a filesystem root")
	}
	return clean, nil
}

func hasWindowsDrivePrefix(s string) bool {
	if len(s) < 2 {
		return false
	}
	c := s[0]
	return ((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')) && s[1] == ':'
}

// ValidateResourceExecutionModeSparsePaths rejects combining in_place mode
// with non-empty sparse checkout paths.
func ValidateResourceExecutionModeSparsePaths(mode string, sparse []string) error {
	if mode == ExecutionModeInPlace && len(sparse) > 0 {
		return errors.New("sparsePaths cannot be used with in_place executionMode")
	}
	return nil
}

func hasControlChar(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}
