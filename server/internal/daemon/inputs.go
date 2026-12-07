package daemon

import (
	"context"
	"errors"
	"net/http"

	"github.com/gump/cotask/server/internal/daemon/agent"
)

// turnInputs gives the new messages of people to a turn that runs, and tells
// the server which ones the agent accepted. The server keeps a message that
// it did not get an ack for, and gives it to the next turn: a message can
// reach the agent twice, but it is not lost.
type turnInputs struct {
	client *apiClient
	taskID string
	ch     chan agent.Input
	// sent are the inputs that went to the agent.
	sent map[string]bool
	// unacked are the inputs that the agent accepted and the server did not
	// confirm yet.
	unacked []string
}

func newTurnInputs(client *apiClient, taskID string, buffer int) *turnInputs {
	return &turnInputs{client: client, taskID: taskID, ch: make(chan agent.Input, buffer), sent: map[string]bool{}}
}

// poll sends the acks that wait, then gives the new inputs to the agent. An
// input that does not fit in the channel waits for the next poll.
func (ti *turnInputs) poll(ctx context.Context) {
	ti.flushAcks(ctx)
	inputs, err := ti.client.Inputs(ctx, ti.taskID)
	if err != nil {
		return
	}
	for _, in := range inputs {
		if ti.sent[in.ID] {
			continue
		}
		select {
		case ti.ch <- agent.Input{ID: in.ID, Text: in.Text}:
			ti.sent[in.ID] = true
		default:
			return
		}
	}
}

// accepted records that the agent accepted an input and tells the server.
func (ti *turnInputs) accepted(ctx context.Context, id string) {
	ti.unacked = append(ti.unacked, id)
	ti.flushAcks(ctx)
}

func (ti *turnInputs) flushAcks(ctx context.Context) {
	if len(ti.unacked) == 0 {
		return
	}
	err := ti.client.AckInputs(ctx, ti.taskID, ti.unacked)
	var apiErr *apiError
	// A refusal is final: the turn no longer takes input, and the server
	// gives the messages to the next turn. Other errors try again.
	if err == nil || (errors.As(err, &apiErr) && apiErr.StatusCode < http.StatusInternalServerError) {
		ti.unacked = nil
	}
}
