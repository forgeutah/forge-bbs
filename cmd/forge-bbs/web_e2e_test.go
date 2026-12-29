package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	gossh "golang.org/x/crypto/ssh"

	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/store"
)

const webSecret = "web-proxy-secret-web-proxy-secret-0123"

// asProxy sends a request the way forge-proxy would for a signed-in member.
func asProxy(t *testing.T, base, method, path string, userID, name string, form url.Values) *http.Response {
	t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, base+path, body)
	if err != nil {
		t.Fatal(err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("X-Forge-Proxy-Secret", webSecret)
	req.Header.Set("X-Forge-User-Id", userID)
	req.Header.Set("X-Forge-Name", name)
	req.Header.Set("X-Forge-Email", strings.ToLower(name)+"@example.com")
	req.Header.Set("X-Forge-Slack-User-Id", "U"+userID)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

// One binary, one store, one hub: what a member does in a browser shows up
// in another member's terminal at once, and the member is the same person
// whichever door they came in by.
func TestWebAndSSHShareMembersAndLiveChat(t *testing.T) {
	proxy := newFakeProxy(t)
	cfg := proxy.config()
	cfg.DataDir = t.TempDir()
	cfg.ProxySecrets = []string{webSecret}
	st, err := store.Open(filepath.Join(cfg.DataDir, "bbs.db"))
	if err != nil {
		t.Fatal(err)
	}
	h := hub.New()
	srv, err := newServer(cfg, st, h, nil)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	site, err := newWeb(cfg, st, h, nil)
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(site.Handler)
	t.Cleanup(func() { web.Close(); srv.Close(); st.Close() })

	// Alice comes in over SSH and sits in chat.
	alice := newSigner(t)
	proxy.link(alice.PublicKey(), 42, "Alice")
	ac, err := dial(t, ln.Addr().String(), "alice", gossh.PublicKeys(alice))
	if err != nil {
		t.Fatal(err)
	}
	defer ac.Close()
	at := openTerminal(t, ac)
	at.expect("Signed in as Alice")
	at.send("\x1b")
	at.expect("BOARDS")
	at.send("2")
	at.expect("HERE NOW")

	// Bob says something from a browser. Alice sees it without a key press.
	at.seen.Reset()
	if res := asProxy(t, web.URL, http.MethodPost, "/chat/lobby", "43", "Bob", url.Values{"body": {"hello from the web"}}); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("web chat post = %d", res.StatusCode)
	}
	at.expect("@bob hello from the web")

	// Alice in a browser is the Alice of the terminal: one member row.
	res := asProxy(t, web.URL, http.MethodGet, "/boards", "42", "Alice", nil)
	page, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(page), `href="/u/alice">@alice</a>`) {
		t.Fatalf("alice on the web = %d, and the page does not greet @alice", res.StatusCode)
	}
	members, err := st.Members(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(members) != 2 {
		t.Errorf("members = %d, want alice and bob only", len(members))
	}

	// Without the proxy's secret the web door stays shut.
	bare, err := http.Get(web.URL + "/boards")
	if err != nil {
		t.Fatal(err)
	}
	bare.Body.Close()
	if bare.StatusCode != http.StatusUnauthorized {
		t.Errorf("no proxy headers = %d, want 401", bare.StatusCode)
	}
}

func TestWebConfig(t *testing.T) {
	clear := func() {
		for _, k := range []string{
			"FORGE_BBS_DEV", "FORGE_BBS_PROXY_URL", "FORGE_BBS_PROXY_TOKEN", "FORGE_BBS_PROXY_HOST",
			"FORGE_BBS_WEB_ADDR", "FORGE_BBS_PROXY_SECRET", "FORGE_BBS_AUTH_URL",
		} {
			t.Setenv(k, "")
		}
	}

	clear()
	t.Setenv("FORGE_BBS_DEV", "1")
	c, err := loadConfig()
	if err != nil || c.WebAddr != devWebAddr || !c.webOn() {
		t.Errorf("dev mode: web addr %q, err %v; want it on at %s", c.WebAddr, err, devWebAddr)
	}
	t.Setenv("FORGE_BBS_PROXY_SECRET", webSecret)
	if _, err := loadConfig(); err == nil {
		t.Error("dev mode with a proxy secret should not start: it has no sign-in")
	}

	clear()
	t.Setenv("FORGE_BBS_PROXY_URL", "https://auth.forgeut.dev")
	t.Setenv("FORGE_BBS_PROXY_TOKEN", proxyToken)
	c, err = loadConfig()
	if err != nil || c.webOn() {
		t.Errorf("SSH only: web on %v, err %v; want it off and no error", c.webOn(), err)
	}
	if c.AuthURL != "https://auth.forgeut.dev" {
		t.Errorf("auth URL = %q, want the proxy's own address", c.AuthURL)
	}
	t.Setenv("FORGE_BBS_WEB_ADDR", ":8080")
	if _, err := loadConfig(); err == nil {
		t.Error("the web front end without a proxy secret should not start")
	}
	t.Setenv("FORGE_BBS_PROXY_SECRET", "too-short")
	if _, err := loadConfig(); err == nil {
		t.Error("a short proxy secret should not start")
	}
	t.Setenv("FORGE_BBS_PROXY_SECRET", webSecret+" , "+strings.Repeat("b", 40))
	c, err = loadConfig()
	if err != nil || len(c.ProxySecrets) != 2 || !c.webOn() {
		t.Errorf("web on: secrets %d, on %v, err %v", len(c.ProxySecrets), c.webOn(), err)
	}
	t.Setenv("FORGE_BBS_WEB_ADDR", "")
	if _, err := loadConfig(); err == nil {
		t.Error("a proxy secret with nowhere to listen should not start")
	}
}
