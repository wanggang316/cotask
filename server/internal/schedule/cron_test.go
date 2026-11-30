package schedule

import (
	"testing"
	"time"
)

func mustParse(t *testing.T, expr, zone string) *Spec {
	t.Helper()
	s, err := Parse(expr, zone)
	if err != nil {
		t.Fatalf("parse %q %q: %v", expr, zone, err)
	}
	return s
}

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestParseRefuses(t *testing.T) {
	for _, c := range []struct{ expr, zone string }{
		{"", "UTC"},
		{"* * * * *", "UTC"},       // every minute
		{"*/2 * * * *", "UTC"},     // every two minutes
		{"0 9 * *", "UTC"},         // four fields
		{"0 9 30 2 *", "UTC"},      // never
		{"0 9 * * *", "Mars/Base"}, // zone
		{"@every 1h", "UTC"},
		{"CRON_TZ=Asia/Shanghai 0 9 * * *", "UTC"},
	} {
		if _, err := Parse(c.expr, c.zone); err == nil {
			t.Errorf("Parse(%q, %q) = nil error", c.expr, c.zone)
		}
	}
	for _, c := range []struct{ expr, zone string }{
		{"*/5 * * * *", ""},
		{"0 9 * * 1-5", "Asia/Shanghai"},
		{"@daily", "America/New_York"},
	} {
		if _, err := Parse(c.expr, c.zone); err != nil {
			t.Errorf("Parse(%q, %q): %v", c.expr, c.zone, err)
		}
	}
}

func TestNextUsesTheZone(t *testing.T) {
	s := mustParse(t, "0 9 * * 1-5", "Asia/Shanghai")
	// Friday 2026-11-27 12:00 in Shanghai: the next weekday 09:00 is Monday.
	got := s.Next(at("2026-11-27T04:00:00Z"), 2)
	want := []time.Time{at("2026-11-30T01:00:00Z"), at("2026-12-01T01:00:00Z")}
	if len(got) != 2 || !got[0].Equal(want[0]) || !got[1].Equal(want[1]) {
		t.Fatalf("Next = %v, want %v", got, want)
	}
}

func TestNextAcrossDaylightSaving(t *testing.T) {
	s := mustParse(t, "0 9 * * *", "America/New_York")
	// DST ends on 2026-11-01: 09:00 is 13:00 UTC before and 14:00 UTC after.
	got := s.Next(at("2026-10-31T00:00:00Z"), 2)
	if !got[0].Equal(at("2026-10-31T13:00:00Z")) || !got[1].Equal(at("2026-11-01T14:00:00Z")) {
		t.Fatalf("Next = %v", got)
	}
}

func TestPlanRunsTheLatestMissedTime(t *testing.T) {
	s := mustParse(t, "0 * * * *", "UTC")
	due := at("2026-11-30T08:00:00Z")

	// On time.
	run, next := s.Plan(due, at("2026-11-30T08:00:20Z"))
	if run == nil || !run.Equal(due) || !next.Equal(at("2026-11-30T09:00:00Z")) {
		t.Fatalf("on time: run %v next %v", run, next)
	}
	// Three hours late: one run, for 11:00.
	run, next = s.Plan(due, at("2026-11-30T11:30:00Z"))
	if run == nil || !run.Equal(at("2026-11-30T11:00:00Z")) || !next.Equal(at("2026-11-30T12:00:00Z")) {
		t.Fatalf("late: run %v next %v", run, next)
	}
}

func TestPlanDropsARunOlderThanTheWindow(t *testing.T) {
	s := mustParse(t, "0 9 * * 1", "UTC") // Mondays 09:00
	due := at("2026-11-23T09:00:00Z")
	// The server comes back on Wednesday: the missed Monday is too old.
	run, next := s.Plan(due, at("2026-11-25T12:00:00Z"))
	if run != nil {
		t.Fatalf("run %v, want none", run)
	}
	if !next.Equal(at("2026-11-30T09:00:00Z")) {
		t.Fatalf("next %v", next)
	}
}
