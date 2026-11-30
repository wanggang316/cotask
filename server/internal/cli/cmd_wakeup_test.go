package cli

import (
	"testing"
	"time"
)

func TestParseWakeupAt(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, loc)
	for in, want := range map[string]time.Time{
		"09:00":                time.Date(2026, 12, 1, 9, 0, 0, 0, loc), // passed today: tomorrow
		"18:30":                time.Date(2026, 11, 30, 18, 30, 0, 0, loc),
		"2026-12-03 08:15":     time.Date(2026, 12, 3, 8, 15, 0, 0, loc),
		"2026-12-03":           time.Date(2026, 12, 3, 0, 0, 0, 0, loc),
		"2026-12-03T01:00:00Z": time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC),
	} {
		got, err := parseWakeupAt(in, loc, now)
		if err != nil || !got.Equal(want) {
			t.Errorf("%q: %v %v, want %v", in, got, err, want)
		}
	}
	if _, err := parseWakeupAt("tomorrow", loc, now); err == nil {
		t.Error("tomorrow: want an error")
	}
}
