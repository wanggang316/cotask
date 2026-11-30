package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The bot of a project gets a proposal, not a schedule: the command says so.
func TestWriteScheduleTellsAProposal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/schedules" {
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"status":"proposed","proposal":7,"message":"A person applies it."}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"s1","name":"Weekly","status":"active"}`))
	}))
	defer srv.Close()
	c := NewClient(srv.URL+"/api", "t")

	var out bytes.Buffer
	s, err := c.writeSchedule(context.Background(), &out, http.MethodPost, "/schedules", map[string]any{"name": "Weekly"})
	if err != nil || s != nil || !strings.Contains(out.String(), "Proposed (proposal 7). A person applies it.") {
		t.Fatalf("proposal: %v %+v %q", err, s, out.String())
	}

	out.Reset()
	s, err = c.writeSchedule(context.Background(), &out, http.MethodPatch, "/schedules/s1", map[string]any{"status": "active"})
	if err != nil || s == nil || s.Name != "Weekly" || out.Len() != 0 {
		t.Fatalf("schedule: %v %+v %q", err, s, out.String())
	}
}
