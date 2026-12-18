// Command forge-bbs is the Forge Utah community BBS: a terminal UI for
// threads, chat and people, served over SSH.
//
// Members connect to it directly. It accepts any SSH key, then asks
// forge-proxy which Forge member that key belongs to. A key forge-proxy has
// never seen gets a one-time sign-in link; once the member signs in there,
// the session carries on. For local development, FORGE_BBS_DEV=1 skips all
// of that and trusts the SSH username.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/log/v2"
	"charm.land/ssh"
	"charm.land/wish/v2"
	"charm.land/wish/v2/activeterm"
	"charm.land/wish/v2/bubbletea"
	"charm.land/wish/v2/logging"
	"github.com/charmbracelet/colorprofile"
	"github.com/pires/go-proxyproto"
	gossh "golang.org/x/crypto/ssh"

	"github.com/forgeutah/forge-bbs/internal/guard"
	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/identity"
	"github.com/forgeutah/forge-bbs/internal/store"
	"github.com/forgeutah/forge-bbs/internal/tui"
)

type config struct {
	Addr    string
	DataDir string
	Dev     bool

	// How to reach forge-proxy's SSH service API. ProxyHost, when set, is
	// sent as the Host header (the proxy routes on it); it is needed when
	// ProxyURL is a tailnet address rather than the auth hostname.
	ProxyURL   string
	ProxyHost  string
	ProxyToken string

	// LoginTimeout is how long a new key may sit on the sign-in link
	// screen before the session is closed.
	LoginTimeout time.Duration
	// BanAfter failed attempts from one address, that address is refused
	// for BanFor. Zero turns banning off.
	BanAfter int
	BanFor   time.Duration
	// ProxyProtocol trusts a PROXY protocol header for the client's
	// address. Only for use behind a TCP forwarder that sends one.
	ProxyProtocol bool

	// Intro plays the login animation when a member connects. Members can
	// turn it off for themselves; this turns it off for everyone.
	Intro bool

	// AutoColor lets Bubble Tea guess each client's color depth. Off by
	// default: SSH does not forward COLORTERM, so the guess is 256 colors
	// even on terminals that do full color, and the Forge palette's dark
	// blues collapse into teal and flat gray.
	AutoColor bool
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func loadConfig() (config, error) {
	c := config{
		Addr:       env("FORGE_BBS_ADDR", "127.0.0.1:23234"),
		DataDir:    env("FORGE_BBS_DATA_DIR", "data"),
		Dev:        os.Getenv("FORGE_BBS_DEV") == "1",
		ProxyURL:   os.Getenv("FORGE_BBS_PROXY_URL"),
		ProxyHost:  os.Getenv("FORGE_BBS_PROXY_HOST"),
		ProxyToken: os.Getenv("FORGE_BBS_PROXY_TOKEN"),
		AutoColor:  os.Getenv("FORGE_BBS_COLORS") == "auto",
		Intro:      os.Getenv("FORGE_BBS_INTRO") != "off",

		LoginTimeout:  tui.DefaultLoginTimeout,
		BanAfter:      3,
		BanFor:        15 * time.Minute,
		ProxyProtocol: os.Getenv("FORGE_BBS_PROXY_PROTOCOL") == "1",
	}
	if v := os.Getenv("FORGE_BBS_LOGIN_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < 30*time.Second {
			return c, fmt.Errorf("FORGE_BBS_LOGIN_TIMEOUT %q must be a duration of at least 30s, like 5m", v)
		}
		c.LoginTimeout = d
	}
	if v := os.Getenv("FORGE_BBS_BAN_AFTER"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return c, fmt.Errorf("FORGE_BBS_BAN_AFTER %q must be a number of failed attempts, or 0 to turn banning off", v)
		}
		c.BanAfter = n
	}
	if v := os.Getenv("FORGE_BBS_BAN_FOR"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return c, fmt.Errorf("FORGE_BBS_BAN_FOR %q must be a duration, like 15m", v)
		}
		c.BanFor = d
	}
	switch {
	case c.Dev && (c.ProxyURL != "" || c.ProxyToken != ""):
		return c, errors.New("set FORGE_BBS_DEV=1 or the FORGE_BBS_PROXY_* settings, not both")
	case !c.Dev && (c.ProxyURL == "" || c.ProxyToken == ""):
		return c, errors.New("FORGE_BBS_PROXY_URL and FORGE_BBS_PROXY_TOKEN are required: they are how forge-bbs asks forge-proxy who an SSH key belongs to. Set FORGE_BBS_DEV=1 to run locally without the proxy")
	}
	return c, nil
}

// maxPending caps how many sessions may sit on the sign-in link screen at
// once. Anyone on the internet can reach that screen, and each one polls
// forge-proxy, so it must not grow without bound.
const maxPending = 64

// sessionLinker binds the proxy client to the one key this session
// authenticated with, and translates its errors for the gate.
type sessionLinker struct {
	client *identity.Client
	key    gossh.PublicKey
}

func (l sessionLinker) Lookup(ctx context.Context) (store.Identity, error) {
	id, err := l.client.Lookup(ctx, l.key)
	if errors.Is(err, identity.ErrUnknownKey) {
		return id, tui.ErrNotLinked
	}
	return id, err
}

func (l sessionLinker) Enroll(ctx context.Context) (tui.Link, error) {
	e, err := l.client.Enroll(ctx, l.key)
	if errors.Is(err, identity.ErrAlreadyLinked) {
		return tui.Link{}, tui.ErrAlreadyLinked
	}
	return tui.Link{URL: e.URL, ExpiresAt: e.ExpiresAt}, err
}

// handshakeTimeout bounds how long a connection may take to finish the SSH
// handshake and authenticate. A client that connects and says nothing is
// dropped after this.
const handshakeTimeout = 30 * time.Second

// newServer wires the SSH server. It is separate from main so tests can run
// a real server on a random port.
func newServer(cfg config, st *store.Store, h *hub.Hub) (*ssh.Server, error) {
	// Banning only makes sense when identities are real; dev mode has none.
	var bans *guard.Guard
	if !cfg.Dev {
		bans = guard.New(cfg.BanAfter, cfg.BanFor)
	}
	strike := func(addr net.Addr, why string) {
		host := guard.Host(addr)
		if bans.Strike(host) {
			log.Warn("address banned", "remote", host, "for", cfg.BanFor, "last_failure", why)
		}
	}

	var client *identity.Client
	if !cfg.Dev {
		var err error
		if client, err = identity.NewClient(cfg.ProxyURL, cfg.ProxyHost, cfg.ProxyToken); err != nil {
			return nil, err
		}
	}
	var pending atomic.Int32

	handler := func(sess ssh.Session) *tea.Program {
		pty, _, _ := sess.Pty()
		// The hub may deliver an event before the program below exists;
		// ready makes those deliveries wait for it.
		var p *tea.Program
		ready := make(chan struct{})

		// enter builds the member's app once we know who they are, and
		// plugs their session into the hub.
		enter := func(id store.Identity, width, height int) (tea.Model, error) {
			member, err := st.UpsertMember(sess.Context(), id)
			if err != nil {
				log.Error("upsert member", "error", err, "forge_user_id", id.ForgeUserID)
				return nil, err
			}
			bans.Clear(guard.Host(sess.RemoteAddr()))
			app := tui.New(sess.Context(), st, h, member, width, height)
			unsubscribe := h.Subscribe(member.ID, member.Handle, func(e hub.Event) {
				select {
				case <-ready:
					p.Send(e)
				case <-sess.Context().Done():
				}
			})
			go func() {
				<-sess.Context().Done()
				unsubscribe()
			}()
			if cfg.Intro {
				app.PlayIntro()
			}
			log.Info("session opened", "member", member.Handle, "forge_user_id", member.ForgeUserID)
			return app, nil
		}

		var model tea.Model
		switch {
		case cfg.Dev:
			app, err := enter(identity.Dev(sess.User()), pty.Window.Width, pty.Window.Height)
			if err != nil {
				wish.Fatalln(sess, "forge-bbs: could not load your account, try again in a minute")
				return nil
			}
			model = app
		default:
			// PublicKey is the key this connection proved it holds: the
			// SSH library records it from the completed handshake, not
			// from anything the client merely offered.
			key := sess.PublicKey()
			if key == nil {
				wish.Fatalln(sess, "forge-bbs: connect with an SSH key")
				return nil
			}
			linker := sessionLinker{client: client, key: key}
			ctx, cancel := context.WithTimeout(sess.Context(), 6*time.Second)
			id, err := linker.Lookup(ctx)
			cancel()
			switch {
			case err == nil:
				app, err := enter(id, pty.Window.Width, pty.Window.Height)
				if err != nil {
					wish.Fatalln(sess, "forge-bbs: could not load your account, try again in a minute")
					return nil
				}
				model = app
			case errors.Is(err, tui.ErrNotLinked):
				if pending.Add(1) > maxPending {
					pending.Add(-1)
					wish.Fatalln(sess, "forge-bbs: a lot of people are signing in right now, try again in a minute")
					return nil
				}
				var once, struck sync.Once
				var linked atomic.Bool
				release := func() { once.Do(func() { pending.Add(-1) }) }
				// They saw the link and left, or ran out of time. Counted
				// once, whether the gate reports it or the connection drops.
				gaveUp := func() {
					struck.Do(func() { strike(sess.RemoteAddr(), "left the sign-in screen without signing in") })
				}
				go func() {
					<-sess.Context().Done()
					release()
					if !linked.Load() {
						gaveUp()
					}
				}()
				fp := gossh.FingerprintSHA256(key)
				log.Info("new key, showing sign-in link", "fingerprint", fp, "remote", sess.RemoteAddr().String())
				gate := tui.NewGate(sess.Context(), linker, fp, pty.Window.Width, pty.Window.Height, cfg.LoginTimeout,
					func(id store.Identity, width, height int) (tea.Model, error) {
						app, err := enter(id, width, height)
						if err == nil {
							linked.Store(true)
							release()
						}
						return app, err
					})
				gate.OnGiveUp = func() {
					release()
					gaveUp()
				}
				model = gate
			default:
				log.Error("identity lookup", "error", err)
				wish.Fatalln(sess, "forge-bbs: sign-in is unavailable right now, try again in a minute")
				return nil
			}
		}

		opts := bubbletea.MakeOptions(sess)
		if !cfg.AutoColor {
			opts = append(opts, tea.WithColorProfile(colorprofile.TrueColor))
		}
		p = tea.NewProgram(model, opts...)
		close(ready)
		return p
	}

	opts := []ssh.Option{
		wish.WithAddress(cfg.Addr),
		wish.WithHostKeyPath(filepath.Join(cfg.DataDir, "host_ed25519")),
		wish.WithMiddleware(
			bubbletea.MiddlewareWithProgramHandler(handler),
			activeterm.Middleware(),
			logging.Middleware(),
		),
	}
	if cfg.Dev {
		log.Warn("DEV MODE: no authentication, identity is the SSH username. Do not expose this address.", "addr", cfg.Addr)
	} else {
		// Any plain public key may connect: possession of the key is all
		// SSH proves, and forge-proxy decides who it belongs to. A
		// certificate is refused, because it speaks for a CA rather than
		// for a key a member holds.
		opts = append(opts, wish.WithPublicKeyAuth(func(_ ssh.Context, key ssh.PublicKey) bool {
			_, isCert := key.(*gossh.Certificate)
			return !isCert
		}))
	}
	srv, err := wish.NewServer(opts...)
	if err != nil {
		return nil, err
	}
	srv.HandshakeTimeout = handshakeTimeout
	srv.EnableProxyProtocol = cfg.ProxyProtocol
	if bans != nil {
		// Refuse banned addresses before spending a handshake on them.
		srv.ConnCallback = func(_ ssh.Context, conn net.Conn) net.Conn {
			if _, banned := bans.BannedUntil(guard.Host(conn.RemoteAddr())); banned {
				return nil // the server closes it
			}
			return conn
		}
		// A handshake that did not authenticate is a strike: a password
		// guess, a key the client could not sign for, a certificate. A
		// port check that connects and hangs up is not.
		srv.ConnectionFailedCallback = func(conn net.Conn, err error) {
			if errors.Is(err, io.EOF) {
				return
			}
			// Behind a forwarder, a connection with no PROXY header did not
			// come from a member: it is a health check or something else on
			// the private network. It is closed either way; banning its
			// address would only ban the checker.
			if errors.Is(err, proxyproto.ErrNoProxyProtocol) {
				return
			}
			strike(conn.RemoteAddr(), err.Error())
		}
	}
	return srv, nil
}

func main() {
	cfg, err := loadConfig()
	if err != nil {
		log.Fatal(err)
	}
	st, err := store.Open(filepath.Join(cfg.DataDir, "bbs.db"))
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()

	srv, err := newServer(cfg, st, hub.New())
	if err != nil {
		log.Fatal(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Chat is the fast lane: sweep out anything past its seven days.
	go func() {
		tick := time.NewTicker(time.Hour)
		defer tick.Stop()
		for {
			if n, err := st.ExpireChat(ctx); err != nil {
				log.Error("expire chat", "error", err)
			} else if n > 0 {
				log.Info("expired chat messages", "count", n)
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()

	go func() {
		log.Info("forge-bbs listening", "addr", cfg.Addr, "dev", cfg.Dev)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, ssh.ErrServerClosed) {
			log.Error("server stopped", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, ssh.ErrServerClosed) {
		log.Error("shutdown", "error", err)
	}
}
