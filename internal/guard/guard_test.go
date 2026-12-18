package guard

import (
	"fmt"
	"net"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newGuard(strikes int, banFor time.Duration) (*Guard, *clock) {
	c := &clock{t: time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)}
	g := New(strikes, banFor)
	g.now = c.now
	return g, c
}

func TestThreeStrikesBansThenTheBanExpires(t *testing.T) {
	g, c := newGuard(3, 15*time.Minute)
	const ip = "203.0.113.7"

	if g.Strike(ip) || g.Strike(ip) {
		t.Fatal("banned before the third strike")
	}
	if _, banned := g.BannedUntil(ip); banned {
		t.Fatal("banned after two strikes")
	}
	if !g.Strike(ip) {
		t.Fatal("third strike did not ban")
	}
	until, banned := g.BannedUntil(ip)
	if !banned || !until.Equal(c.t.Add(15*time.Minute)) {
		t.Fatalf("banned=%v until=%v", banned, until)
	}
	// Another address is unaffected.
	if _, banned := g.BannedUntil("203.0.113.8"); banned {
		t.Fatal("a different address was banned")
	}
	// Knocking while banned does not extend the ban.
	c.advance(14 * time.Minute)
	g.Strike(ip)
	if u, _ := g.BannedUntil(ip); !u.Equal(until) {
		t.Fatalf("ban was extended to %v", u)
	}
	c.advance(time.Minute)
	if _, banned := g.BannedUntil(ip); banned {
		t.Fatal("still banned after the ban ran out")
	}
	// A fresh start afterwards: it takes three new strikes.
	if g.Strike(ip) || g.Strike(ip) {
		t.Fatal("old strikes survived the ban")
	}
}

func TestStrikesAgeOut(t *testing.T) {
	g, c := newGuard(3, 15*time.Minute)
	const ip = "203.0.113.7"
	g.Strike(ip)
	g.Strike(ip)
	c.advance(16 * time.Minute)
	if g.Strike(ip) {
		t.Fatal("two stale strikes plus one fresh one should not ban")
	}
}

func TestSigningInClearsStrikes(t *testing.T) {
	g, _ := newGuard(3, 15*time.Minute)
	const ip = "203.0.113.7"
	g.Strike(ip)
	g.Strike(ip)
	g.Clear(ip)
	if g.Strike(ip) || g.Strike(ip) {
		t.Fatal("strikes were not cleared")
	}
	// Clear never lifts a ban that is in force.
	g.Strike(ip)
	g.Clear(ip)
	if _, banned := g.BannedUntil(ip); !banned {
		t.Fatal("Clear lifted an active ban")
	}
}

func TestNilGuardNeverBans(t *testing.T) {
	g := New(0, time.Minute)
	if g != nil {
		t.Fatal("zero strikes should disable the guard")
	}
	for range 10 {
		if g.Strike("203.0.113.7") {
			t.Fatal("nil guard banned")
		}
	}
	if _, banned := g.BannedUntil("203.0.113.7"); banned {
		t.Fatal("nil guard reports a ban")
	}
	g.Clear("203.0.113.7")
}

func TestTrackingIsBounded(t *testing.T) {
	g, c := newGuard(3, 15*time.Minute)
	for i := range maxTracked + 500 {
		g.Strike(fmt.Sprintf("198.51.%d.%d", i/256, i%256))
	}
	if len(g.entries) > maxTracked {
		t.Fatalf("tracking %d addresses, cap is %d", len(g.entries), maxTracked)
	}
	// Once those strikes age out, the space is reclaimed for new addresses.
	c.advance(time.Hour)
	g.Strike("203.0.113.7")
	if len(g.entries) != 1 {
		t.Fatalf("stale entries were not swept: %d left", len(g.entries))
	}
}

func TestHost(t *testing.T) {
	cases := map[string]string{"203.0.113.7:51234": "203.0.113.7", "[2001:db8::1]:22": "2001:db8::1"}
	for in, want := range cases {
		addr, err := net.ResolveTCPAddr("tcp", in)
		if err != nil {
			t.Fatal(err)
		}
		if got := Host(addr); got != want {
			t.Errorf("Host(%s) = %q, want %q", in, got, want)
		}
	}
	if Host(nil) != "" {
		t.Error("Host(nil) should be empty")
	}
}
