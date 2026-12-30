package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	gossh "golang.org/x/crypto/ssh"

	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/store"
)

func newSigner(t *testing.T) gossh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := gossh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// fakeProxy stands in for forge-proxy's SSH service API.
type fakeProxy struct {
	t      *testing.T
	srv    *httptest.Server
	mu     sync.Mutex
	linked map[string]map[string]any // fingerprint -> identity JSON
	asked  []string                  // fingerprints looked up, in order
	down   bool
}

const proxyToken = "e2e-service-token-0123456789abcdef0123456789"

func newFakeProxy(t *testing.T) *fakeProxy {
	f := &fakeProxy{t: t, linked: map[string]map[string]any{}}
	mux := http.NewServeMux()
	guard := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			down := f.down
			f.mu.Unlock()
			if down {
				http.Error(w, "down", http.StatusBadGateway)
				return
			}
			if r.Header.Get("Authorization") != "Bearer "+proxyToken || r.Host != "auth.forge.test" {
				http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
				return
			}
			next(w, r)
		}
	}
	mux.HandleFunc("GET /internal/ssh/identity", guard(func(w http.ResponseWriter, r *http.Request) {
		fp := r.URL.Query().Get("fingerprint")
		f.mu.Lock()
		f.asked = append(f.asked, fp)
		id, ok := f.linked[fp]
		f.mu.Unlock()
		if !ok {
			http.Error(w, `{"error":"unknown_key"}`, http.StatusNotFound)
			return
		}
		json.NewEncoder(w).Encode(id)
	}))
	mux.HandleFunc("POST /internal/ssh/enroll", guard(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			PublicKey string `json:"public_key"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		pub, _, _, _, err := gossh.ParseAuthorizedKey([]byte(req.PublicKey))
		if err != nil {
			http.Error(w, `{"error":"bad_public_key"}`, http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{
			"fingerprint": gossh.FingerprintSHA256(pub),
			"enroll_url":  "https://auth.forge.test/ssh/enroll/tok-" + gossh.FingerprintSHA256(pub)[7:15],
			"expires_in":  600,
		})
	}))
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

// link is what happens when the member signs in at the enrollment page.
func (f *fakeProxy) link(key gossh.PublicKey, userID int64, name string, roles ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.linked[gossh.FingerprintSHA256(key)] = map[string]any{
		"user_id": userID, "email": strings.ToLower(name) + "@example.com", "name": name, "roles": roles,
	}
}

func (f *fakeProxy) unlink(key gossh.PublicKey) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.linked, gossh.FingerprintSHA256(key))
}

func (f *fakeProxy) wasAsked(key gossh.PublicKey) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.asked, gossh.FingerprintSHA256(key))
}

func (f *fakeProxy) config() config {
	return config{ProxyURL: f.srv.URL, ProxyHost: "auth.forge.test", ProxyToken: proxyToken}
}

// startServer runs the real server on a random local port.
func startServer(t *testing.T, cfg config) (addr string, st *store.Store) {
	t.Helper()
	cfg.DataDir = t.TempDir()
	st, err := store.Open(filepath.Join(cfg.DataDir, "bbs.db"))
	if err != nil {
		t.Fatal(err)
	}
	srv, err := newServer(cfg, st, hub.New(), nil)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close(); st.Close() })
	return ln.Addr().String(), st
}

// terminal is an SSH session with a PTY whose output is collected.
type terminal struct {
	t    *testing.T
	in   io.WriteCloser
	out  chan string
	seen strings.Builder
}

func dial(t *testing.T, addr, user string, auth ...gossh.AuthMethod) (*gossh.Client, error) {
	return gossh.Dial("tcp", addr, &gossh.ClientConfig{
		User:            user,
		Auth:            auth,
		HostKeyCallback: gossh.InsecureIgnoreHostKey(), // test server, key generated a moment ago
		Timeout:         5 * time.Second,
	})
}

func openTerminal(t *testing.T, client *gossh.Client) *terminal {
	t.Helper()
	sess, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })
	if err := sess.RequestPty("xterm-256color", 34, 120, gossh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	in, _ := sess.StdinPipe()
	stdout, _ := sess.StdoutPipe()
	stderr, _ := sess.StderrPipe()
	if err := sess.Shell(); err != nil {
		t.Fatal(err)
	}
	term := &terminal{t: t, in: in, out: make(chan string, 256)}
	// A real terminal shows both streams, so collect both. The channel
	// closes once both have ended.
	var streams sync.WaitGroup
	for _, r := range []io.Reader{stdout, stderr} {
		streams.Go(func() {
			buf := make([]byte, 32*1024)
			for {
				n, err := r.Read(buf)
				if n > 0 {
					term.out <- string(buf[:n])
				}
				if err != nil {
					return
				}
			}
		})
	}
	go func() {
		streams.Wait()
		close(term.out)
	}()
	return term
}

// squash removes escape sequences and all whitespace, because the renderer
// is free to move the cursor instead of printing spaces.
func squash(s string) string {
	return strings.Join(strings.Fields(ansi.Strip(s)), "")
}

func (term *terminal) expect(want string) {
	term.t.Helper()
	deadline := time.After(10 * time.Second)
	for !strings.Contains(squash(term.seen.String()), squash(want)) {
		select {
		case chunk, ok := <-term.out:
			if !ok {
				term.t.Fatalf("session closed before %q appeared; saw:\n%s", want, ansi.Strip(term.seen.String()))
			}
			term.seen.WriteString(chunk)
		case <-deadline:
			term.t.Fatalf("timed out waiting for %q; saw:\n%s", want, ansi.Strip(term.seen.String()))
		}
	}
}

func (term *terminal) send(keys string) {
	term.t.Helper()
	term.seen.Reset()
	if _, err := io.WriteString(term.in, keys); err != nil {
		term.t.Fatal(err)
	}
}

func TestNewKeyGetsALinkThenCarriesOn(t *testing.T) {
	proxy := newFakeProxy(t)
	addr, st := startServer(t, proxy.config())
	alice := newSigner(t)
	fp := gossh.FingerprintSHA256(alice.PublicKey())

	client, err := dial(t, addr, "whatever", gossh.PublicKeys(alice))
	if err != nil {
		t.Fatalf("a new key could not connect: %v", err)
	}
	defer client.Close()
	term := openTerminal(t, client)

	// The gate shows this key's fingerprint and the link from the proxy.
	term.expect("This key is new here")
	term.expect(fp)
	term.expect("https://auth.forge.test/ssh/enroll/tok-" + fp[7:15])
	if members, _ := st.Members(t.Context(), ""); len(members) != 0 {
		t.Fatalf("a member exists before anyone signed in: %+v", members)
	}

	// Alice signs in at the link. The session carries on without her
	// touching the terminal.
	proxy.link(alice.PublicKey(), 42, "Alice", "admin")
	term.expect("Signed in as Alice (alice@example.com)")
	term.expect("2 profile")

	members, err := st.Members(t.Context(), "")
	if err != nil || len(members) != 1 || members[0].ForgeUserID != 42 || !members[0].IsAdmin() {
		t.Fatalf("members = %+v, err = %v", members, err)
	}
}

func TestLinkedKeysGoStraightInAndChatIsLive(t *testing.T) {
	proxy := newFakeProxy(t)
	addr, _ := startServer(t, proxy.config())
	alice, bob := newSigner(t), newSigner(t)
	proxy.link(alice.PublicKey(), 42, "Alice")
	proxy.link(bob.PublicKey(), 43, "Bob")

	ac, err := dial(t, addr, "alice", gossh.PublicKeys(alice))
	if err != nil {
		t.Fatal(err)
	}
	defer ac.Close()
	at := openTerminal(t, ac)
	at.expect("Signed in as Alice")
	if strings.Contains(squash(at.seen.String()), squash("This key is new here")) {
		t.Fatal("a linked key was shown the sign-in link")
	}
	at.send("\x1b")
	at.expect("BOARDS")
	at.send("2")
	at.expect("HERE NOW")

	bc, err := dial(t, addr, "bob", gossh.PublicKeys(bob))
	if err != nil {
		t.Fatal(err)
	}
	defer bc.Close()
	bt := openTerminal(t, bc)
	bt.expect("Signed in as Bob")
	bt.send("\x1b")
	bt.expect("BOARDS")
	bt.send("2")
	bt.expect("HERE NOW")

	// Bob says something; it shows up on Alice's screen without her doing anything.
	at.seen.Reset()
	bt.send("\rhello from bob\r")
	at.expect("@bob hello from bob")
}

// The SSH username is not an identity: the key decides, every time.
func TestIdentityComesFromTheKeyNotTheUsername(t *testing.T) {
	proxy := newFakeProxy(t)
	addr, _ := startServer(t, proxy.config())
	alice, mallory := newSigner(t), newSigner(t)
	proxy.link(alice.PublicKey(), 42, "Alice")

	// Mallory connects as "alice" with her own key: she gets the link
	// screen for her own key, never Alice's session.
	client, err := dial(t, addr, "alice", gossh.PublicKeys(mallory))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	term := openTerminal(t, client)
	term.expect("This key is new here")
	term.expect(gossh.FingerprintSHA256(mallory.PublicKey()))
	if strings.Contains(squash(term.seen.String()), squash("Signed in as Alice")) {
		t.Fatal("username alone signed someone in as Alice")
	}
}

// forgedSigner offers one key but signs with another: someone who knows a
// member's public key (they are public) but not the private half.
type forgedSigner struct {
	claimed gossh.PublicKey
	real    gossh.Signer
}

func (f forgedSigner) PublicKey() gossh.PublicKey { return f.claimed }
func (f forgedSigner) Sign(rand io.Reader, data []byte) (*gossh.Signature, error) {
	return f.real.Sign(rand, data)
}

func TestRefusedConnections(t *testing.T) {
	proxy := newFakeProxy(t)
	addr, _ := startServer(t, proxy.config())
	alice := newSigner(t)
	proxy.link(alice.PublicKey(), 42, "Alice")

	// A certificate for a perfectly good key is still refused.
	ca := newSigner(t)
	certKey := newSigner(t)
	cert := &gossh.Certificate{Key: certKey.PublicKey(), CertType: gossh.UserCert, ValidPrincipals: []string{"alice"}, ValidBefore: gossh.CertTimeInfinity}
	if err := cert.SignCert(rand.Reader, ca); err != nil {
		t.Fatal(err)
	}
	certSigner, err := gossh.NewCertSigner(cert, certKey)
	if err != nil {
		t.Fatal(err)
	}

	cases := map[string]gossh.AuthMethod{
		"password":                     gossh.Password("hunter2"),
		"a key it cannot sign for":     gossh.PublicKeys(forgedSigner{claimed: alice.PublicKey(), real: newSigner(t)}),
		"a certificate":                gossh.PublicKeys(certSigner),
		"keyboard-interactive answers": gossh.KeyboardInteractive(func(string, string, []string, []bool) ([]string, error) { return nil, nil }),
	}
	for name, auth := range cases {
		t.Run(name, func(t *testing.T) {
			client, err := dial(t, addr, "alice", auth)
			if err == nil {
				client.Close()
				t.Fatal("connection was accepted")
			}
		})
	}
	// Knowing Alice's public key got nobody a session, so the proxy was
	// never even asked about it.
	if proxy.wasAsked(alice.PublicKey()) {
		t.Fatal("an unauthenticated connection triggered an identity lookup for Alice's key")
	}
}

// Removing a key at the proxy takes effect on the very next connection.
func TestUnlinkingAKeySignsItOutNextTime(t *testing.T) {
	proxy := newFakeProxy(t)
	addr, _ := startServer(t, proxy.config())
	alice := newSigner(t)
	proxy.link(alice.PublicKey(), 42, "Alice")

	c1, err := dial(t, addr, "alice", gossh.PublicKeys(alice))
	if err != nil {
		t.Fatal(err)
	}
	openTerminal(t, c1).expect("Signed in as Alice")
	c1.Close()

	proxy.unlink(alice.PublicKey())
	c2, err := dial(t, addr, "alice", gossh.PublicKeys(alice))
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	openTerminal(t, c2).expect("This key is new here")
}

// If forge-proxy cannot be reached or rejects us, nobody gets in and nobody
// is sent to enroll.
func TestProxyTroubleFailsClosed(t *testing.T) {
	alice := newSigner(t)

	t.Run("proxy down", func(t *testing.T) {
		proxy := newFakeProxy(t)
		proxy.link(alice.PublicKey(), 42, "Alice")
		addr, st := startServer(t, proxy.config())
		proxy.mu.Lock()
		proxy.down = true
		proxy.mu.Unlock()
		client, err := dial(t, addr, "alice", gossh.PublicKeys(alice))
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		term := openTerminal(t, client)
		term.expect("sign-in is unavailable right now")
		if members, _ := st.Members(t.Context(), ""); len(members) != 0 {
			t.Fatalf("a member was created while the proxy was down: %+v", members)
		}
	})

	t.Run("wrong service token", func(t *testing.T) {
		proxy := newFakeProxy(t)
		proxy.link(alice.PublicKey(), 42, "Alice")
		cfg := proxy.config()
		cfg.ProxyToken = "the-wrong-token-0123456789abcdef0123456789"
		addr, _ := startServer(t, cfg)
		client, err := dial(t, addr, "alice", gossh.PublicKeys(alice))
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		openTerminal(t, client).expect("sign-in is unavailable right now")
	})
}

func TestConfigRequiresTheProxyOrDevMode(t *testing.T) {
	for _, k := range []string{"FORGE_BBS_DEV", "FORGE_BBS_PROXY_URL", "FORGE_BBS_PROXY_TOKEN", "FORGE_BBS_PROXY_HOST"} {
		t.Setenv(k, "")
	}
	if _, err := loadConfig(); err == nil {
		t.Error("no proxy and no dev mode should not start")
	}
	t.Setenv("FORGE_BBS_DEV", "1")
	if _, err := loadConfig(); err != nil {
		t.Errorf("dev mode: %v", err)
	}
	t.Setenv("FORGE_BBS_PROXY_URL", "http://forge-proxy:8080")
	if _, err := loadConfig(); err == nil {
		t.Error("dev mode together with a proxy should not start")
	}
	t.Setenv("FORGE_BBS_DEV", "")
	if _, err := loadConfig(); err == nil {
		t.Error("a proxy URL without a token should not start")
	}
	t.Setenv("FORGE_BBS_PROXY_TOKEN", proxyToken)
	if _, err := loadConfig(); err != nil {
		t.Errorf("proxy mode: %v", err)
	}
}

func TestDevModeUsesTheSSHUsername(t *testing.T) {
	addr, _ := startServer(t, config{Dev: true})
	client, err := dial(t, addr, "clint")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	term := openTerminal(t, client)
	term.expect("Signed in as clint (clint@dev.local)")
}

// SSH clients do not forward COLORTERM, so without forcing it the server
// would downsample the palette to 256 colors. The page background must reach
// the wire as the exact 24-bit Forge color.
func TestPaletteIsSentInFullColor(t *testing.T) {
	addr, _ := startServer(t, config{Dev: true})
	client, err := dial(t, addr, "clint")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	term := openTerminal(t, client)
	term.expect("Signed in as clint")
	if raw := term.seen.String(); !strings.Contains(raw, "48;2;11;14;19") {
		t.Fatalf("page background was not sent as 24-bit color; output starts:\n%q", raw[:min(len(raw), 400)])
	}
}

// waitRefused dials until the server turns the address away, because a ban
// is recorded just after the failed connection that triggers it closes.
func waitRefused(t *testing.T, addr string, auth gossh.AuthMethod) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		client, err := dial(t, addr, "alice", auth)
		if err != nil {
			return
		}
		client.Close()
		if time.Now().After(deadline) {
			t.Fatal("address was never banned")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestThreeFailedAttemptsBanTheAddress(t *testing.T) {
	proxy := newFakeProxy(t)
	cfg := proxy.config()
	cfg.BanAfter, cfg.BanFor = 3, 2*time.Second
	addr, _ := startServer(t, cfg)
	alice := newSigner(t)
	proxy.link(alice.PublicKey(), 42, "Alice")

	for i := range 3 {
		if client, err := dial(t, addr, "alice", gossh.Password("guess")); err == nil {
			client.Close()
			t.Fatalf("password attempt %d was accepted", i+1)
		}
	}
	// Now even a member with a good key is turned away from that address.
	waitRefused(t, addr, gossh.PublicKeys(alice))

	// The ban runs out by itself.
	time.Sleep(cfg.BanFor + 200*time.Millisecond)
	client, err := dial(t, addr, "alice", gossh.PublicKeys(alice))
	if err != nil {
		t.Fatalf("still refused after the ban ran out: %v", err)
	}
	defer client.Close()
	openTerminal(t, client).expect("Signed in as Alice")
}

func TestSigningInClearsEarlierFailures(t *testing.T) {
	proxy := newFakeProxy(t)
	cfg := proxy.config()
	cfg.BanAfter, cfg.BanFor = 3, time.Minute
	addr, _ := startServer(t, cfg)
	alice := newSigner(t)
	proxy.link(alice.PublicKey(), 42, "Alice")

	fail := func() {
		if client, err := dial(t, addr, "alice", gossh.Password("guess")); err == nil {
			client.Close()
			t.Fatal("password attempt was accepted")
		}
	}
	signIn := func() {
		t.Helper()
		client, err := dial(t, addr, "alice", gossh.PublicKeys(alice))
		if err != nil {
			t.Fatalf("member was refused: %v", err)
		}
		openTerminal(t, client).expect("Signed in as Alice")
		client.Close()
	}
	// Two slips, a good sign-in, two more slips: never three in a row.
	fail()
	fail()
	time.Sleep(50 * time.Millisecond)
	signIn()
	fail()
	fail()
	time.Sleep(50 * time.Millisecond)
	signIn()
}

func TestSignInScreenTimesOutAndCountsAsAFailure(t *testing.T) {
	proxy := newFakeProxy(t)
	cfg := proxy.config()
	cfg.LoginTimeout = 300 * time.Millisecond
	cfg.BanAfter, cfg.BanFor = 1, time.Minute
	addr, st := startServer(t, cfg)
	stranger := newSigner(t)

	client, err := dial(t, addr, "someone", gossh.PublicKeys(stranger))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	term := openTerminal(t, client)
	term.expect("This key is new here")
	term.expect("Sign-in timed out")

	// The server hangs up by itself a moment later.
	closed := time.After(10 * time.Second)
	for open := true; open; {
		select {
		case _, open = <-term.out:
		case <-closed:
			t.Fatal("session was still open long after the timeout")
		}
	}
	if members, _ := st.Members(t.Context(), ""); len(members) != 0 {
		t.Fatalf("a member exists though nobody signed in: %+v", members)
	}
	// With BanAfter=1 that one timeout is enough to be turned away.
	waitRefused(t, addr, gossh.PublicKeys(stranger))
}

func TestLimitsConfig(t *testing.T) {
	for _, k := range []string{"FORGE_BBS_DEV", "FORGE_BBS_PROXY_HOST", "FORGE_BBS_LOGIN_TIMEOUT", "FORGE_BBS_BAN_AFTER", "FORGE_BBS_BAN_FOR", "FORGE_BBS_PROXY_PROTOCOL"} {
		t.Setenv(k, "")
	}
	t.Setenv("FORGE_BBS_PROXY_URL", "http://forge-proxy:8080")
	t.Setenv("FORGE_BBS_PROXY_TOKEN", proxyToken)

	c, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.LoginTimeout != 5*time.Minute || c.BanAfter != 3 || c.BanFor != 15*time.Minute || c.ProxyProtocol {
		t.Errorf("defaults = %v / %d / %v / %v", c.LoginTimeout, c.BanAfter, c.BanFor, c.ProxyProtocol)
	}

	t.Setenv("FORGE_BBS_LOGIN_TIMEOUT", "2m")
	t.Setenv("FORGE_BBS_BAN_AFTER", "0")
	t.Setenv("FORGE_BBS_BAN_FOR", "1h")
	t.Setenv("FORGE_BBS_PROXY_PROTOCOL", "1")
	c, err = loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.LoginTimeout != 2*time.Minute || c.BanAfter != 0 || c.BanFor != time.Hour || !c.ProxyProtocol {
		t.Errorf("overrides = %v / %d / %v / %v", c.LoginTimeout, c.BanAfter, c.BanFor, c.ProxyProtocol)
	}

	for key, bad := range map[string]string{"FORGE_BBS_LOGIN_TIMEOUT": "5s", "FORGE_BBS_BAN_AFTER": "-1", "FORGE_BBS_BAN_FOR": "soon"} {
		t.Setenv(key, bad)
		if _, err := loadConfig(); err == nil {
			t.Errorf("%s=%q was accepted", key, bad)
		}
		t.Setenv(key, "")
	}
}

// dialVia connects the way a TCP forwarder (Fly's proxy_proto handler) does:
// a PROXY protocol v1 line naming the member's address, then plain SSH.
func dialVia(t *testing.T, addr, claimed string, auth gossh.AuthMethod) (*gossh.Client, error) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return nil, err
	}
	if _, err := io.WriteString(conn, "PROXY TCP4 "+claimed+" 192.0.2.1 51234 22\r\n"); err != nil {
		conn.Close()
		return nil, err
	}
	c, chans, reqs, err := gossh.NewClientConn(conn, addr, &gossh.ClientConfig{
		User:            "alice",
		Auth:            []gossh.AuthMethod{auth},
		HostKeyCallback: gossh.InsecureIgnoreHostKey(), // test server, key generated a moment ago
		Timeout:         5 * time.Second,
	})
	if err != nil {
		conn.Close()
		return nil, err
	}
	return gossh.NewClient(c, chans, reqs), nil
}

// Behind a forwarder every connection comes from the forwarder's address.
// With the PROXY protocol on, bans must land on the address the header
// names, and on nobody else.
func TestProxyProtocolBansTheMembersAddressNotTheForwarder(t *testing.T) {
	proxy := newFakeProxy(t)
	cfg := proxy.config()
	cfg.BanAfter, cfg.BanFor = 3, time.Minute
	cfg.ProxyProtocol = true
	addr, _ := startServer(t, cfg)
	alice := newSigner(t)
	proxy.link(alice.PublicKey(), 42, "Alice")

	const guesser, member = "203.0.113.7", "198.51.100.9"
	for i := range 3 {
		if client, err := dialVia(t, addr, guesser, gossh.Password("guess")); err == nil {
			client.Close()
			t.Fatalf("password attempt %d was accepted", i+1)
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		client, err := dialVia(t, addr, guesser, gossh.PublicKeys(alice))
		if err != nil {
			break
		}
		client.Close()
		if time.Now().After(deadline) {
			t.Fatal("the guessing address was never banned")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Same forwarder, different member address: still welcome.
	client, err := dialVia(t, addr, member, gossh.PublicKeys(alice))
	if err != nil {
		t.Fatalf("a member at another address was refused: %v", err)
	}
	defer client.Close()
	openTerminal(t, client).expect("Signed in as Alice")
}

// A health check connects straight to the port, sends no PROXY header and
// hangs up. That is not a failed sign-in and must never ban the checker.
func TestHeaderlessHealthChecksAreNotStrikes(t *testing.T) {
	proxy := newFakeProxy(t)
	cfg := proxy.config()
	cfg.BanAfter, cfg.BanFor = 3, time.Minute
	cfg.ProxyProtocol = true
	addr, _ := startServer(t, cfg)
	alice := newSigner(t)
	proxy.link(alice.PublicKey(), 42, "Alice")

	for range 5 {
		conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		conn.Close()
		// What a checker that says something else looks like.
		conn, err = net.DialTimeout("tcp", addr, 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(conn, "SSH-2.0-check\r\n")
		io.Copy(io.Discard, conn)
		conn.Close()
	}
	time.Sleep(200 * time.Millisecond)

	// The checker dialed from 127.0.0.1. A member whose header names that
	// same address would be refused if the checks had counted.
	client, err := dialVia(t, addr, "127.0.0.1", gossh.PublicKeys(alice))
	if err != nil {
		t.Fatalf("the checker's address was banned: %v", err)
	}
	defer client.Close()
	openTerminal(t, client).expect("Signed in as Alice")
}

// Threads are live too: a new thread, and a reply to one, reach another
// member's screen without them pressing anything.
func TestThreadsAndRepliesAreLive(t *testing.T) {
	proxy := newFakeProxy(t)
	addr, _ := startServer(t, proxy.config())
	alice, bob := newSigner(t), newSigner(t)
	proxy.link(alice.PublicKey(), 42, "Alice")
	proxy.link(bob.PublicKey(), 43, "Bob")

	enter := func(user string, key gossh.Signer) *terminal {
		c, err := dial(t, addr, user, gossh.PublicKeys(key))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		term := openTerminal(t, c)
		term.expect("Signed in as")
		term.send("\x1b")
		term.expect("BOARDS")
		return term
	}
	at, bt := enter("alice", alice), enter("bob", bob)

	// Alice is looking at the board. Bob starts a thread in it.
	at.seen.Reset()
	bt.send("n")
	bt.send("A live thread\rthe opening post")
	bt.send("\x13") // ctrl+s
	bt.expect("posted in")
	at.expect("A live thread")

	// Bob opens his thread, ready to reply.
	bt.send("\r")
	bt.expect("ACTIONS")

	// Alice has the thread selected in the list, not open: its reply count
	// moves when Bob replies. (Only the count is checked: the renderer
	// sends changed cells, not whole lines.)
	at.send("\r")
	at.seen.Reset()
	bt.send("r")
	bt.send("a first reply")
	bt.send("\x13")
	bt.expect("reply posted")
	at.expect("1 reply")

	// Alice has the thread open: the next reply appears in it.
	at.send("\r")
	at.expect("the opening post")
	at.seen.Reset()
	bt.send("r")
	bt.send("reply seen in the open thread")
	bt.send("\x13")
	at.expect("reply seen in the open thread")
}

// With the intro on, a member sees it play over SSH and then lands on the
// app without pressing anything.
func TestLoginIntroPlaysThenHandsOver(t *testing.T) {
	proxy := newFakeProxy(t)
	cfg := proxy.config()
	cfg.Intro = true
	addr, _ := startServer(t, cfg)
	alice := newSigner(t)
	proxy.link(alice.PublicKey(), 42, "Alice")

	client, err := dial(t, addr, "alice", gossh.PublicKeys(alice))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	term := openTerminal(t, client)
	term.expect("any key skip")
	term.expect("1 online")
	term.expect("Signed in as Alice")

	// A second connection skips it with a key.
	again, err := dial(t, addr, "alice", gossh.PublicKeys(alice))
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	t2 := openTerminal(t, again)
	t2.expect("any key skip")
	started := time.Now()
	t2.send(" ")
	t2.expect("Signed in as Alice")
	if took := time.Since(started); took > 1500*time.Millisecond {
		t.Fatalf("a key did not skip the intro: the app took %v to appear", took)
	}
}

// "forge-bbs moderator" on the server makes a moderator when nobody has the
// admin role to do it from inside.
func TestModeratorCommand(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FORGE_BBS_DATA_DIR", dir)
	var out strings.Builder
	if err := moderatorCommand([]string{"dana"}, &out); err == nil || !strings.Contains(err.Error(), "no database") {
		t.Fatalf("with no database: %v", err)
	}
	st, err := store.Open(filepath.Join(dir, "bbs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	dana, err := st.UpsertMember(t.Context(), store.Identity{ForgeUserID: 1, Email: "dana@example.com", Name: "dana"})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{nil, {"dana", "maybe"}, {"dana", "on", "extra"}} {
		if err := moderatorCommand(bad, &out); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Errorf("%v: %v, want the usage", bad, err)
		}
	}
	if err := moderatorCommand([]string{"nobody"}, &out); err == nil || !strings.Contains(err.Error(), "nobody here goes by @nobody") {
		t.Errorf("an unknown handle: %v", err)
	}
	// While the server has the database open, as it will.
	if err := moderatorCommand([]string{"@dana"}, &out); err != nil {
		t.Fatal(err)
	}
	if m, _ := st.Member(t.Context(), dana.ID); !m.Moderator || !strings.Contains(out.String(), "@dana is a moderator now") {
		t.Fatalf("dana = %+v, said %q", m, out.String())
	}
	if err := moderatorCommand([]string{"dana", "off"}, &out); err != nil {
		t.Fatal(err)
	}
	if m, _ := st.Member(t.Context(), dana.ID); m.Moderator {
		t.Fatal("dana is still a moderator")
	}
}
