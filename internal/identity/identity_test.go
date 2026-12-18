package identity

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

const token = "test-service-token-0123456789abcdef0123456789"

func newKey(t *testing.T) gossh.PublicKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k, err := gossh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestLookupSendsTokenHostAndFingerprint(t *testing.T) {
	key := newKey(t)
	var gotAuth, gotHost, gotFP string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotHost, gotFP = r.Header.Get("Authorization"), r.Host, r.URL.Query().Get("fingerprint")
		if r.Method != http.MethodGet || r.URL.Path != "/internal/ssh/identity" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		json.NewEncoder(w).Encode(map[string]any{"user_id": 42, "email": "alice@example.com", "name": "Alice",
			"avatar_url": "https://a/b.png", "slack_user_id": "U1", "roles": []string{"admin"}})
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL+"/", "auth.forgeut.dev", token)
	if err != nil {
		t.Fatal(err)
	}
	id, err := c.Lookup(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer "+token || gotHost != "auth.forgeut.dev" || gotFP != gossh.FingerprintSHA256(key) {
		t.Errorf("request: auth=%q host=%q fp=%q", gotAuth, gotHost, gotFP)
	}
	if id.ForgeUserID != 42 || id.Email != "alice@example.com" || id.Name != "Alice" || id.SlackUserID != "U1" || len(id.Roles) != 1 {
		t.Errorf("identity = %+v", id)
	}
}

func TestLookupFailuresNeverLookLikeAMember(t *testing.T) {
	key := newKey(t)
	cases := []struct {
		name    string
		handler http.HandlerFunc
		want    error  // exact sentinel, if any
		mention string // otherwise the error must mention this
	}{
		{"unknown key", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, `{"error":"unknown_key"}`, 404) }, ErrUnknownKey, ""},
		{"bad token", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, `{"error":"unauthorized"}`, 401) }, nil, "service token"},
		{"proxy error", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "boom", 500) }, nil, "500"},
		{"html instead of json", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("<html>login</html>")) }, nil, "not JSON"},
		{"missing user id", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(`{"email":"a@example.com"}`)) }, nil, "user id"},
		{"redirect", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "https://evil.example/", 302) }, nil, "302"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(c.handler)
			defer srv.Close()
			client, _ := NewClient(srv.URL, "", token)
			id, err := client.Lookup(context.Background(), key)
			if err == nil {
				t.Fatalf("got identity %+v, want an error", id)
			}
			if c.want != nil && !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if c.mention != "" && !strings.Contains(err.Error(), c.mention) {
				t.Fatalf("err = %v, want it to mention %q", err, c.mention)
			}
			// Only a clean 404 may start enrollment.
			if c.want == nil && errors.Is(err, ErrUnknownKey) {
				t.Fatal("a failure was reported as an unknown key")
			}
		})
	}

	// Proxy down.
	client, _ := NewClient("http://127.0.0.1:1", "", token)
	if _, err := client.Lookup(context.Background(), key); err == nil || errors.Is(err, ErrUnknownKey) {
		t.Fatalf("unreachable proxy: err = %v", err)
	}
}

func TestEnroll(t *testing.T) {
	key := newKey(t)
	fp := gossh.FingerprintSHA256(key)
	var gotKey string
	reply := map[string]any{"fingerprint": fp, "enroll_url": "https://auth.forgeut.dev/ssh/enroll/tok", "expires_in": 600}
	status := http.StatusCreated
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			PublicKey string `json:"public_key"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		gotKey = req.PublicKey
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(reply)
	}))
	defer srv.Close()
	c, _ := NewClient(srv.URL, "", token)

	e, err := c.Enroll(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	if e.URL != "https://auth.forgeut.dev/ssh/enroll/tok" || time.Until(e.ExpiresAt) < 9*time.Minute {
		t.Errorf("enrollment = %+v", e)
	}
	sent, _, _, _, err := gossh.ParseAuthorizedKey([]byte(gotKey))
	if err != nil || string(sent.Marshal()) != string(key.Marshal()) {
		t.Errorf("sent key %q does not round-trip", gotKey)
	}

	// A link for some other key, or one that is not https, is refused.
	reply["fingerprint"] = gossh.FingerprintSHA256(newKey(t))
	if _, err := c.Enroll(context.Background(), key); err == nil {
		t.Error("accepted an enrollment for a different key")
	}
	reply["fingerprint"] = fp
	for _, bad := range []string{"http://auth.forgeut.dev/ssh/enroll/tok", "javascript:alert(1)", ""} {
		reply["enroll_url"] = bad
		if _, err := c.Enroll(context.Background(), key); err == nil {
			t.Errorf("accepted link %q", bad)
		}
	}

	status = http.StatusConflict
	if _, err := c.Enroll(context.Background(), key); !errors.Is(err, ErrAlreadyLinked) {
		t.Errorf("409: err = %v, want ErrAlreadyLinked", err)
	}
}

func TestNewClientValidates(t *testing.T) {
	for _, bad := range []string{"", "forge-proxy:8080", "ftp://forge-proxy", "http://"} {
		if _, err := NewClient(bad, "", token); err == nil {
			t.Errorf("URL %q accepted", bad)
		}
	}
	if _, err := NewClient("http://forge-proxy:8080", "", "short"); err == nil {
		t.Error("short token accepted")
	}
}

func TestDevIdentityIsStablePerName(t *testing.T) {
	a, b, c := Dev("clint"), Dev("clint"), Dev("jake")
	if a.ForgeUserID != b.ForgeUserID || a.ForgeUserID == c.ForgeUserID || a.Email != "clint@dev.local" {
		t.Fatalf("dev identities: %+v %+v %+v", a, b, c)
	}
}
