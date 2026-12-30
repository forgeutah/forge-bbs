// Package hub fans live events out to every connected session and tracks who
// is online. Each SSH session subscribes with a send function (its Bubble Tea
// program's Send) and gets every event published after that.
package hub

import (
	"sort"
	"sync"
)

// Kind says what changed, so a session can decide what to reload.
type Kind int

// Event kinds.
const (
	Chat     Kind = iota // a chat message was posted in Room
	Thread               // a thread was created or replied to (BoardID, ThreadID)
	Presence             // someone connected or disconnected
	Profile              // a member changed their profile
	Preview              // a link in some post has a preview now
)

// Event is one thing that happened.
type Event struct {
	Kind     Kind
	Room     string
	BoardID  int64
	ThreadID int64
	MemberID int64 // who caused it
}

type sub struct {
	memberID int64
	handle   string
	send     func(Event)
}

// Hub is safe for concurrent use.
type Hub struct {
	mu   sync.RWMutex
	next int
	subs map[int]sub
}

// New returns an empty hub.
func New() *Hub { return &Hub{subs: make(map[int]sub)} }

// Subscribe registers a session. send must not block for long; Bubble Tea's
// Program.Send is fine. The returned function removes the subscription.
func (h *Hub) Subscribe(memberID int64, handle string, send func(Event)) (unsubscribe func()) {
	h.mu.Lock()
	id := h.next
	h.next++
	h.subs[id] = sub{memberID: memberID, handle: handle, send: send}
	h.mu.Unlock()
	h.Publish(Event{Kind: Presence, MemberID: memberID})
	var once sync.Once
	return func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.subs, id)
			h.mu.Unlock()
			h.Publish(Event{Kind: Presence, MemberID: memberID})
		})
	}
}

// Publish delivers e to every session. Each delivery runs on its own
// goroutine so one slow terminal cannot stall the rest.
func (h *Hub) Publish(e Event) {
	h.mu.RLock()
	sends := make([]func(Event), 0, len(h.subs))
	for _, s := range h.subs {
		sends = append(sends, s.send)
	}
	h.mu.RUnlock()
	for _, send := range sends {
		go send(e)
	}
}

// Rename updates the handle shown for a member's open sessions.
func (h *Hub) Rename(memberID int64, handle string) {
	h.mu.Lock()
	for id, s := range h.subs {
		if s.memberID == memberID {
			s.handle = handle
			h.subs[id] = s
		}
	}
	h.mu.Unlock()
}

// Online returns the handles of connected members, sorted, one entry per
// member however many sessions they have open.
func (h *Hub) Online() []string {
	h.mu.RLock()
	seen := make(map[int64]string, len(h.subs))
	for _, s := range h.subs {
		seen[s.memberID] = s.handle
	}
	h.mu.RUnlock()
	out := make([]string, 0, len(seen))
	for _, handle := range seen {
		out = append(out, handle)
	}
	sort.Strings(out)
	return out
}
