package web

import (
	"context"
	"crypto/subtle"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/log/v2"

	"github.com/forgeutah/forge-bbs/internal/identity"
	"github.com/forgeutah/forge-bbs/internal/store"
)

// Header names of forge-proxy's upstream contract, version 1.
const (
	headerSecret      = "X-Forge-Proxy-Secret"
	headerVersion     = "X-Forge-Contract-Version"
	headerUserID      = "X-Forge-User-Id"
	headerEmail       = "X-Forge-Email"
	headerName        = "X-Forge-Name"
	headerAvatar      = "X-Forge-Avatar"
	headerRoles       = "X-Forge-Roles"
	headerSlackUserID = "X-Forge-Slack-User-Id"
	headerSlackTeamID = "X-Forge-Slack-Team-Id"

	contractVersion = "1"
	maxNameRunes    = 120
)

// MinSecretLen is the shortest proxy secret accepted.
const MinSecretLen = 32

// devCookie names who a dev-mode browser is signed in as.
const devCookie = "bbs_dev_as"

type memberKey struct{}

// me returns the signed-in member. Every handler behind signedIn has one.
func me(r *http.Request) *store.Member {
	m, _ := r.Context().Value(memberKey{}).(*store.Member)
	return m
}

// seenMember remembers what was last written for a forge user, so that a
// page with a dozen requests behind it does not write the member row a
// dozen times.
type seenMember struct {
	memberID int64
	id       string // the identity as one string, to notice a change
	at       time.Time
}

// refreshEvery is how often last_seen_at is written for an active member.
const refreshEvery = time.Minute

// signedIn admits a request only when it carries forge-proxy's contract, and
// puts the member in its context. Anything else gets a bare 401 and the
// wrapped handler never runs, so no page can leak.
func (s *Server) signedIn(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var id store.Identity
		if s.cfg.Dev {
			name := "dev"
			if c, err := r.Cookie(devCookie); err == nil {
				if v, err := url.PathUnescape(c.Value); err == nil && v != "" {
					name = v
				}
			}
			id = identity.Dev(name)
		} else {
			var reason string
			if id, reason = s.fromProxy(r); reason != "" {
				log.Warn("web: proxy contract rejected", "reason", reason, "path", r.URL.Path)
				unauthorized(w)
				return
			}
		}
		m, err := s.member(r.Context(), id)
		if err != nil {
			log.Error("web: load member", "error", err, "forge_user_id", id.ForgeUserID)
			http.Error(w, "Something went wrong on our side. Try again in a moment.", http.StatusInternalServerError)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), memberKey{}, m)))
	})
}

// fromProxy reads the identity forge-proxy vouches for. reason is why the
// request fails the contract, for the log only, or "" when it passes.
func (s *Server) fromProxy(r *http.Request) (id store.Identity, reason string) {
	if !secretAccepted(s.cfg.ProxySecrets, r.Header.Get(headerSecret)) {
		return id, "bad secret"
	}
	if v := r.Header.Get(headerVersion); v != "" && v != contractVersion {
		return id, "unsupported contract version"
	}
	// The workspace check is for members who signed in with Slack. One who
	// signed in to forge-proxy with LinkKeys alone has no Slack identity:
	// the proxy sends both Slack headers empty for them, and there is no
	// workspace to check. Either header present makes it a Slack member,
	// and then the team must be the configured one.
	team, slackUser := r.Header.Get(headerSlackTeamID), r.Header.Get(headerSlackUserID)
	if s.cfg.SlackTeamID != "" && (team != "" || slackUser != "") && team != s.cfg.SlackTeamID {
		return id, "wrong team"
	}
	userID, err := strconv.ParseInt(r.Header.Get(headerUserID), 10, 64)
	if err != nil || userID <= 0 {
		return id, "bad user id"
	}
	id = store.Identity{
		ForgeUserID: userID,
		Email:       cleanHeader(r.Header.Get(headerEmail), 254),
		Name:        decodeName(r.Header.Get(headerName)),
		AvatarURL:   safeAvatar(r.Header.Get(headerAvatar)),
		SlackUserID: cleanHeader(r.Header.Get(headerSlackUserID), 64),
	}
	for _, role := range strings.Split(r.Header.Get(headerRoles), ",") {
		if role = strings.TrimSpace(role); role != "" {
			id.Roles = append(id.Roles, role)
		}
	}
	return id, ""
}

// member returns the member row for an identity, writing it when the
// identity changed or the row has not been touched for a minute. The row is
// always read fresh: the handle can change from an SSH session.
func (s *Server) member(ctx context.Context, id store.Identity) (*store.Member, error) {
	key := strings.Join([]string{id.Email, id.Name, id.AvatarURL, id.SlackUserID, strings.Join(id.Roles, ",")}, "\x00")
	now := s.now()
	s.mu.Lock()
	last, ok := s.seen[id.ForgeUserID]
	s.mu.Unlock()
	if ok && last.id == key && now.Sub(last.at) < refreshEvery {
		if m, err := s.st.Member(ctx, last.memberID); err == nil {
			return m, nil
		}
		// The row is gone or unreadable: fall through and write it again.
	}
	m, err := s.st.UpsertMember(ctx, id)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.seen[id.ForgeUserID] = seenMember{memberID: m.ID, id: key, at: now}
	s.mu.Unlock()
	return m, nil
}

// secretAccepted compares got against every accepted secret in constant
// time, without stopping at the first match.
func secretAccepted(accepted []string, got string) bool {
	ok := 0
	for _, want := range accepted {
		if want == "" {
			continue
		}
		ok |= subtle.ConstantTimeCompare([]byte(want), []byte(got))
	}
	return ok == 1
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	w.Write([]byte("unauthorized\n"))
}

// cleanHeader trims a header value, drops control characters and caps it.
func cleanHeader(raw string, maxRunes int) string {
	v := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(raw))
	if utf8.RuneCountInString(v) > maxRunes {
		v = string([]rune(v)[:maxRunes])
	}
	return v
}

// decodeName reads X-Forge-Name. forge-proxy sends ASCII names verbatim and
// anything else in the RFC 8187 form UTF-8'<lang>'<percent-encoded>. A value
// that claims the extended form but does not decode is kept as is.
func decodeName(raw string) string {
	name := strings.TrimSpace(raw)
	if len(name) > 6 && strings.EqualFold(name[:6], "utf-8'") {
		if _, encoded, ok := strings.Cut(name[6:], "'"); ok {
			if decoded, err := url.PathUnescape(encoded); err == nil && utf8.ValidString(decoded) {
				name = decoded
			}
		}
	}
	return cleanHeader(name, maxNameRunes)
}

// safeAvatar keeps an avatar only when it is an absolute https URL.
func safeAvatar(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return ""
	}
	return raw
}

// devAs signs a dev-mode browser in as whoever the path names.
func (s *Server) devAs(w http.ResponseWriter, r *http.Request) {
	name := cleanHeader(r.PathValue("name"), 40)
	http.SetCookie(w, &http.Cookie{Name: devCookie, Value: url.PathEscape(name), Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
