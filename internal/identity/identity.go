// Package identity answers "who is this SSH key?" by asking forge-proxy.
//
// forge-bbs terminates SSH itself, so it knows which public key a client
// proved possession of but not which Forge member that is. forge-proxy keeps
// the key-to-member table. This package is the client for the proxy's SSH
// service API:
//
//	GET  /internal/ssh/identity?fingerprint=SHA256:…   who owns this key?
//	POST /internal/ssh/enroll   {"public_key": "…"}     start linking this key
//
// Only ever pass these functions a key taken from an authenticated session
// (ssh.Session.PublicKey). A key a client merely offered proves nothing.
package identity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"github.com/forgeutah/forge-bbs/internal/store"
)

// ErrUnknownKey means forge-proxy has no member for the key. The caller
// should start enrollment.
var ErrUnknownKey = errors.New("identity: key is not linked to a Forge account")

// ErrAlreadyLinked is returned by Enroll when the key got linked between the
// caller's lookup and its enroll call. Look the identity up again.
var ErrAlreadyLinked = errors.New("identity: key is already linked")

// MinTokenLen is the shortest service token accepted, matching forge-proxy.
const MinTokenLen = 32

// Client talks to forge-proxy's SSH service API.
type Client struct {
	base  *url.URL
	host  string
	token string
	http  *http.Client
}

// NewClient builds a client. baseURL is how to reach the proxy, for example
// http://forge-proxy:8080 over the tailnet. hostHeader, when set, is sent as
// the Host header so the proxy routes the request to its auth host; leave it
// empty when baseURL already names the auth host. token is this service's
// entry in the proxy's SSH_SERVICE_TOKENS.
func NewClient(baseURL, hostHeader, token string) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("identity: proxy URL %q must be an http or https URL", baseURL)
	}
	if len(token) < MinTokenLen {
		return nil, fmt.Errorf("identity: service token must be at least %d characters", MinTokenLen)
	}
	return &Client{
		base:  u,
		host:  hostHeader,
		token: token,
		http: &http.Client{
			Timeout: 5 * time.Second,
			// The API never redirects. Following one could carry the
			// bearer token somewhere it does not belong.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body any, out any) (int, error) {
	u := *c.base
	u.Path = path
	u.RawQuery = query.Encode()
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		return 0, err
	}
	if c.host != "" {
		req.Host = c.host
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, fmt.Errorf("identity: forge-proxy unreachable: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return resp.StatusCode, fmt.Errorf("identity: read response: %w", err)
	}
	if resp.StatusCode/100 == 2 && out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, fmt.Errorf("identity: forge-proxy sent something that is not JSON (is the Host header right?): %w", err)
		}
	}
	return resp.StatusCode, nil
}

// Lookup returns the Forge member the key is linked to, or ErrUnknownKey.
func (c *Client) Lookup(ctx context.Context, key gossh.PublicKey) (store.Identity, error) {
	return c.LookupFingerprint(ctx, gossh.FingerprintSHA256(key))
}

// LookupFingerprint is Lookup for a key known only by its SHA256
// fingerprint. Behind forge-proxy's bastion that is all there is: the
// fingerprint comes from the bastion's certificate (see Fingerprint), which
// is as trustworthy as a key the connection proved it holds only because
// the proxy's CA signed it.
func (c *Client) LookupFingerprint(ctx context.Context, fingerprint string) (store.Identity, error) {
	var body struct {
		UserID      int64    `json:"user_id"`
		Email       string   `json:"email"`
		Name        string   `json:"name"`
		AvatarURL   string   `json:"avatar_url"`
		SlackUserID string   `json:"slack_user_id"`
		Roles       []string `json:"roles"`
	}
	status, err := c.do(ctx, http.MethodGet, "/internal/ssh/identity", url.Values{"fingerprint": {fingerprint}}, nil, &body)
	if err != nil {
		return store.Identity{}, err
	}
	switch {
	case status == http.StatusNotFound:
		return store.Identity{}, ErrUnknownKey
	case status == http.StatusUnauthorized:
		return store.Identity{}, errors.New("identity: forge-proxy rejected the service token")
	case status != http.StatusOK:
		return store.Identity{}, fmt.Errorf("identity: forge-proxy answered %d", status)
	case body.UserID <= 0:
		return store.Identity{}, errors.New("identity: forge-proxy answered without a user id")
	}
	return store.Identity{
		ForgeUserID: body.UserID,
		Email:       body.Email,
		Name:        body.Name,
		AvatarURL:   body.AvatarURL,
		SlackUserID: body.SlackUserID,
		Roles:       body.Roles,
	}, nil
}

// Enrollment is a one-time link that ties a key to whoever signs in at it.
type Enrollment struct {
	URL       string
	ExpiresAt time.Time
}

// Enroll asks forge-proxy for a link that will bind key to a Forge account.
func (c *Client) Enroll(ctx context.Context, key gossh.PublicKey) (Enrollment, error) {
	var body struct {
		Fingerprint string `json:"fingerprint"`
		EnrollURL   string `json:"enroll_url"`
		ExpiresIn   int    `json:"expires_in"`
	}
	req := map[string]string{"public_key": strings.TrimSpace(string(gossh.MarshalAuthorizedKey(key)))}
	status, err := c.do(ctx, http.MethodPost, "/internal/ssh/enroll", nil, req, &body)
	if err != nil {
		return Enrollment{}, err
	}
	switch {
	case status == http.StatusConflict:
		return Enrollment{}, ErrAlreadyLinked
	case status == http.StatusUnauthorized:
		return Enrollment{}, errors.New("identity: forge-proxy rejected the service token")
	case status != http.StatusCreated:
		return Enrollment{}, fmt.Errorf("identity: forge-proxy answered %d", status)
	}
	// The link is shown to a person, so check it is what we asked for.
	link, err := url.Parse(body.EnrollURL)
	if err != nil || link.Scheme != "https" || link.Host == "" {
		return Enrollment{}, fmt.Errorf("identity: forge-proxy returned an unusable link %q", body.EnrollURL)
	}
	if body.Fingerprint != gossh.FingerprintSHA256(key) {
		return Enrollment{}, errors.New("identity: forge-proxy started enrollment for a different key")
	}
	if body.ExpiresIn <= 0 {
		body.ExpiresIn = 600
	}
	return Enrollment{URL: body.EnrollURL, ExpiresAt: time.Now().Add(time.Duration(body.ExpiresIn) * time.Second)}, nil
}

// Dev builds a stand-in identity from the SSH username, for running locally
// without forge-proxy. Never use it on a reachable address: it trusts
// whatever name the client sends.
func Dev(sshUser string) store.Identity {
	name := strings.TrimSpace(sshUser)
	if name == "" {
		name = "dev"
	}
	h := fnv.New32a()
	h.Write([]byte(name))
	return store.Identity{
		ForgeUserID: 1_000_000_000 + int64(h.Sum32()),
		Email:       name + "@dev.local",
		Name:        name,
	}
}
