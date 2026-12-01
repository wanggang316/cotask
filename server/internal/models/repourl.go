package models

import (
	"errors"
	"regexp"
	"strings"
)

var (
	repoShort = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	repoHTTPS = regexp.MustCompile(`^https://[A-Za-z0-9.-]+(:[0-9]+)?/[A-Za-z0-9_.~/-]+$`)
	repoSCP   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*@[A-Za-z0-9.-]+:[A-Za-z0-9_.~/-]+$`)
	repoSSH   = regexp.MustCompile(`^ssh://[A-Za-z0-9_.@:-]+/[A-Za-z0-9_.~/-]+$`)
)

// ErrRepoURL is the error of a repository URL that git cannot clone.
var ErrRepoURL = errors.New("the repository must be owner/name, an https URL or an ssh URL")

// NormalizeRepoURL checks the repository of a project. "owner/name" is a
// repository on GitHub. An https URL loses a trailing slash; an ssh URL stays
// as it is, so that a clone uses the keys of the machine. "" removes the
// repository.
func NormalizeRepoURL(s string) (string, error) {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return "", nil
	case repoShort.MatchString(s):
		return "https://github.com/" + strings.TrimSuffix(s, ".git"), nil
	case repoHTTPS.MatchString(s):
		return strings.TrimSuffix(s, "/"), nil
	case repoSCP.MatchString(s), repoSSH.MatchString(s):
		return s, nil
	}
	return "", ErrRepoURL
}

// RepoSlug returns "owner/name" of a repository URL, or "" when the URL has
// no two last parts.
func RepoSlug(url string) string {
	url = strings.TrimSuffix(strings.TrimSuffix(url, "/"), ".git")
	if i := strings.Index(url, "://"); i >= 0 {
		url = url[i+3:]
	}
	url = strings.ReplaceAll(url, ":", "/")
	parts := strings.Split(url, "/")
	if len(parts) < 2 || parts[len(parts)-2] == "" || parts[len(parts)-1] == "" {
		return ""
	}
	return parts[len(parts)-2] + "/" + parts[len(parts)-1]
}
