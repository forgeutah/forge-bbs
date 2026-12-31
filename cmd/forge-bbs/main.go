// Command forge-bbs is the Forge Utah community BBS: a terminal UI for
// threads, chat and people, served over SSH.
//
// Members connect to it directly. It accepts any SSH key, then asks
// forge-proxy which Forge member that key belongs to. A key forge-proxy has
// never seen gets a one-time sign-in link; once the member signs in there,
// the session carries on. For local development, FORGE_BBS_DEV=1 skips all
// of that and trusts the SSH username.
//
// Behind forge-proxy's SSH bastion (FORGE_BBS_SSH_CA) members connect to the
// proxy instead. The bastion checks the member's key and connects here with
// a certificate from its CA, which carries that key's fingerprint; forge-bbs
// asks forge-proxy who the fingerprint belongs to, as before. Nothing
// without such a certificate gets in.
//
// The same process can serve the BBS to browsers (internal/web), over the
// same store and hub. That side has no sign-in of its own: it sits behind
// forge-proxy, which reaches it over the tailnet, and trusts the proxy's
// identity headers once the shared secret checks out.
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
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
	"github.com/forgeutah/forge-bbs/internal/preview"
	"github.com/forgeutah/forge-bbs/internal/store"
	"github.com/forgeutah/forge-bbs/internal/tui"
	"github.com/forgeutah/forge-bbs/internal/web"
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

	// SSHCA puts forge-bbs behind forge-proxy's SSH bastion: only a
	// certificate signed by one of these CA keys may connect. The member
	// is whoever owns the key whose fingerprint the certificate carries,
	// which is asked of forge-proxy with the settings above.
	SSHCA string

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

	// Previews fetches what the links in posts lead to and shows it under
	// the post: a picture, or a page's title. FORGE_BBS_PREVIEWS=off
	// leaves links as links and fetches nothing.
	Previews bool

	// Images, when set, is how every terminal is sent pictures, instead of
	// asking each one what it can draw. For trying a terminal the check
	// gets wrong; a terminal that does not speak the protocol shows nothing
	// or garbage, so it is not for production.
	Images tea.ImageProtocol

	// AutoColor lets Bubble Tea guess each client's color depth. Off by
	// default: SSH does not forward COLORTERM, so the guess is 256 colors
	// even on terminals that do full color, and the Forge palette's dark
	// blues collapse into teal and flat gray.
	AutoColor bool

	// The web front end. It is on when WebAddr is set: localhost in dev
	// mode, otherwise an address forge-proxy reaches over the tailnet.
	// Outside dev mode the front end trusts forge-proxy's identity headers,
	// and ProxySecrets is how a request proves it came from the proxy.
	WebAddr      string
	ProxySecrets []string
	SlackTeamID  string
	WebURL       string
	AuthURL      string
	SSHHost      string
}

// webOn reports whether the web front end is configured.
func (c config) webOn() bool { return c.WebAddr != "" }

// devWebAddr is where the web front end listens in dev mode unless told
// otherwise.
const devWebAddr = "127.0.0.1:23280"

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
		SSHCA:      strings.TrimSpace(os.Getenv("FORGE_BBS_SSH_CA")),
		AutoColor:  os.Getenv("FORGE_BBS_COLORS") == "auto",
		Intro:      os.Getenv("FORGE_BBS_INTRO") != "off",
		Previews:   os.Getenv("FORGE_BBS_PREVIEWS") != "off",

		LoginTimeout:  tui.DefaultLoginTimeout,
		BanAfter:      3,
		BanFor:        15 * time.Minute,
		ProxyProtocol: os.Getenv("FORGE_BBS_PROXY_PROTOCOL") == "1",

		WebAddr:     os.Getenv("FORGE_BBS_WEB_ADDR"),
		SlackTeamID: os.Getenv("FORGE_BBS_SLACK_TEAM_ID"),
		WebURL:      os.Getenv("FORGE_BBS_WEB_URL"),
		AuthURL:     os.Getenv("FORGE_BBS_AUTH_URL"),
		SSHHost:     env("FORGE_BBS_SSH_HOST", "bbs.forgeut.dev"),
	}
	switch v := os.Getenv("FORGE_BBS_IMAGES"); v {
	case "":
	case "kitty":
		c.Images = tea.ImageProtocolKitty
	case "iterm2":
		c.Images = tea.ImageProtocolITerm2
	case "sixel":
		c.Images = tea.ImageProtocolSixel
	case "blocks":
		c.Images = tea.ImageProtocolHalfBlocks
	default:
		return c, fmt.Errorf("FORGE_BBS_IMAGES is %q: it is kitty, iterm2, sixel or blocks, or unset to ask each terminal", v)
	}
	for _, secret := range strings.Split(os.Getenv("FORGE_BBS_PROXY_SECRET"), ",") {
		if secret = strings.TrimSpace(secret); secret != "" {
			c.ProxySecrets = append(c.ProxySecrets, secret)
		}
	}
	if c.Dev && c.WebAddr == "" {
		c.WebAddr = devWebAddr
	}
	// The portal for "account and sign out" is the auth host, which is what
	// the proxy URL names unless it is a tailnet address.
	if c.AuthURL == "" && c.ProxyHost == "" && strings.HasPrefix(c.ProxyURL, "https://") {
		c.AuthURL = c.ProxyURL
	}
	if c.SSHCA != "" {
		if _, err := identity.ParseAuthority(c.SSHCA); err != nil {
			return c, fmt.Errorf("FORGE_BBS_SSH_CA: %w", err)
		}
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
	case c.Dev && (c.ProxyURL != "" || c.ProxyToken != "" || c.SSHCA != ""):
		return c, errors.New("set FORGE_BBS_DEV=1 or the forge-proxy settings (FORGE_BBS_SSH_CA, FORGE_BBS_PROXY_*), not both")
	case c.SSHCA != "" && c.ProxyProtocol:
		return c, errors.New("FORGE_BBS_PROXY_PROTOCOL has no use with FORGE_BBS_SSH_CA: the bastion opens its own connections and sends no PROXY header")
	case !c.Dev && (c.ProxyURL == "" || c.ProxyToken == ""):
		return c, errors.New("FORGE_BBS_PROXY_URL and FORGE_BBS_PROXY_TOKEN are required: they are how forge-bbs asks forge-proxy who an SSH key belongs to. Set FORGE_BBS_DEV=1 to run locally without the proxy")
	}
	switch {
	case c.Dev && len(c.ProxySecrets) > 0:
		return c, errors.New("dev mode serves the web front end with no sign-in: unset FORGE_BBS_PROXY_SECRET, or FORGE_BBS_DEV")
	case !c.Dev && c.webOn() && len(c.ProxySecrets) == 0:
		return c, errors.New("FORGE_BBS_PROXY_SECRET is required for the web front end: it is forge-proxy's PROXY_SECRET, and how a request proves it came through the proxy")
	case !c.Dev && !c.webOn() && len(c.ProxySecrets) > 0:
		return c, errors.New("FORGE_BBS_PROXY_SECRET is set but the web front end has nowhere to listen: set FORGE_BBS_WEB_ADDR")
	}
	for _, secret := range c.ProxySecrets {
		if len(secret) < web.MinSecretLen {
			return c, fmt.Errorf("FORGE_BBS_PROXY_SECRET entries must be at least %d characters", web.MinSecretLen)
		}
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

// restartStatus is the exit status that asks forge-proxy's bastion to
// reconnect a member instead of ending their session (EX_TEMPFAIL). It is
// sent to every open session when forge-bbs is stopping.
const restartStatus = 75

// server is the SSH server plus the one thing main needs beyond it.
type server struct {
	*ssh.Server
	// restart ends every open session the way that tells the bastion to
	// bring the member back once forge-bbs is up again. It does nothing
	// when members connect directly: an ssh client has no use for it.
	restart func()
}

// newServer wires the SSH server. It is separate from main so tests can run
// a real server on a random port.
func newServer(cfg config, st *store.Store, h *hub.Hub, pv *preview.Service) (*server, error) {
	// Behind the bastion every connection comes from forge-proxy, which has
	// already checked the member's key: there is one caller to trust and
	// nobody to ban. authority is nil in the other two modes.
	var authority *identity.Authority
	if cfg.SSHCA != "" {
		var err error
		if authority, err = identity.ParseAuthority(cfg.SSHCA); err != nil {
			return nil, err
		}
	}
	// Banning only makes sense when identities are real and members
	// connect from their own addresses.
	var bans *guard.Guard
	if !cfg.Dev && authority == nil {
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

	restarting := make(chan struct{})
	var restartOnce sync.Once
	restart := func() {
		if authority != nil {
			restartOnce.Do(func() { close(restarting) })
		}
	}
	// afterProgram runs when a session's program has finished. If that was
	// because forge-bbs is stopping, the session ends with restartStatus.
	afterProgram := func(next ssh.Handler) ssh.Handler {
		return func(sess ssh.Session) {
			select {
			case <-restarting:
				_ = sess.Exit(restartStatus)
				return
			default:
			}
			next(sess)
		}
	}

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
			app := tui.New(sess.Context(), st, h, member, width, height).WithPreviews(pv)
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
		case authority != nil:
			// The certificate is checked again here, so the identity is
			// only ever read from one this function has itself verified.
			cert, err := authority.Check(sess.User(), sess.PublicKey())
			if err != nil {
				wish.Fatalln(sess, "forge-bbs: connect through forge-proxy")
				return nil
			}
			fp, err := identity.Fingerprint(cert)
			if err != nil {
				log.Error("bastion certificate", "error", err)
				wish.Fatalln(sess, "forge-bbs: sign-in is unavailable right now, try again in a minute")
				return nil
			}
			ctx, cancel := context.WithTimeout(sess.Context(), 6*time.Second)
			id, err := client.LookupFingerprint(ctx, fp)
			cancel()
			if err != nil {
				// The bastion only lets linked keys through, so an unknown
				// key here is as much a fault as an unreachable proxy.
				log.Error("identity lookup", "error", err, "fingerprint", fp)
				wish.Fatalln(sess, "forge-bbs: sign-in is unavailable right now, try again in a minute")
				return nil
			}
			app, err := enter(id, pty.Window.Width, pty.Window.Height)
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
		if cfg.Images != tea.ImageProtocolAuto {
			opts = append(opts, tea.WithImageProtocol(cfg.Images))
		}
		p = tea.NewProgram(model, opts...)
		close(ready)
		go func() {
			select {
			case <-restarting:
				p.Quit()
			case <-sess.Context().Done():
			}
		}()
		return p
	}

	opts := []ssh.Option{
		wish.WithAddress(cfg.Addr),
		wish.WithHostKeyPath(filepath.Join(cfg.DataDir, "host_ed25519")),
		wish.WithMiddleware(
			// Listed first, so it is what the program handler calls when
			// the program is done.
			afterProgram,
			bubbletea.MiddlewareWithProgramHandler(handler),
			activeterm.Middleware(),
			logging.Middleware(),
		),
	}
	switch {
	case cfg.Dev:
		log.Warn("DEV MODE: no authentication, identity is the SSH username. Do not expose this address.", "addr", cfg.Addr)
	case authority != nil:
		// Only forge-proxy's bastion may connect: a certificate its CA
		// signed, for the user it names. A member's own key is refused
		// here, because nothing here could say whose it is.
		opts = append(opts, wish.WithPublicKeyAuth(func(ctx ssh.Context, key ssh.PublicKey) bool {
			_, err := authority.Check(ctx.User(), key)
			return err == nil
		}))
	default:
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
	return &server{Server: srv, restart: restart}, nil
}

// version is what this binary was built from. The build sets it from
// scripts/version.sh (see deploy/deploy.sh); a plain `go build` leaves it.
var version = "dev"

// moderatorCommand is "forge-bbs moderator <handle> [off]", run on the
// server: it makes a member a moderator, or with off stops them being one.
// It is the way in when nobody has forge-proxy's admin role, which is what
// doing this from inside the BBS takes. It opens the database in
// FORGE_BBS_DATA_DIR directly, and works while the server is running.
func moderatorCommand(args []string, out io.Writer) error {
	if len(args) < 1 || len(args) > 2 || (len(args) == 2 && args[1] != "on" && args[1] != "off") {
		return errors.New("usage: forge-bbs moderator <handle> [on|off]")
	}
	on := len(args) == 1 || args[1] == "on"
	path := filepath.Join(env("FORGE_BBS_DATA_DIR", "data"), "bbs.db")
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("no database at %s: set FORGE_BBS_DATA_DIR to the server's data directory", path)
	}
	st, err := store.Open(path)
	if err != nil {
		return err
	}
	defer st.Close()
	handle := strings.TrimPrefix(args[0], "@")
	switch err := st.SetModeratorByHandle(context.Background(), handle, on); {
	case errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("nobody here goes by @%s", handle)
	case err != nil:
		return err
	}
	if on {
		fmt.Fprintf(out, "@%s is a moderator now, and can delete anyone's posts.\n", handle)
	} else {
		fmt.Fprintf(out, "@%s is no longer a moderator.\n", handle)
	}
	return nil
}

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "version" || os.Args[1] == "--version") {
		fmt.Println(version)
		return
	}
	if len(os.Args) >= 2 && os.Args[1] == "moderator" {
		if err := moderatorCommand(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "forge-bbs:", err)
			os.Exit(1)
		}
		return
	}
	cfg, err := loadConfig()
	if err != nil {
		log.Fatal(err)
	}
	st, err := store.Open(filepath.Join(cfg.DataDir, "bbs.db"))
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	h := hub.New()
	// Link previews: what the links in posts lead to, fetched from here.
	// Without them (pv is nil) a link is a link.
	var pv *preview.Service
	if cfg.Previews {
		if pv, err = preview.New(st, filepath.Join(cfg.DataDir, "media")); err != nil {
			log.Fatal(err)
		}
		pv.OnChange = func() { h.Publish(hub.Event{Kind: hub.Preview}) }
		pv.Start(ctx)
	}
	srv, err := newServer(cfg, st, h, pv)
	if err != nil {
		log.Fatal(err)
	}
	var site *http.Server
	if cfg.webOn() {
		if site, err = newWeb(cfg, st, h, pv); err != nil {
			log.Fatal(err)
		}
	}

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
		log.Info("forge-bbs listening", "version", version, "addr", cfg.Addr, "dev", cfg.Dev)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, ssh.ErrServerClosed) {
			log.Error("server stopped", "error", err)
			stop()
		}
	}()

	if site != nil {
		go func() {
			// A web port that will not open must not take SSH down with
			// it: say so, loudly, and carry on.
			if err := serveWeb(cfg, site); err != nil {
				log.Error("web front end is not running", "error", err)
			}
		}()
	}

	<-ctx.Done()
	log.Info("shutting down")
	if site != nil {
		// Event streams never finish on their own, so cut them.
		site.Close()
	}
	srv.restart()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, ssh.ErrServerClosed) {
		log.Error("shutdown", "error", err)
	}
}
