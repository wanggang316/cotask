package models

import "testing"

func TestNormalizeRepoURL(t *testing.T) {
	ok := map[string]string{
		"":                                     "",
		"  wanggang316/cotask ":                "https://github.com/wanggang316/cotask",
		"owner/name.git":                       "https://github.com/owner/name",
		"https://github.com/owner/name/":       "https://github.com/owner/name",
		"https://github.com/owner/name.git":    "https://github.com/owner/name.git",
		"git@github.com:owner/name.git":        "git@github.com:owner/name.git",
		"ssh://git@gitlab.example.com/a/b.git": "ssh://git@gitlab.example.com/a/b.git",
	}
	for in, want := range ok {
		got, err := NormalizeRepoURL(in)
		if err != nil || got != want {
			t.Errorf("NormalizeRepoURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"name", "http://github.com/a/b", "file:///tmp/x", "-oProxyCommand=x", "-x@host:a/b", "https://github.com/a b"} {
		if _, err := NormalizeRepoURL(in); err == nil {
			t.Errorf("NormalizeRepoURL(%q) took a bad URL", in)
		}
	}
}

func TestRepoSlug(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/owner/name":      "owner/name",
		"https://github.com/owner/name.git/": "owner/name",
		"git@github.com:owner/name.git":      "owner/name",
		"ssh://git@host:22/group/sub/repo":   "sub/repo",
	} {
		if got := RepoSlug(in); got != want {
			t.Errorf("RepoSlug(%q) = %q; want %q", in, got, want)
		}
	}
}
