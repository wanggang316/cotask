//go:build unix

package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTurnWarning(t *testing.T) {
	t.Setenv("COTASK_HOME", t.TempDir())
	t.Setenv("CI", "")
	t.Setenv("COTASK_NO_UPDATE_CHECK", "")
	writeUpdateState(updateState{CheckedAt: time.Now(), Latest: "0.1.10"})

	for _, tc := range []struct{ name, script, daemon, want string }{
		{"older than daemon", "echo cotask 0.1.9", "0.2.0", "0.2.0"},
		{"both behind release", "echo cotask 0.1.9", "0.1.9", "0.1.10"},
		{"current", "echo cotask 0.1.10", "0.1.10", ""},
		{"newer", "echo cotask 0.2.0", "0.1.9", ""},
		{"unknown", "echo cotask dev", "0.2.0", ""},
		{"failed", "echo cotask 0.1.9; exit 1", "0.2.0", ""},
		{"missing", "", "0.2.0", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PATH", dir)
			if tc.script != "" {
				if err := os.WriteFile(filepath.Join(dir, "cotask"), []byte("#!/bin/sh\n[ \"$1\" = --version ] || exit 1\n"+tc.script+"\n"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			got := turnWarning(t.Context(), "/missing:"+dir, tc.daemon)
			if tc.want == "" {
				if got != "" {
					t.Fatalf("unexpected warning: %q", got)
				}
				return
			}
			for _, s := range []string{"Warning", "0.1.9", tc.want, "cotask upgrade", "replace"} {
				if !strings.Contains(got, s) {
					t.Fatalf("missing %q in %q", s, got)
				}
			}
			t.Log(got)
		})
	}
}

func TestTurnWarningRespectsDeadline(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cotask"), []byte("#!/bin/sh\nexec /bin/sleep 10\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if got := turnWarning(ctx, dir, "1.0.0"); got != "" || time.Since(start) > time.Second {
		t.Fatalf("slow probe: %q after %v", got, time.Since(start))
	}
}

func TestTurnWarningSkipsUntrustedPath(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	if err := os.WriteFile(filepath.Join(dir, "cotask"), []byte("#!/bin/sh\n: > '"+marker+"'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	turnWarning(t.Context(), dir, "1.0.0")
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("ran a binary from a job-only PATH")
	}
}

func TestTurnWarningForSourceAndReleaseBuilds(t *testing.T) {
	t.Setenv("COTASK_HOME", t.TempDir())
	t.Setenv("CI", "")
	t.Setenv("COTASK_NO_UPDATE_CHECK", "")
	writeUpdateState(updateState{CheckedAt: time.Now(), Latest: "0.1.7"})
	for _, tc := range []struct{ name, stamp, want string }{
		{"source", "", ""},
		{"release", "0.1.0", "installed cotask 0.1.0 is older than 0.1.7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			args := []string{"build", "-o", filepath.Join(dir, "cotask")}
			if tc.stamp != "" {
				args = append(args, "-ldflags", "-X main.version="+tc.stamp)
			}
			cmd := exec.Command("go", append(args, "../../cmd/cotask")...)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("build: %v: %s", err, out)
			}
			t.Setenv("PATH", dir)
			got := turnWarning(t.Context(), dir, "dev")
			if tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
				t.Fatalf("warning = %q, want %q", got, tc.want)
			}
		})
	}
}
