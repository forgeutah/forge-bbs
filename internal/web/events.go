package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/store"
)

// presence is one member's open browser tabs. The member has a single hub
// subscription however many tabs they have, and it outlives a tab by a few
// seconds: every page a browser loads closes one event stream and opens
// another, and that must not read to everyone else as leaving and arriving.
type presence struct {
	tabs        map[chan hub.Event]struct{}
	unsubscribe func()
	leave       *time.Timer
}

// lingerFor is how long a member with no tab open still counts as here.
const lingerFor = 8 * time.Second

// attach registers a tab and returns its event channel and a detach func.
func (s *Server) attach(m *store.Member) (chan hub.Event, func()) {
	ch := make(chan hub.Event, 32)
	s.mu.Lock()
	p := s.present[m.ID]
	if p == nil {
		p = &presence{tabs: make(map[chan hub.Event]struct{})}
		s.present[m.ID] = p
	}
	if p.leave != nil {
		p.leave.Stop()
		p.leave = nil
	}
	p.tabs[ch] = struct{}{}
	fresh := p.unsubscribe == nil
	s.mu.Unlock()

	if fresh {
		id := m.ID
		unsub := s.hub.Subscribe(id, m.Handle, func(e hub.Event) { s.fanOut(id, e) })
		s.mu.Lock()
		if cur := s.present[id]; cur == p && p.unsubscribe == nil {
			p.unsubscribe = unsub
			unsub = nil
		}
		s.mu.Unlock()
		if unsub != nil {
			// Two tabs opened at the same instant; the other one won.
			unsub()
		}
	}

	return ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(p.tabs, ch)
		if len(p.tabs) > 0 || p.leave != nil {
			return
		}
		p.leave = time.AfterFunc(lingerFor, func() {
			s.mu.Lock()
			if len(p.tabs) > 0 || s.present[m.ID] != p {
				s.mu.Unlock()
				return
			}
			delete(s.present, m.ID)
			unsub := p.unsubscribe
			s.mu.Unlock()
			if unsub != nil {
				unsub()
			}
		})
	}
}

// fanOut hands an event to each of a member's tabs. A tab that is not
// keeping up misses it; its next event makes it reload the same parts.
func (s *Server) fanOut(memberID int64, e hub.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.present[memberID]
	if p == nil {
		return
	}
	for ch := range p.tabs {
		select {
		case ch <- e:
		default:
		}
	}
}

// wireEvent is an event as the page's script reads it.
type wireEvent struct {
	Kind   string `json:"kind"`
	Room   string `json:"room,omitempty"`
	Board  int64  `json:"board,omitempty"`
	Thread int64  `json:"thread,omitempty"`
	Mine   bool   `json:"mine,omitempty"`
}

var kindNames = map[hub.Kind]string{hub.Chat: "chat", hub.Thread: "thread", hub.Presence: "presence", hub.Profile: "profile", hub.Preview: "preview"}

// events is the live stream behind every page: one line per thing that
// changed. It carries no content, only what to reload.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	m := me(r)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	fmt.Fprint(w, "retry: 3000\n\n")
	if err := rc.Flush(); err != nil {
		return
	}
	ch, detach := s.attach(m)
	defer detach()

	beat := time.NewTicker(25 * time.Second)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-beat.C:
			fmt.Fprint(w, ": still here\n\n")
		case e := <-ch:
			raw, _ := json.Marshal(wireEvent{Kind: kindNames[e.Kind], Room: e.Room, Board: e.BoardID, Thread: e.ThreadID, Mine: e.MemberID == m.ID})
			fmt.Fprintf(w, "data: %s\n\n", raw)
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}
}
