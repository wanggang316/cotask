package models

import (
	"fmt"
	"strings"
	"testing"
)

func TestNormalizeSparsePaths(t *testing.T) {
	got, err := NormalizeSparsePaths([]string{"services/api", "services/api/", "libs/core", "services/api"})
	if err != nil {
		t.Fatalf("NormalizeSparsePaths valid: %v", err)
	}
	want := []string{"services/api", "libs/core"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %v, want %v", got, want)
	}

	gotEmpty, err := NormalizeSparsePaths(nil)
	if err != nil || len(gotEmpty) != 0 {
		t.Fatalf("nil sparse paths = %v, %v; want empty", gotEmpty, err)
	}

	bad := []string{
		"",
		"   ",
		"/etc/passwd",
		"C:/Windows",
		"c:foo",
		"../secret",
		"a/../b",
		".",
		"./a",
		"a/./b",
		".git",
		".git/config",
		".GIT/hooks",
		"a\\b",
		"a\x00b",
		"a\nb",
		"a\rb",
		"a\tb",
		"a//b",
		"-x",
		"--upload-pack",
		"services/-bad",
		"services/\u0085ctrl",
		"services/\u009fctrl",
	}
	for _, p := range bad {
		if _, err := NormalizeSparsePaths([]string{p}); err == nil {
			t.Errorf("NormalizeSparsePaths(%q) should fail", p)
		}
	}

	if err := ValidateResourceExecutionModeSparsePaths(ExecutionModeInPlace, []string{"src"}); err == nil {
		t.Fatal("in_place with non-empty sparsePaths should fail")
	}
	if err := ValidateResourceExecutionModeSparsePaths(ExecutionModeInPlace, nil); err != nil {
		t.Fatalf("in_place with empty sparsePaths should pass: %v", err)
	}
	if err := ValidateResourceExecutionModeSparsePaths(ExecutionModeWorktree, []string{"src"}); err != nil {
		t.Fatalf("worktree with sparsePaths should pass: %v", err)
	}

	tooMany := make([]string, MaxSparsePaths+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("dir-%d", i)
	}
	if _, err := NormalizeSparsePaths(tooMany); err == nil {
		t.Fatal("expected error for more than MaxSparsePaths entries")
	}
}

func TestValidateLocalPath(t *testing.T) {
	for _, ok := range []string{"/src/app", "/Users/alice/dev/repo", "/tmp/work"} {
		if _, err := ValidateLocalPath(ok); err != nil {
			t.Errorf("ValidateLocalPath(%q) unexpected error: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "   ", "relative/path", "./local", "../up", "~", "~/repo", "/", "///", "/..", "C:\\", "C:/", "C:", "/tmp/a\x00b", "/tmp/a\nb"} {
		if _, err := ValidateLocalPath(bad); err == nil {
			t.Errorf("ValidateLocalPath(%q) should fail", bad)
		}
	}
}

func TestValidateResourceName(t *testing.T) {
	if got, err := ValidateResourceName("  Primary Repo  "); err != nil || got != "Primary Repo" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := ValidateResourceName("   "); err == nil {
		t.Fatal("blank name should fail")
	}
	// Exactly 120 multi-byte runes is valid.
	ok120 := strings.Repeat("界", MaxResourceNameRunes)
	if _, err := ValidateResourceName(ok120); err != nil {
		t.Fatalf("120 CJK runes should pass: %v", err)
	}
	// 121 runes should fail.
	if _, err := ValidateResourceName(strings.Repeat("界", MaxResourceNameRunes+1)); err == nil {
		t.Fatal("121 runes should fail")
	}
}

func TestEffectivePRMergePolicy(t *testing.T) {
	bTrue, bFalse := true, false
	cases := []struct {
		name       string
		projPolicy string
		hasProject bool
		close      *bool
		want       string
	}{
		{"project-less inherit", "", false, nil, PRMergePolicyDone},
		{"project-less close=true", "", false, &bTrue, PRMergePolicyDone},
		{"project-less close=false", "", false, &bFalse, PRMergePolicyNone},
		{"done + inherit", PRMergePolicyDone, true, nil, PRMergePolicyDone},
		{"done + true", PRMergePolicyDone, true, &bTrue, PRMergePolicyDone},
		{"done + false", PRMergePolicyDone, true, &bFalse, PRMergePolicyNone},
		{"wake_owner + inherit", PRMergePolicyWakeOwner, true, nil, PRMergePolicyWakeOwner},
		{"wake_owner + true", PRMergePolicyWakeOwner, true, &bTrue, PRMergePolicyDone},
		{"wake_owner + false", PRMergePolicyWakeOwner, true, &bFalse, PRMergePolicyWakeOwner},
		{"none + inherit", PRMergePolicyNone, true, nil, PRMergePolicyNone},
		{"none + true", PRMergePolicyNone, true, &bTrue, PRMergePolicyDone},
		{"none + false", PRMergePolicyNone, true, &bFalse, PRMergePolicyNone},
	}
	for _, tc := range cases {
		if got := EffectivePRMergePolicy(tc.projPolicy, tc.hasProject, tc.close); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
