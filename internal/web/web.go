// Package web is the browser front end of forge-bbs: the same boards, posts,
// chat and people as the terminal UI, over the same store and hub.
//
// It has no sign-in of its own. In production it sits behind forge-proxy,
// reachable only over the tailnet, and trusts the X-Forge-* headers the
// proxy adds once the shared secret checks out (see auth.go). A member on
// the web is the same member row as their SSH self: both are keyed on the
// forge-proxy user id.
package web

import (
	"embed"
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"charm.land/log/v2"

	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/preview"
	"github.com/forgeutah/forge-bbs/internal/store"
)

//go:embed static
var staticFS embed.FS

// Config is what the web front end needs to know about where it runs.
type Config struct {
	// Dev turns the proxy check off and takes the member from a cookie set
	// at /dev/as/<name>. Only ever for localhost.
	Dev bool
	// ProxySecrets are the accepted values of X-Forge-Proxy-Secret. More
	// than one lets the secret be rotated without downtime.
	ProxySecrets []string
	// SlackTeamID, when set, must match X-Forge-Slack-Team-Id for a member
	// who signed in with Slack. A member with no Slack identity (signed in
	// to forge-proxy with LinkKeys alone) is not checked against it.
	SlackTeamID string
	// PublicURL is the address members type, such as
	// https://board.forgeut.dev. forge-proxy rewrites the Host header, so
	// this is how a form post from that origin is known to be our own.
	PublicURL string
	// AuthURL is forge-proxy's portal, where signing out happens.
	AuthURL string
	// SSHHost is shown as the "ssh …" hint in the footer.
	SSHHost string
	// Previews finds what is behind the links in posts. Nil leaves links
	// as plain links.
	Previews *preview.Service
}

// Server is the web front end. Create one with New.
type Server struct {
	cfg Config
	st  *store.Store
	hub *hub.Hub
	now func() time.Time

	tmpl pages

	mu      sync.Mutex
	seen    map[int64]seenMember // forge user id -> last identity written
	present map[int64]*presence  // member id -> their open browser tabs
}

// New builds the web front end over the store and hub the SSH side uses.
func New(cfg Config, st *store.Store, h *hub.Hub) (*Server, error) {
	if !cfg.Dev && len(cfg.ProxySecrets) == 0 {
		return nil, errors.New("web: a proxy secret is required outside dev mode")
	}
	for _, s := range cfg.ProxySecrets {
		if len(s) < MinSecretLen {
			return nil, errors.New("web: proxy secrets must be at least 32 characters")
		}
	}
	if cfg.PublicURL != "" {
		u, err := url.Parse(cfg.PublicURL)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
			return nil, errors.New("web: the public URL must look like https://board.example.com")
		}
		cfg.PublicURL = u.Scheme + "://" + u.Host
	}
	tmpl, err := loadPages()
	if err != nil {
		return nil, err
	}
	return &Server{
		cfg: cfg, st: st, hub: h, now: time.Now, tmpl: tmpl,
		seen:    make(map[int64]seenMember),
		present: make(map[int64]*presence),
	}, nil
}

// maxForm bounds a posted form. Posts are text; nothing is uploaded.
const maxForm = 256 << 10

// Handler returns the routes, wrapped in the checks every request gets.
func (s *Server) Handler() http.Handler {
	member := http.NewServeMux()
	member.HandleFunc("GET /{$}", s.feed)
	member.HandleFunc("GET /notifications", s.notifications)
	member.HandleFunc("GET /boards", s.boards)
	member.HandleFunc("GET /b/{slug}", s.board)
	member.HandleFunc("GET /b/{slug}/new", s.newPost)
	member.HandleFunc("POST /b/{slug}/new", s.createPost)
	member.HandleFunc("POST /b/{slug}/join", s.join)
	member.HandleFunc("POST /read", s.markRead)
	member.HandleFunc("GET /t/{id}", s.thread)
	member.HandleFunc("POST /t/{id}/reply", s.reply)
	member.HandleFunc("POST /t/{id}/helpful", s.helpful)
	member.HandleFunc("GET /t/{id}/delete", s.askDelete)
	member.HandleFunc("POST /t/{id}/delete", s.delete)
	member.HandleFunc("POST /u/{handle}/moderator", s.setModerator)
	member.HandleFunc("GET /chat", s.chat)
	member.HandleFunc("GET /chat/{room}", s.chat)
	member.HandleFunc("POST /chat/{room}", s.say)
	member.HandleFunc("GET /people", s.people)
	member.HandleFunc("GET /u/{handle}", s.person)
	member.HandleFunc("GET /profile", s.profile)
	member.HandleFunc("POST /profile", s.saveProfile)
	member.HandleFunc("GET /welcome", s.profile)
	member.HandleFunc("POST /welcome/skip", s.skipWelcome)
	member.HandleFunc("GET /handles", s.handles)
	member.HandleFunc("GET /events", s.events)
	member.HandleFunc("GET /media/{name}", s.media)
	s.apiRoutes(member)
	member.HandleFunc("/", s.notFound)

	static, _ := fs.Sub(staticFS, "static")
	files := http.FileServerFS(static)

	root := http.NewServeMux()
	root.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("ok\n"))
	})
	if s.cfg.Dev {
		root.HandleFunc("GET /dev/as/{name}", s.devAs)
	}
	// Static files sit behind sign-in too: nothing but /healthz answers a
	// request that did not come through the proxy.
	root.Handle("GET /static/", s.signedIn(http.StripPrefix("/static/", cacheStatic(files))))
	root.Handle("/", s.signedIn(member))

	// A form post must come from our own pages. Browsers say so with
	// Sec-Fetch-Site; for the ones that do not, the Origin header has to be
	// the public address, because forge-proxy rewrites Host.
	cross := http.NewCrossOriginProtection()
	if s.cfg.PublicURL != "" {
		if err := cross.AddTrustedOrigin(s.cfg.PublicURL); err != nil {
			log.Error("web: public URL is not usable as an origin", "error", err)
		}
	}
	return secure(cross.Handler(limitBody(root)))
}

func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, maxForm)
		}
		next.ServeHTTP(w, r)
	})
}

// secure sets the headers every response carries. Pages are per member and
// must never be cached by anything in between; scripts and styles come only
// from this server.
func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// media serves a picture kept for a link preview. Like everything else it
// is for members only. The bytes were written by this server (see
// preview.Service), and a name is the hash of its bytes, so a picture never
// changes and a browser may keep it.
func (s *Server) media(w http.ResponseWriter, r *http.Request) {
	path, mediaType, ok := s.cfg.Previews.Path(r.PathValue("name"))
	if !ok {
		s.notFound(w, r)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		s.notFound(w, r)
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", mediaType)
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	http.ServeContent(w, r, "", time.Time{}, f)
}

func cacheStatic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Private: the files are the same for everyone, but they are only
		// served to members.
		w.Header().Set("Cache-Control", "private, max-age=300")
		next.ServeHTTP(w, r)
	})
}

// flash is a one-line message shown on the next page, carried in a cookie
// across the redirect that follows a form post.
const flashCookie = "bbs_flash"

func setFlash(w http.ResponseWriter, kind, msg string) {
	http.SetCookie(w, &http.Cookie{Name: flashCookie, Value: url.QueryEscape(kind + ":" + msg), Path: "/", MaxAge: 30, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

func takeFlash(w http.ResponseWriter, r *http.Request) (kind, msg string) {
	c, err := r.Cookie(flashCookie)
	if err != nil {
		return "", ""
	}
	http.SetCookie(w, &http.Cookie{Name: flashCookie, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	v, err := url.QueryUnescape(c.Value)
	if err != nil {
		return "", ""
	}
	kind, msg, _ = strings.Cut(v, ":")
	if kind != "ok" && kind != "err" {
		return "", ""
	}
	return kind, msg
}
