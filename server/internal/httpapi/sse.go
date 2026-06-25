package httpapi

import "sync"

// hubEvent is one server-sent event destined for a task's subscribers. Data is
// JSON-encoded at write time; ID, when set, becomes the SSE event id.
type hubEvent struct {
	ID    string
	Event string
	Data  any
}

// Hub is an in-process publish/subscribe fan-out keyed by task id. It bridges
// daemon-driven task progress to live SSE streams. Slow subscribers drop
// events; the SSE handler's replay-on-connect covers any gaps.
type Hub struct {
	mu   sync.Mutex
	subs map[string]map[chan hubEvent]struct{}
}

func NewHub() *Hub {
	return &Hub{subs: make(map[string]map[chan hubEvent]struct{})}
}

// Subscribe registers a listener for a task, returning its channel and a cancel
// func that unsubscribes and closes the channel.
func (h *Hub) Subscribe(taskID string) (<-chan hubEvent, func()) {
	ch := make(chan hubEvent, 64)
	h.mu.Lock()
	if h.subs[taskID] == nil {
		h.subs[taskID] = make(map[chan hubEvent]struct{})
	}
	h.subs[taskID][ch] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			h.mu.Lock()
			if m := h.subs[taskID]; m != nil {
				delete(m, ch)
				if len(m) == 0 {
					delete(h.subs, taskID)
				}
			}
			close(ch)
			h.mu.Unlock()
		})
	}
	return ch, cancel
}

// Publish fans an event out to every current subscriber of taskID, dropping it
// for any subscriber whose buffer is full.
func (h *Hub) Publish(taskID, event string, data any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs[taskID] {
		select {
		case ch <- hubEvent{Event: event, Data: data}:
		default:
		}
	}
}
