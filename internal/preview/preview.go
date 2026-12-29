// Package preview finds out what is behind the links in posts: a picture, or
// a page with a title, a description and a picture of its own. It fetches
// each address once, from here, and keeps a copy of the picture, so a
// member's browser or terminal never talks to the site that was linked.
//
// Nothing waits for a fetch. A front end asks what is known about a post's
// links and draws that; an address nobody has seen yet is fetched in the
// background, and OnChange says when there is more to draw.
package preview

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"charm.land/log/v2"

	"github.com/forgeutah/forge-bbs/internal/forum"
	"github.com/forgeutah/forge-bbs/internal/store"
)

const (
	// workers is how many addresses are fetched at once.
	workers = 3
	// queueLen is how many addresses may wait. Past that a link goes
	// without a preview until the next time its post is opened.
	queueLen = 256
	// fetchTimeout bounds everything done for one address: the page, and
	// the picture it names.
	fetchTimeout = 15 * time.Second
	// retryAfter is how long a link that had nothing to show is left
	// alone before it is tried again.
	retryAfter = 24 * time.Hour
	// picBudget is how many bytes of decoded pictures are kept ready for
	// terminals. A picture is at most maxEdge on its long side, so this is
	// a few dozen of them.
	picBudget = 96 << 20
)

// Service looks links up and keeps their pictures. A nil *Service is a BBS
// with previews turned off: every method works and finds nothing.
type Service struct {
	st  *store.Store
	dir string
	now func() time.Time
	// OnChange, when set, is called after a link got a preview, so open
	// screens can draw it. Set it before Start.
	OnChange func()

	fetcher *fetcher

	mu    sync.Mutex
	busy  map[string]bool
	queue chan string

	picMu   sync.Mutex
	pics    map[string]*pic
	picSize int
	picTick int64
}

type pic struct {
	img  image.Image
	size int
	used int64
}

// New returns a service that keeps its pictures in dir, which is created if
// it is not there. Nothing is fetched until Start.
func New(st *store.Store, dir string) (*Service, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("preview: create %s: %w", dir, err)
	}
	return &Service{
		st: st, dir: dir, now: time.Now,
		fetcher: newFetcher(false),
		busy:    make(map[string]bool),
		queue:   make(chan string, queueLen),
		pics:    make(map[string]*pic),
	}, nil
}

// Start fetches queued addresses until ctx ends.
//
// It first forgets the links that had nothing to show. A new version may
// read pages the last one could not, and this way a deploy is all it takes
// for those links to be tried again, not a day's wait.
func (s *Service) Start(ctx context.Context) {
	if n, err := s.st.ForgetEmptyPreviews(ctx); err != nil {
		log.Error("preview: forget empty previews", "error", err)
	} else if n > 0 {
		log.Info("preview: links with nothing to show will be tried again", "count", n)
	}
	for range workers {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case u := <-s.queue:
					s.work(ctx, u)
				}
			}
		}()
	}
}

// work fetches one address and records what it found.
func (s *Service) work(ctx context.Context, u string) {
	defer func() {
		s.mu.Lock()
		delete(s.busy, u)
		s.mu.Unlock()
	}()
	fctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	p, err := s.fetch(fctx, u)
	if ctx.Err() != nil {
		// Shutting down: the fetch was cut short, which says nothing
		// about the link.
		return
	}
	if err != nil {
		log.Debug("preview: nothing to show", "url", u, "error", err)
	}
	if err := s.st.SavePreview(ctx, p); err != nil {
		log.Error("preview: save", "url", u, "error", err)
		return
	}
	if p.Kind != store.PreviewNone && s.OnChange != nil {
		s.OnChange()
	}
}

// Lookup returns the previews there are for the addresses, keyed by address.
// Addresses nobody has looked at yet are queued, and so are ones that had
// nothing to show a day ago.
func (s *Service) Lookup(ctx context.Context, urls []string) map[string]*store.Preview {
	if s == nil || len(urls) == 0 {
		return nil
	}
	known, err := s.st.Previews(ctx, urls)
	if err != nil {
		// A post without its previews is still the post.
		if !errors.Is(err, context.Canceled) {
			log.Error("preview: lookup", "error", err)
		}
		return nil
	}
	out := make(map[string]*store.Preview, len(known))
	for _, u := range urls {
		p := known[u]
		switch {
		case p == nil:
			s.enqueue(u)
		case p.Kind == store.PreviewNone:
			if s.now().Sub(p.FetchedAt) > retryAfter {
				s.enqueue(u)
			}
		case p.Image != "" && !s.have(p.Image):
			// The row outlived its picture: the directory was emptied,
			// or left out of a backup. Fetch it again, and until then
			// show what there is without it.
			s.enqueue(u)
			if p.Kind == store.PreviewPage {
				bare := *p
				bare.Image, bare.ImageW, bare.ImageH = "", 0, 0
				out[u] = &bare
			}
		default:
			out[u] = p
		}
	}
	return out
}

// have reports whether the stored picture called name is on disk.
func (s *Service) have(name string) bool {
	path, _, ok := s.Path(name)
	if !ok {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

// ForPosts returns each post's previews, in the order its links are
// written, keyed by post id. A post with none is not in the result.
func (s *Service) ForPosts(ctx context.Context, posts []*store.Post) map[int64][]*store.Preview {
	if s == nil {
		return nil
	}
	links := make(map[int64][]string, len(posts))
	var all []string
	for _, p := range posts {
		if l := forum.Links(p.Body); len(l) > 0 {
			links[p.ID] = l
			all = append(all, l...)
		}
	}
	found := s.Lookup(ctx, all)
	if len(found) == 0 {
		return nil
	}
	out := make(map[int64][]*store.Preview)
	for id, l := range links {
		for _, u := range l {
			if p := found[u]; p != nil {
				out[id] = append(out[id], p)
			}
		}
	}
	return out
}

func (s *Service) enqueue(u string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[u] {
		return
	}
	select {
	case s.queue <- u:
		s.busy[u] = true
	default:
	}
}

// nameRe is what a stored picture is called: the SHA-256 of its bytes and
// what it is. Nothing else is ever opened in the directory.
var nameRe = regexp.MustCompile(`^[0-9a-f]{64}\.(jpg|png)$`)

// Path returns where the stored picture called name is, and its media type.
// ok is false for a name this package would not have given.
func (s *Service) Path(name string) (path, mediaType string, ok bool) {
	if s == nil || !nameRe.MatchString(name) {
		return "", "", false
	}
	mediaType = "image/jpeg"
	if filepath.Ext(name) == ".png" {
		mediaType = "image/png"
	}
	return filepath.Join(s.dir, name), mediaType, true
}

// Picture returns a stored picture decoded, for a terminal to draw. The
// same picture is the same value for every caller while it stays in memory.
func (s *Service) Picture(name string) (image.Image, error) {
	path, _, ok := s.Path(name)
	if !ok {
		return nil, errors.New("preview: no such picture")
	}
	s.picMu.Lock()
	defer s.picMu.Unlock()
	s.picTick++
	if p := s.pics[name]; p != nil {
		p.used = s.picTick
		return p.img, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("preview: %s: %w", name, err)
	}
	b := img.Bounds()
	size := b.Dx() * b.Dy() * 4
	// Make room, oldest first. One holder of a picture keeps it alive
	// whatever is dropped here.
	for s.picSize+size > picBudget && len(s.pics) > 0 {
		var oldest string
		for n, p := range s.pics {
			if oldest == "" || p.used < s.pics[oldest].used {
				oldest = n
			}
		}
		s.picSize -= s.pics[oldest].size
		delete(s.pics, oldest)
	}
	s.pics[name] = &pic{img: img, size: size, used: s.picTick}
	s.picSize += size
	return img, nil
}
