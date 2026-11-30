package server

import "sync"

// hub wakes long-polling runners when work may have become available.
//
// Every waiter gets the same channel, which is closed (waking all of them) on
// the next notify. Woken runners race to claim; the store hands each task to
// exactly one of them and the rest go back to waiting. That's a thundering
// herd at scale, but fine until there are many runners per server; per-project
// channels or Postgres LISTEN/NOTIFY can replace it then.
type hub struct {
	mu sync.Mutex
	ch chan struct{}
}

// wait returns a channel that is closed at the next notify. Take it before
// checking for work so a notify between the check and the wait isn't missed.
func (h *hub) wait() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ch == nil {
		h.ch = make(chan struct{})
	}
	return h.ch
}

func (h *hub) notify() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ch != nil {
		close(h.ch)
		h.ch = nil
	}
}
