package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/gump/cotask/server/internal/daemon/agent"
	"github.com/gump/cotask/server/internal/models"
)

// inputServer serves the input endpoints of task t1.
type inputServer struct {
	mu       sync.Mutex
	inputs   []models.TurnInput
	ackCodes []int // the status of each ack, then 204
	acked    [][]string
}

func (s *inputServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /daemon/tasks/t1/input", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		_ = json.NewEncoder(w).Encode(models.TurnInputsResponse{Inputs: s.inputs})
	})
	mux.HandleFunc("POST /daemon/tasks/t1/input/ack", func(w http.ResponseWriter, r *http.Request) {
		var req models.TurnInputAck
		_ = json.NewDecoder(r.Body).Decode(&req)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.acked = append(s.acked, req.IDs)
		code := http.StatusNoContent
		if len(s.ackCodes) > 0 {
			code, s.ackCodes = s.ackCodes[0], s.ackCodes[1:]
		}
		w.WriteHeader(code)
	})
	return mux
}

func (s *inputServer) ackedIDs() [][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]string(nil), s.acked...)
}

func newTurnInputsFor(t *testing.T, s *inputServer, buffer int) *turnInputs {
	t.Helper()
	srv := httptest.NewServer(s.handler())
	t.Cleanup(srv.Close)
	return newTurnInputs(newAPIClient(srv.URL, ""), "t1", buffer)
}

func received(ch <-chan agent.Input) []string {
	var ids []string
	for {
		select {
		case in := <-ch:
			ids = append(ids, in.ID)
		default:
			return ids
		}
	}
}

func TestTheDaemonGivesEachInputOnceToTheTurn(t *testing.T) {
	s := &inputServer{inputs: []models.TurnInput{{ID: "5", Text: "a"}, {ID: "6", Text: "b"}}}
	ti := newTurnInputsFor(t, s, 1)
	ctx := context.Background()

	ti.poll(ctx)
	if got := received(ti.ch); len(got) != 1 || got[0] != "5" {
		t.Fatalf("first poll with room for one input: %v", got)
	}
	// The input that did not fit comes with the next poll; the first one
	// does not come again while it waits for its ack.
	ti.poll(ctx)
	if got := received(ti.ch); len(got) != 1 || got[0] != "6" {
		t.Fatalf("second poll: %v", got)
	}
	ti.poll(ctx)
	if got := received(ti.ch); len(got) != 0 {
		t.Fatalf("an input goes to the agent once: %v", got)
	}
}

func TestTheDaemonRetriesAnAckUntilTheServerDecides(t *testing.T) {
	s := &inputServer{ackCodes: []int{http.StatusBadGateway}}
	ti := newTurnInputsFor(t, s, 4)
	ctx := context.Background()

	ti.accepted(ctx, "5")
	if acked := s.ackedIDs(); len(acked) != 1 || len(ti.unacked) != 1 {
		t.Fatalf("a failed ack waits: acked %v, unacked %v", acked, ti.unacked)
	}
	ti.poll(ctx)
	if acked := s.ackedIDs(); len(acked) != 2 || acked[1][0] != "5" || len(ti.unacked) != 0 {
		t.Fatalf("the next poll sends the ack again: acked %v, unacked %v", acked, ti.unacked)
	}
}

func TestTheDaemonDropsAnAckThatTheServerRefuses(t *testing.T) {
	// The turn ended first: the server keeps the message for the next turn.
	s := &inputServer{ackCodes: []int{http.StatusConflict}}
	ti := newTurnInputsFor(t, s, 4)
	ctx := context.Background()

	ti.accepted(ctx, "5")
	ti.poll(ctx)
	if acked := s.ackedIDs(); len(acked) != 1 || len(ti.unacked) != 0 {
		t.Fatalf("a refused ack is not sent again: acked %v, unacked %v", acked, ti.unacked)
	}
}
