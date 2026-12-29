package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Finding #23 [Low]: `cotask deliver --verdict quiet` must succeed without a
// body and must not block reading stdin.
func TestReviewR1_23_BodylessQuietDeliverCLI(t *testing.T) {
	var got struct {
		Verdict string `json:"verdict"`
		Body    string `json:"body"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/deliver" {
			http.Error(w, "unexpected path", http.StatusNotFound)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"accepted"}`))
	}))
	defer srv.Close()

	t.Setenv(turnTokenEnv, "test-turn-token")

	// Use an unclosed io.Pipe as stdin so any blocking read would hang until timeout.
	pr, pw := io.Pipe()
	defer pr.Close()
	defer pw.Close()

	st := &appState{client: NewClient(srv.URL+"/api", "")}
	cmd := newDeliverCmd(st)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetIn(pr)
	cmd.SetArgs([]string{"--verdict", "quiet"})

	done := make(chan error, 1)
	go func() { done <- cmd.Execute() }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("bodyless quiet deliver failed: %v (out=%q)", err, out.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cotask deliver --verdict quiet blocked on stdin")
	}
	if got.Verdict != "quiet" || got.Body != "" {
		t.Fatalf("delivered payload = %+v, want verdict=quiet body=\"\"", got)
	}
}
