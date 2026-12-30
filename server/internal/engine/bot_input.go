package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// A message of a person that comes while a turn of the bot runs can go into
// that turn: the daemon reads the inputs of the turn, gives them to the agent,
// and acks the ones that the agent accepted. A message without an ack stays
// unread and wakes the next turn, so a race with the end of the turn does not
// lose it.

// BotInput is a message of a person for the running turn of the bot.
type BotInput struct {
	Seq  int64
	Text string
}

// BotInputs returns the messages of people that came after the start of the
// running turn and that the turn did not accept. It returns none when jobID
// is not the running turn.
func (e *Engine) BotInputs(ctx context.Context, projectID, jobID string) ([]BotInput, error) {
	return e.BotInputsForChat(ctx, projectID, "", jobID)
}

func (e *Engine) BotInputsForChat(ctx context.Context, projectID, chatID, jobID string) ([]BotInput, error) {
	bs, err := e.botStore()
	if err != nil {
		return nil, err
	}
	var out []BotInput
	err = bs.BotTx(ctx, func(tx BotTx) error {
		st, err := botTakesInput(ctx, tx, projectID, chatID, jobID)
		if err != nil || st == nil {
			return err
		}
		events, err := tx.ChannelAfterForChat(ctx, projectID, chatID, st.ReadSeq)
		if err != nil {
			return err
		}
		for _, ev := range st.unsteered(events) {
			if personMessage(ev) {
				out = append(out, BotInput{Seq: ev.Seq, Text: inputText(ev)})
			}
		}
		return nil
	})
	return out, err
}

// AcceptBotInputs records that the running turn accepted messages of people.
// The turn then owes a reply again. It returns ErrNotExpecting when jobID is
// not the running turn, and is idempotent.
func (e *Engine) AcceptBotInputs(ctx context.Context, projectID, jobID string, seqs []int64) error {
	return e.AcceptBotInputsForChat(ctx, projectID, "", jobID, seqs)
}

func (e *Engine) AcceptBotInputsForChat(ctx context.Context, projectID, chatID, jobID string, seqs []int64) error {
	bs, err := e.botStore()
	if err != nil {
		return err
	}
	changed := false
	err = bs.BotTx(ctx, func(tx BotTx) error {
		st, err := botTakesInput(ctx, tx, projectID, chatID, jobID)
		if err != nil {
			return err
		}
		if st == nil {
			return ErrNotExpecting
		}
		events, err := tx.ChannelAfterForChat(ctx, projectID, chatID, st.ReadSeq)
		if err != nil {
			return err
		}
		people := map[int64]bool{}
		for _, ev := range events {
			if personMessage(ev) {
				people[ev.Seq] = true
			}
		}
		var problems []string
		for _, seq := range seqs {
			switch {
			case slices.Contains(st.Steered, seq):
			case !people[seq]:
				problems = append(problems, fmt.Sprintf("%d is not a new message of a person", seq))
			default:
				st.Steered = append(st.Steered, seq)
				changed = true
			}
		}
		if len(problems) > 0 {
			return &IncompleteError{Problems: problems}
		}
		if !changed {
			return nil
		}
		st.Replied = false
		st.Streak = 0
		return tx.SaveBotStateForChat(ctx, projectID, chatID, st)
	})
	if err == nil && changed {
		e.botChanged(projectID, true)
	}
	return err
}

// botTakesInput returns the state of the bot when jobID is its running turn,
// else nil.
func botTakesInput(ctx context.Context, tx BotTx, projectID, chatID, jobID string) (*BotState, error) {
	st, err := tx.BotStateForChat(ctx, projectID, chatID)
	if err != nil || !st.Working() || st.JobID != jobID {
		return nil, err
	}
	job, err := tx.Job(ctx, jobID)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil || !job.Active() {
		return nil, err
	}
	return st, nil
}

func personMessage(ev ChannelEvent) bool {
	by, _ := ev.Payload["by"].(string)
	return ev.Type == ChannelMessage && by == "user"
}

// inputText writes a message of a person for the running turn.
func inputText(ev ChannelEvent) string {
	return fmt.Sprintf("Channel message %d arrived while you work:\n\n", ev.Seq) + channelDigest([]ChannelEvent{ev}) +
		"Take it into account in this turn. Reply with `cotask deliver` as before; it is your reply to this message too.\n"
}
