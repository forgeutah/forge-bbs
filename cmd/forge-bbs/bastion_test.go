package main

import (
	"crypto/rand"
	"errors"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/identity"
	"github.com/forgeutah/forge-bbs/internal/store"
)

// bastionCert is a certificate as forge-proxy's bastion would mint one.
// Tests change fields on it before signing.
type bastionCert struct {
	principal   string
	certType    uint32
	from, to    time.Time
	fingerprint string // the fingerprint extension; "" leaves it out
	critical    map[string]string
}

// memberCert is the certificate the bastion mints for a member who signed
// in to it with memberKey.
func memberCert(email string, memberKey gossh.PublicKey) bastionCert {
	return bastionCert{
		principal: email, certType: gossh.UserCert,
		from: time.Now().Add(-30 * time.Second), to: time.Now().Add(2 * time.Minute),
		fingerprint: gossh.FingerprintSHA256(memberKey),
	}
}

// sign returns an SSH auth method presenting the certificate, signed by ca.
func (c bastionCert) sign(t *testing.T, ca gossh.Signer) gossh.AuthMethod {
	t.Helper()
	key := newSigner(t)
	cert := &gossh.Certificate{
		Key: key.PublicKey(), CertType: c.certType, KeyId: c.principal,
		ValidAfter: uint64(c.from.Unix()), ValidBefore: uint64(c.to.Unix()),
		Permissions: gossh.Permissions{CriticalOptions: c.critical, Extensions: map[string]string{"permit-pty": ""}},
	}
	if c.principal != "" {
		cert.ValidPrincipals = []string{c.principal}
	}
	if c.fingerprint != "" {
		cert.Extensions[identity.CertFingerprintExt] = c.fingerprint
	}
	if err := cert.SignCert(rand.Reader, ca); err != nil {
		t.Fatal(err)
	}
	signer, err := gossh.NewCertSigner(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	return gossh.PublicKeys(signer)
}

func caLine(ca gossh.Signer) string {
	return strings.TrimSpace(string(gossh.MarshalAuthorizedKey(ca.PublicKey())))
}

// bastionConfig is forge-bbs behind the bastion: the CA to trust, and the
// proxy's API to ask whose key a fingerprint is.
func bastionConfig(proxy *fakeProxy, ca gossh.Signer) config {
	cfg := proxy.config()
	cfg.SSHCA = caLine(ca)
	return cfg
}

// Behind the bastion the member is whoever owns the key the certificate
// names by fingerprint, and that is asked of forge-proxy as it always was.
func TestBastionCertificateSignsTheMemberIn(t *testing.T) {
	proxy, ca, alice := newFakeProxy(t), newSigner(t), newSigner(t)
	proxy.link(alice.PublicKey(), 42, "Alice", "admin")
	addr, st := startServer(t, bastionConfig(proxy, ca))

	client, err := dial(t, addr, "alice@example.com", memberCert("alice@example.com", alice.PublicKey()).sign(t, ca))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	term := openTerminal(t, client)
	term.expect("Signed in as Alice (alice@example.com)")
	if !proxy.wasAsked(alice.PublicKey()) {
		t.Error("forge-proxy was not asked about the member's own key")
	}

	members, err := st.Members(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(members) != 1 || members[0].ForgeUserID != 42 || !members[0].IsAdmin() {
		t.Fatalf("members = %+v, want forge user 42 with the admin role", members)
	}
}

// Nothing gets in without a certificate the CA signed for that user. That
// includes the member's own key, which is what used to get them in.
func TestBastionRefusesEverythingElse(t *testing.T) {
	proxy, ca, otherCA, alice := newFakeProxy(t), newSigner(t), newSigner(t), newSigner(t)
	proxy.link(alice.PublicKey(), 42, "Alice")
	addr, st := startServer(t, bastionConfig(proxy, ca))
	good := func() bastionCert { return memberCert("alice@example.com", alice.PublicKey()) }

	expired := good()
	expired.from, expired.to = time.Now().Add(-10*time.Minute), time.Now().Add(-5*time.Minute)
	notYet := good()
	notYet.from, notYet.to = time.Now().Add(5*time.Minute), time.Now().Add(10*time.Minute)
	host := good()
	host.certType = gossh.HostCert
	anyone := good()
	anyone.principal = ""
	restricted := good()
	restricted.critical = map[string]string{"unknown-option@example.com": "x"}

	cases := []struct {
		name string
		user string
		auth gossh.AuthMethod
	}{
		{"the member's own linked key", "alice@example.com", gossh.PublicKeys(alice)},
		{"the CA key itself, as a plain key", "alice@example.com", gossh.PublicKeys(ca)},
		{"a certificate from another CA", "alice@example.com", good().sign(t, otherCA)},
		{"a certificate for someone else", "bob@example.com", good().sign(t, ca)},
		{"an expired certificate", "alice@example.com", expired.sign(t, ca)},
		{"a certificate not valid yet", "alice@example.com", notYet.sign(t, ca)},
		{"a host certificate", "alice@example.com", host.sign(t, ca)},
		{"a certificate for any user", "alice@example.com", anyone.sign(t, ca)},
		{"a certificate with an unknown critical option", "alice@example.com", restricted.sign(t, ca)},
		{"a password", "alice@example.com", gossh.Password("hunter2")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client, err := dial(t, addr, c.user, c.auth)
			if err == nil {
				client.Close()
				t.Fatal("connected, want the handshake refused")
			}
		})
	}
	// Many refusals from one address ban nobody: that address is the proxy.
	client, err := dial(t, addr, "alice@example.com", good().sign(t, ca))
	if err != nil {
		t.Fatalf("after the refusals the bastion itself is locked out: %v", err)
	}
	client.Close()
	if members, _ := st.Members(t.Context(), ""); len(members) != 0 {
		t.Errorf("members = %d, want none made by a refused connection", len(members))
	}
}

// A certificate that does not say whose key it stands for, or names a key
// forge-proxy does not know, must not become a member.
func TestBastionCertificateWithoutAKnownKeyIsNotAMember(t *testing.T) {
	proxy, ca, alice, stranger := newFakeProxy(t), newSigner(t), newSigner(t), newSigner(t)
	proxy.link(alice.PublicKey(), 42, "Alice")
	addr, st := startServer(t, bastionConfig(proxy, ca))
	for name, fp := range map[string]string{
		"no extension":      "",
		"not a fingerprint": "alice",
		"an MD5 one":        "MD5:aa:bb:cc",
		"an unknown key":    gossh.FingerprintSHA256(stranger.PublicKey()),
	} {
		t.Run(name, func(t *testing.T) {
			cert := memberCert("alice@example.com", alice.PublicKey())
			cert.fingerprint = fp
			client, err := dial(t, addr, "alice@example.com", cert.sign(t, ca))
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			term := openTerminal(t, client)
			term.expect("sign-in is unavailable right now")
		})
	}
	if members, _ := st.Members(t.Context(), ""); len(members) != 0 {
		t.Errorf("members = %d, want none", len(members))
	}
}

// When forge-bbs stops, each session ends with exit status 75, which is
// what tells the bastion to bring the member back. Leaving on purpose ends
// with 0, which tells it they are done.
func TestBastionSessionsEndWith75OnRestartAnd0OnQuit(t *testing.T) {
	proxy, ca, alice := newFakeProxy(t), newSigner(t), newSigner(t)
	proxy.link(alice.PublicKey(), 42, "Alice")
	cfg := bastionConfig(proxy, ca)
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

	// open starts a session and returns a way to send keys and a channel
	// with its exit status.
	open := func() (send func(string), status <-chan int) {
		t.Helper()
		client, err := dial(t, ln.Addr().String(), "alice@example.com", memberCert("alice@example.com", alice.PublicKey()).sign(t, ca))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { client.Close() })
		sess, err := client.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		if err := sess.RequestPty("xterm-256color", 34, 120, gossh.TerminalModes{}); err != nil {
			t.Fatal(err)
		}
		in, _ := sess.StdinPipe()
		out, _ := sess.StdoutPipe()
		if err := sess.Shell(); err != nil {
			t.Fatal(err)
		}
		// Wait for the first screen, so the program is running.
		seen := make(chan struct{})
		go func() {
			var all strings.Builder
			buf := make([]byte, 32*1024)
			for {
				n, err := out.Read(buf)
				all.Write(buf[:n])
				if strings.Contains(squash(all.String()), squash("Signed in as Alice")) {
					select {
					case <-seen:
					default:
						close(seen)
					}
				}
				if err != nil {
					return
				}
			}
		}()
		select {
		case <-seen:
		case <-time.After(10 * time.Second):
			t.Fatal("the first screen never appeared")
		}
		done := make(chan int, 1)
		go func() {
			err := sess.Wait()
			var exit *gossh.ExitError
			switch {
			case err == nil:
				done <- 0
			case errors.As(err, &exit):
				done <- exit.ExitStatus()
			default:
				done <- -1 // the connection dropped with no exit status
			}
		}()
		return func(keys string) { io.WriteString(in, keys) }, done
	}
	wait := func(status <-chan int) int {
		t.Helper()
		select {
		case code := <-status:
			return code
		case <-time.After(10 * time.Second):
			t.Fatal("the session did not end")
			return 0
		}
	}

	// esc leaves the welcome form, q quits.
	send, status := open()
	send("\x1b")
	time.Sleep(200 * time.Millisecond)
	send("q")
	if code := wait(status); code != 0 {
		t.Errorf("quitting ended with status %d, want 0", code)
	}

	_, status = open()
	srv.restart()
	if code := wait(status); code != restartStatus {
		t.Errorf("a restart ended the session with status %d, want %d", code, restartStatus)
	}
}

func TestBastionConfig(t *testing.T) {
	ca := newSigner(t)
	clear := func() {
		for _, k := range []string{
			"FORGE_BBS_DEV", "FORGE_BBS_PROXY_URL", "FORGE_BBS_PROXY_TOKEN", "FORGE_BBS_PROXY_HOST",
			"FORGE_BBS_SSH_CA", "FORGE_BBS_PROXY_PROTOCOL", "FORGE_BBS_WEB_ADDR", "FORGE_BBS_PROXY_SECRET",
		} {
			t.Setenv(k, "")
		}
	}
	clear()
	t.Setenv("FORGE_BBS_SSH_CA", caLine(ca)+" forge-proxy-ca")
	if _, err := loadConfig(); err == nil {
		t.Error("the CA without the proxy's API should not start: there would be nobody to ask whose key it is")
	}
	t.Setenv("FORGE_BBS_PROXY_URL", "http://forge-proxy:8080")
	t.Setenv("FORGE_BBS_PROXY_TOKEN", proxyToken)
	if _, err := loadConfig(); err != nil {
		t.Errorf("the CA with the proxy's API: %v", err)
	}
	// Two keys, for rotating the CA.
	t.Setenv("FORGE_BBS_SSH_CA", caLine(ca)+","+caLine(newSigner(t)))
	if _, err := loadConfig(); err != nil {
		t.Errorf("two CA keys: %v", err)
	}
	t.Setenv("FORGE_BBS_PROXY_PROTOCOL", "1")
	if _, err := loadConfig(); err == nil {
		t.Error("the PROXY protocol behind the bastion should not start")
	}
	clear()
	t.Setenv("FORGE_BBS_PROXY_URL", "http://forge-proxy:8080")
	t.Setenv("FORGE_BBS_PROXY_TOKEN", proxyToken)
	t.Setenv("FORGE_BBS_SSH_CA", "not a key")
	if _, err := loadConfig(); err == nil {
		t.Error("a CA that is not a public key should not start")
	}
	clear()
	t.Setenv("FORGE_BBS_DEV", "1")
	t.Setenv("FORGE_BBS_SSH_CA", caLine(ca))
	if _, err := loadConfig(); err == nil {
		t.Error("dev mode with a CA should not start")
	}
}
