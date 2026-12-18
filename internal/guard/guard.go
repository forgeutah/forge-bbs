// Package guard keeps addresses that keep failing to sign in away from the
// SSH server for a while, in the manner of fail2ban.
//
// A strike is one failed attempt from an address: an SSH handshake that did
// not authenticate, or a visit to the sign-in link screen that ended without
// signing in. Enough strikes inside the window and the address is refused at
// connect time until the ban runs out. Signing in clears the address.
package guard

import (
	"net"
	"sync"
	"time"
)

// Guard tracks strikes and bans by IP address. The zero value is not usable;
// call New. A nil *Guard is valid and never bans, so callers need no checks
// when the feature is off.
type Guard struct {
	maxStrikes int
	window     time.Duration
	banFor     time.Duration
	now        func() time.Time

	mu      sync.Mutex
	entries map[string]*entry
}

type entry struct {
	strikes     []time.Time
	bannedUntil time.Time
}

// maxTracked bounds memory. Past it, expired entries are swept on every
// strike; an attacker cycling through addresses cannot grow the map forever.
const maxTracked = 4096

// New returns a guard that bans an address for banFor once it collects
// maxStrikes strikes within banFor of each other. maxStrikes <= 0 returns
// nil: no guard.
func New(maxStrikes int, banFor time.Duration) *Guard {
	if maxStrikes <= 0 || banFor <= 0 {
		return nil
	}
	return &Guard{maxStrikes: maxStrikes, window: banFor, banFor: banFor, now: time.Now, entries: make(map[string]*entry)}
}

// Host returns the IP part of a network address, which is the key strikes
// are counted under.
func Host(addr net.Addr) string {
	if addr == nil {
		return ""
	}
	host, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		return addr.String()
	}
	return host
}

// BannedUntil reports whether host is banned right now, and until when.
func (g *Guard) BannedUntil(host string) (time.Time, bool) {
	if g == nil || host == "" {
		return time.Time{}, false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	e, ok := g.entries[host]
	if !ok || !g.now().Before(e.bannedUntil) {
		return time.Time{}, false
	}
	return e.bannedUntil, true
}

// Strike records one failed attempt and reports whether it tipped host into
// a ban.
func (g *Guard) Strike(host string) (banned bool) {
	if g == nil || host == "" {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	if len(g.entries) >= maxTracked {
		g.sweepLocked(now)
	}
	e, ok := g.entries[host]
	if !ok {
		if len(g.entries) >= maxTracked {
			// Still full of live entries: do not track more. Existing bans
			// and counts keep working.
			return false
		}
		e = &entry{}
		g.entries[host] = e
	}
	if now.Before(e.bannedUntil) {
		return false // already banned; a refused connection is not a new strike
	}
	// Keep only strikes still inside the window.
	kept := e.strikes[:0]
	for _, t := range e.strikes {
		if now.Sub(t) < g.window {
			kept = append(kept, t)
		}
	}
	e.strikes = append(kept, now)
	if len(e.strikes) >= g.maxStrikes {
		e.strikes = nil
		e.bannedUntil = now.Add(g.banFor)
		return true
	}
	return false
}

// Clear forgets host's strikes. Call it when someone signs in from there. It
// does not lift a ban that is already in force.
func (g *Guard) Clear(host string) {
	if g == nil || host == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if e, ok := g.entries[host]; ok {
		if g.now().Before(e.bannedUntil) {
			e.strikes = nil
			return
		}
		delete(g.entries, host)
	}
}

func (g *Guard) sweepLocked(now time.Time) {
	for host, e := range g.entries {
		if now.Before(e.bannedUntil) {
			continue
		}
		live := false
		for _, t := range e.strikes {
			if now.Sub(t) < g.window {
				live = true
				break
			}
		}
		if !live {
			delete(g.entries, host)
		}
	}
}
