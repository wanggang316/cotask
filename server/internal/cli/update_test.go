package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.1.0", "0.1.0", 0},
		{"0.1.1", "0.1.0", 1},
		{"0.2.0", "0.1.9", 1},
		{"0.1.10", "0.1.9", 1},
		{"1.0.0", "0.99.99", 1},
		{"v0.1.0", "0.1.0", 0},
		{"0.1.0", "0.1.1", -1},
		{"dev", "0.1.0", -1},
	}
	for _, c := range cases {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Errorf("compareVersions(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestUpdateNotice(t *testing.T) {
	if n := updateNotice("0.1.0", "0.1.0"); n != "" {
		t.Errorf("same version gave a notice: %q", n)
	}
	if n := updateNotice("0.1.2", "0.1.1"); n != "" {
		t.Errorf("older release gave a notice: %q", n)
	}
	if n := updateNotice("dev", "0.1.1"); n != "" {
		t.Errorf("development build gave a notice: %q", n)
	}
	n := updateNotice("0.1.0", "0.1.3")
	if !strings.Contains(n, "0.1.0 → 0.1.3") || !strings.Contains(n, "cotask upgrade") {
		t.Errorf("notice = %q", n)
	}
}

func TestLatestVersionReadsCLIReleasesAndCaches(t *testing.T) {
	t.Setenv("COTASK_HOME", t.TempDir())
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		_, _ = w.Write([]byte(`[
			{"tag_name":"ios-v9.0.0","draft":false,"prerelease":false},
			{"tag_name":"cli-v0.3.0","draft":true,"prerelease":false},
			{"tag_name":"cli-v0.2.0-rc1","draft":false,"prerelease":true},
			{"tag_name":"cli-v0.1.10","draft":false,"prerelease":false},
			{"tag_name":"cli-v0.1.9","draft":false,"prerelease":false}
		]`))
	}))
	defer srv.Close()
	old := releasesURL
	releasesURL = srv.URL
	defer func() { releasesURL = old }()

	ctx := context.Background()
	v, err := latestVersion(ctx, false)
	if err != nil || v != "0.1.10" {
		t.Fatalf("latestVersion = %q, %v; want 0.1.10", v, err)
	}
	if v, _ = latestVersion(ctx, false); v != "0.1.10" || calls != 1 {
		t.Fatalf("second check = %q after %d calls; want the cached answer", v, calls)
	}
	if _, _ = latestVersion(ctx, true); calls != 2 {
		t.Fatalf("forced check made %d calls; want 2", calls)
	}

	// A day later the cache is stale.
	s := readUpdateState()
	s.CheckedAt = time.Now().Add(-25 * time.Hour)
	writeUpdateState(s)
	if _, _ = latestVersion(ctx, false); calls != 3 {
		t.Fatalf("stale cache made %d calls; want 3", calls)
	}
}

func TestIsHomebrewInstall(t *testing.T) {
	if !isHomebrewInstall("/opt/homebrew/Cellar/cotask/0.1.3/bin/cotask") {
		t.Error("Cellar path not seen as Homebrew")
	}
	if isHomebrewInstall("/usr/local/bin/cotask-dev") {
		t.Error("plain path seen as Homebrew")
	}
}

func TestLatestVersionCachesFirstFailure(t *testing.T) {
	t.Setenv("COTASK_HOME", t.TempDir())
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	old := releasesURL
	releasesURL = srv.URL
	defer func() { releasesURL = old }()
	if _, err := latestVersion(t.Context(), false); err == nil {
		t.Fatal("expected a release error")
	}
	if got, _ := latestVersion(t.Context(), false); got != "" || calls != 1 {
		t.Fatalf("got %q after %d calls", got, calls)
	}
}

func TestLatestVersionCoalescesConcurrentRefreshes(t *testing.T) {
	t.Setenv("COTASK_HOME", t.TempDir())
	var calls atomic.Int32
	started := make(chan struct{})
	duplicate := make(chan struct{})
	saved := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
			select {
			case <-duplicate:
			case <-time.After(150 * time.Millisecond):
			}
			_, _ = w.Write([]byte(`[{"tag_name":"cli-v0.1.10"}]`))
			return
		}
		// Make a duplicate fail only after the first request has saved its result.
		close(duplicate)
		<-saved
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	old := releasesURL
	releasesURL = srv.URL
	defer func() { releasesURL = old }()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	first := make(chan string, 1)
	go func() {
		v, _ := latestVersion(ctx, false)
		first <- v
		close(saved)
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	second, err := latestVersion(ctx, false)
	v := <-first
	cached := readUpdateState().Latest
	if calls.Load() != 1 || v != "0.1.10" || second != v || cached != v || err != nil {
		t.Fatalf("requests=%d first=%q second=%q cached=%q err=%v", calls.Load(), v, second, cached, err)
	}
}

func TestLatestVersionKeepsSuccessDuringFailedRefresh(t *testing.T) {
	t.Setenv("COTASK_HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// Another CLI process updated the shared cache during this request.
		writeUpdateState(updateState{CheckedAt: time.Now(), Latest: "0.1.10"})
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	old := releasesURL
	releasesURL = srv.URL
	defer func() { releasesURL = old }()
	v, err := latestVersion(t.Context(), false)
	if err == nil || v != "0.1.10" || readUpdateState().Latest != v {
		t.Fatalf("got %q, %v, cached %q", v, err, readUpdateState().Latest)
	}
}
