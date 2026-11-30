// Package schedule computes the times of the cron triggers of a schedule. It
// has no SQL and no clock: the caller passes the current time.
package schedule

import (
	"errors"
	"fmt"
	"strings"
	"time"
	// The server binary may run where the system has no zone database.
	_ "time/tzdata"

	"github.com/robfig/cron/v3"
)

// MinInterval is the shortest time between two runs of one trigger. Each run
// creates a task, so a trigger of every minute would flood the project.
const MinInterval = 5 * time.Minute

// CatchUpWindow is how late a missed run can still start. The server runs one
// missed run of a trigger, the latest, when it is not older than this.
const CatchUpWindow = 24 * time.Hour

// parser accepts the standard five fields and the descriptors such as @daily.
var parser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// Spec is a parsed cron expression in a time zone.
type Spec struct {
	sched cron.Schedule
	loc   *time.Location
}

// Parse validates a cron expression and an IANA time zone. An empty zone is
// UTC. It refuses an expression that never runs or that runs more often than
// MinInterval.
func Parse(expr, zone string) (*Spec, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return nil, errors.New("the cron expression is empty")
	}
	if strings.HasPrefix(expr, "@every") {
		return nil, errors.New("@every is not supported; use a cron expression")
	}
	if strings.HasPrefix(expr, "TZ=") || strings.HasPrefix(expr, "CRON_TZ=") {
		return nil, errors.New("set the time zone in its own field, not in the expression")
	}
	loc, err := Location(zone)
	if err != nil {
		return nil, err
	}
	sched, err := parser.Parse(expr)
	if err != nil {
		return nil, fmt.Errorf("invalid cron expression %q: %v", expr, err)
	}
	s := &Spec{sched: sched, loc: loc}
	// Check the gaps between the next runs, from a fixed start so that the
	// result does not depend on the day of the request.
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, loc)
	times := s.Next(start, 50)
	if len(times) == 0 {
		return nil, fmt.Errorf("the cron expression %q never runs", expr)
	}
	for i := 1; i < len(times); i++ {
		if times[i].Sub(times[i-1]) < MinInterval {
			return nil, fmt.Errorf("the cron expression %q runs more often than every %d minutes", expr, int(MinInterval.Minutes()))
		}
	}
	return s, nil
}

// Location loads an IANA time zone; empty is UTC.
func Location(zone string) (*time.Location, error) {
	if zone == "" || zone == "UTC" {
		return time.UTC, nil
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return nil, fmt.Errorf("unknown time zone %q", zone)
	}
	return loc, nil
}

// Next returns up to n run times strictly after t, in UTC.
func (s *Spec) Next(t time.Time, n int) []time.Time {
	out := make([]time.Time, 0, n)
	cur := t.In(s.loc)
	for len(out) < n {
		next := s.sched.Next(cur)
		if next.IsZero() {
			break
		}
		out = append(out, next.UTC())
		cur = next
	}
	return out
}

// After returns the first run time strictly after t, in UTC, or the zero time
// when there is none.
func (s *Spec) After(t time.Time) time.Time {
	next := s.sched.Next(t.In(s.loc))
	if next.IsZero() {
		return next
	}
	return next.UTC()
}

// Plan decides what a trigger does at now, given the run time it waits for
// (due, which is not after now). It returns the run to start, the latest due
// time that is not older than CatchUpWindow (nil when there is none), and the
// next run time to wait for. Older missed runs are dropped: a server that was
// down for a day starts one run, not one for each missed time.
func (s *Spec) Plan(due, now time.Time) (run *time.Time, next time.Time) {
	latest := due
	for {
		n := s.After(latest)
		if n.IsZero() || n.After(now) {
			next = n
			break
		}
		latest = n
	}
	if now.Sub(latest) <= CatchUpWindow {
		l := latest.UTC()
		run = &l
	}
	return run, next
}
