package web

import (
	"bytes"
	"embed"
	"fmt"
	"html"
	"html/template"
	"net/http"
	"regexp"
	"strings"
	"time"

	"charm.land/log/v2"

	"github.com/forgeutah/forge-bbs/internal/forum"
	"github.com/forgeutah/forge-bbs/internal/store"
)

//go:embed templates
var templateFS embed.FS

// pages maps a page's file name to its template, each parsed together with
// the layout.
type pages map[string]*template.Template

var pageFiles = []string{"list.html", "boards.html", "thread.html", "new.html", "chat.html", "people.html", "person.html", "profile.html", "message.html"}

func loadPages() (pages, error) {
	funcs := template.FuncMap{
		"ago":    func(t time.Time) string { return forum.Ago(t, time.Now()) },
		"stamp":  func(t time.Time) string { return t.UTC().Format(time.RFC3339) },
		"clock":  func(t time.Time) string { return t.UTC().Format("15:04") },
		"month":  func(t time.Time) string { return t.Format("Jan 2006") },
		"plural": forum.Plural,
		"openTo": forum.OpenTo,
		"dash": func(s string) string {
			if strings.TrimSpace(s) == "" {
				return "—"
			}
			return s
		},
		"sub": func(a, b int) int { return a - b },
		// said is a chat message: plain text, with its @handles linked.
		"said": func(body string) template.HTML { return template.HTML(mentions(body)) },
	}
	out := pages{}
	for _, name := range pageFiles {
		t, err := template.New("layout.html").Funcs(funcs).ParseFS(templateFS, "templates/layout.html", "templates/"+name)
		if err != nil {
			return nil, fmt.Errorf("web: template %s: %w", name, err)
		}
		out[name] = t
	}
	return out, nil
}

// page is what the layout needs on every page, plus the page's own data.
type page struct {
	Title string
	Tab   string // posts, chat or people
	Here  string // which row of the left column is this page
	Me    *store.Member

	Side       []*store.Board // the boards down the left
	FeedUnread int
	NoteUnread int
	Online     int

	// Rooms is the member's chat rooms and Room the one on screen, for the
	// script that counts chat they have not seen.
	Rooms string
	Room  string

	FlashKind string
	Flash     string
	SSHHost   string
	AuthURL   string
	Dev       bool

	Data any
}

// newPage loads what every page shows: the member's boards with their
// unread counts, how much is waiting in notifications, and who is here.
// here names the board on screen when it is one the member has not joined,
// so the left column can list it while they look.
func (s *Server) newPage(w http.ResponseWriter, r *http.Request, tab, here, title string) (*page, []*store.Board, error) {
	m := me(r)
	boards, err := s.st.Boards(r.Context(), m.ID)
	if err != nil {
		return nil, nil, err
	}
	notices, err := s.st.Notices(r.Context(), m)
	if err != nil {
		return nil, nil, err
	}
	_, unseen := forum.GroupNotices(notices)
	p := &page{
		Title: title, Tab: tab, Here: here, Me: m,
		NoteUnread: unseen,
		Online:     len(s.hub.Online()),
		SSHHost:    s.cfg.SSHHost,
		AuthURL:    s.cfg.AuthURL,
		Dev:        s.cfg.Dev,
	}
	rooms := []string{forum.LobbyRoom}
	for _, b := range boards {
		if b.Joined {
			p.FeedUnread += b.Unread
			rooms = append(rooms, forum.BoardRoom(b.Slug))
		}
		if b.Joined || here == "board:"+b.Slug {
			p.Side = append(p.Side, b)
		}
	}
	p.Rooms = strings.Join(rooms, " ")
	p.FlashKind, p.Flash = takeFlash(w, r)
	return p, boards, nil
}

// show writes a page.
func (s *Server) show(w http.ResponseWriter, status int, name string, p *page) {
	var buf bytes.Buffer
	if err := s.tmpl[name].Execute(&buf, p); err != nil {
		log.Error("web: render", "page", name, "error", err)
		http.Error(w, "Something went wrong on our side. Try again in a moment.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	w.Write(buf.Bytes())
}

// message is a page with one thing to say: not found, or something broke.
type message struct {
	Head string
	Body string
}

func (s *Server) say404(w http.ResponseWriter, r *http.Request, what string) {
	s.sayMessage(w, r, http.StatusNotFound, "Not here", what)
}

func (s *Server) sayMessage(w http.ResponseWriter, r *http.Request, status int, head, body string) {
	p, _, err := s.newPage(w, r, "", "", head)
	if err != nil {
		log.Error("web: load page", "error", err)
		http.Error(w, body, status)
		return
	}
	p.Data = message{Head: head, Body: body}
	s.show(w, status, "message.html", p)
}

// fail logs an error nobody expected and tells the member something broke.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	log.Error("web: request failed", "path", r.URL.Path, "error", err)
	s.sayMessage(w, r, http.StatusInternalServerError, "Something broke", "That is on our side. Try again in a moment.")
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	s.say404(w, r, "There is no page at that address.")
}

// ------------------------------------------------------------------ bodies

var (
	// A link runs to the next space or bracket; trailing punctuation is
	// given back to the sentence below.
	linkRe = regexp.MustCompile(`https?://[^\s<>"'` + "`" + `]+`)
	// An @handle: the @ must not sit inside a word, so an email address is
	// not a mention.
	mentionRe = regexp.MustCompile(`(^|[^A-Za-z0-9._@-])@([A-Za-z0-9][A-Za-z0-9._-]{0,19})`)
)

// renderBody turns a post into HTML the way the terminal draws it: plain
// text as written, ``` fences as code blocks. On top of that, links are
// clickable and @handles lead to the person. Everything is escaped; the
// only tags that come out are the ones written here.
func renderBody(body string) template.HTML {
	var out strings.Builder
	var text, code []string
	flushText := func() {
		if len(text) == 0 {
			return
		}
		out.WriteString(`<div class="prose">`)
		out.WriteString(inline(strings.Join(text, "\n")))
		out.WriteString("</div>")
		text = nil
	}
	inCode := false
	for _, raw := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(strings.TrimSpace(raw), "```") {
			if inCode {
				out.WriteString("<pre><code>" + html.EscapeString(strings.Join(code, "\n")) + "</code></pre>")
				code = nil
			} else {
				flushText()
			}
			inCode = !inCode
			continue
		}
		if inCode {
			code = append(code, strings.ReplaceAll(raw, "\t", "    "))
		} else {
			text = append(text, raw)
		}
	}
	if inCode {
		// A fence left open runs to the end, as it does in the terminal.
		out.WriteString("<pre><code>" + html.EscapeString(strings.Join(code, "\n")) + "</code></pre>")
	}
	flushText()
	return template.HTML(out.String())
}

// inline escapes a run of text, making links and mentions clickable.
func inline(s string) string {
	var out strings.Builder
	for {
		loc := linkRe.FindStringIndex(s)
		if loc == nil {
			out.WriteString(mentions(s))
			return out.String()
		}
		link := strings.TrimRight(s[loc[0]:loc[1]], ".,;:!?)]}")
		out.WriteString(mentions(s[:loc[0]]))
		esc := html.EscapeString(link)
		out.WriteString(`<a href="` + esc + `" rel="noopener noreferrer nofollow">` + esc + `</a>`)
		s = s[loc[0]+len(link):]
	}
}

// mentions escapes text that holds no links, linking each @handle. The
// link is marked ref so it is drawn lighter than the text, and not in the
// colour of the author's name at the head of a post or chat line.
func mentions(s string) string {
	var out strings.Builder
	last := 0
	for _, m := range mentionRe.FindAllStringSubmatchIndex(s, -1) {
		// m[2]:m[3] is what came before the @, m[4]:m[5] the handle.
		handle := strings.TrimRight(s[m[4]:m[5]], "._-")
		end := m[4] + len(handle)
		out.WriteString(html.EscapeString(s[last:m[3]]))
		esc := html.EscapeString(handle)
		out.WriteString(`<a class="at ref" href="/u/` + strings.ToLower(esc) + `">@` + esc + `</a>`)
		last = end
	}
	out.WriteString(html.EscapeString(s[last:]))
	return out.String()
}
