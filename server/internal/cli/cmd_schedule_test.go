package cli

import "testing"

func TestTriggerPresetToCron(t *testing.T) {
	cases := []struct {
		trigger, hhmm, day string
		want               string
	}{
		{"hourly", "09:15", "", "15 * * * *"},
		{"daily", "08:30", "", "30 8 * * *"},
		{"weekdays", "09:00", "", "0 9 * * 1-5"},
		{"weekly", "10:45", "fri", "45 10 * * 5"},
		{"weekly", "", "sun", "0 9 * * 0"},
	}
	for _, tc := range cases {
		got, err := triggerPresetToCron(tc.trigger, tc.hhmm, tc.day)
		if err != nil {
			t.Fatalf("triggerPresetToCron(%q,%q,%q): %v", tc.trigger, tc.hhmm, tc.day, err)
		}
		if got != tc.want {
			t.Fatalf("triggerPresetToCron(%q,%q,%q) = %q, want %q", tc.trigger, tc.hhmm, tc.day, got, tc.want)
		}
	}
	if _, err := triggerPresetToCron("monthly", "09:00", ""); err == nil {
		t.Fatal("expected error for invalid trigger preset")
	}
}
