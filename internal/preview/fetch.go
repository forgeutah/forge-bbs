package preview

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // a GIF is shown as its first frame
	"image/jpeg"
	"image/png"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"

	"github.com/forgeutah/forge-bbs/internal/store"
)

const (
	// maxURL is the longest address fetched.
	maxURL = 2048
	// maxRedirects is how many times a fetch may be sent somewhere else.
	maxRedirects = 5
	// maxPage is how much of a page is read. What a page says about itself
	// is in its head, but a head can be long: YouTube's tags come after
	// 800 KB of scripts.
	maxPage = 3 << 20
	// maxImageBytes is the largest picture downloaded.
	maxImageBytes = 10 << 20
	// maxPixels is the largest picture decoded: a small file can claim to
	// be enormous, and decoding takes four bytes a pixel.
	maxPixels = 25_000_000
	// maxEdge is the long side of a stored picture, in pixels. Bigger ones
	// are scaled down to it.
	maxEdge = 1200
	// minThumb is the smallest picture worth showing beside a page's
	// title. Smaller ones are icons and tracking pixels.
	minThumb = 64

	maxTitle = 200
	maxDesc  = 400
	maxSite  = 60

	// userAgent says what is asking. Many sites only hand their preview
	// tags to something that calls itself a bot.
	userAgent = "Mozilla/5.0 (compatible; forge-bbs-bot/1.0; +https://bbs.forgeut.dev)"
)

// fetcher is the HTTP client links are read with. Members choose the
// addresses, so it must never be a way to reach something only this machine
// can: see publicAddr.
type fetcher struct {
	client *http.Client
	// decoding lets one picture be decoded at a time, which bounds the
	// memory that takes.
	decoding chan struct{}
}

// newFetcher builds the client. allowLocal lets it reach private addresses,
// for tests that serve pages from this machine.
func newFetcher(allowLocal bool) *fetcher {
	dialer := &net.Dialer{
		Timeout: 5 * time.Second,
		// Control runs on the address actually being connected to, after
		// the name was resolved and for every redirect, so a name that
		// resolves to something private is refused whatever it says.
		Control: func(_, address string, _ syscall.RawConn) error {
			if allowLocal {
				return nil
			}
			ap, err := netip.ParseAddrPort(address)
			if err != nil {
				return fmt.Errorf("preview: %q is not an address", address)
			}
			if !publicAddr(ap.Addr()) {
				return fmt.Errorf("preview: %s is not a public address", ap.Addr())
			}
			return nil
		},
	}
	return &fetcher{
		decoding: make(chan struct{}, 1),
		client: &http.Client{
			Transport: &http.Transport{
				// No proxy from the environment: the check above has to
				// see where the request really goes.
				Proxy:                  nil,
				DialContext:            dialer.DialContext,
				TLSHandshakeTimeout:    5 * time.Second,
				ResponseHeaderTimeout:  8 * time.Second,
				MaxResponseHeaderBytes: 64 << 10,
				DisableKeepAlives:      true,
			},
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= maxRedirects {
					return errors.New("preview: too many redirects")
				}
				return checkURL(req.URL)
			},
		},
	}
}

// blocked are the ranges that are not the public internet and that
// netip.Addr has no test of its own for.
var blocked = func() []netip.Prefix {
	var out []netip.Prefix
	for _, p := range []string{
		"0.0.0.0/8",       // this network
		"100.64.0.0/10",   // carrier NAT, and where the tailnet lives
		"192.0.0.0/24",    // protocol assignments
		"192.0.2.0/24",    // documentation
		"198.18.0.0/15",   // benchmarking
		"198.51.100.0/24", // documentation
		"203.0.113.0/24",  // documentation
		"240.0.0.0/4",     // reserved, and broadcast
		"64:ff9b::/96",    // NAT64, an IPv4 address in disguise
		"64:ff9b:1::/48",  // local NAT64
		"2001::/32",       // Teredo
		"2001:db8::/32",   // documentation
		"2002::/16",       // 6to4, an IPv4 address in disguise
	} {
		out = append(out, netip.MustParsePrefix(p))
	}
	return out
}()

// publicAddr reports whether ip is somewhere on the public internet: not
// this machine, not its private networks or the tailnet, and not a cloud
// metadata service.
func publicAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() || ip.IsMulticast() {
		return false
	}
	for _, p := range blocked {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// checkURL refuses an address that is not plain http or https.
func checkURL(u *url.URL) error {
	switch {
	case u.Scheme != "http" && u.Scheme != "https":
		return fmt.Errorf("preview: %s is not http", u.Scheme)
	case u.Hostname() == "":
		return errors.New("preview: no host")
	case u.User != nil:
		return errors.New("preview: an address with a password in it")
	}
	return nil
}

// get asks for an address and returns the response, with the first bytes of
// its body ready to be looked at.
func (f *fetcher) get(ctx context.Context, raw string) (*http.Response, *bufio.Reader, error) {
	if len(raw) > maxURL {
		return nil, nil, errors.New("preview: address too long")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, nil, err
	}
	if err := checkURL(u); err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,image/*;q=0.9,*/*;q=0.5")
	req.Header.Set("Accept-Language", "en")
	res, err := f.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, nil, fmt.Errorf("preview: %s", res.Status)
	}
	return res, bufio.NewReaderSize(res.Body, 4096), nil
}

// what a response turned out to be.
const (
	isOther = iota
	isImage
	isPage
)

// classify says what a response holds, by what the server calls it and, when
// that says little, by how it starts.
func classify(res *http.Response, body *bufio.Reader) int {
	named, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	head, _ := body.Peek(512)
	sniffed, _, _ := mime.ParseMediaType(http.DetectContentType(head))
	switch {
	case strings.HasPrefix(named, "image/"):
		return isImage
	case named == "text/html" || named == "application/xhtml+xml":
		return isPage
	case named != "" && named != "application/octet-stream" && named != "text/plain":
		return isOther
	case strings.HasPrefix(sniffed, "image/"):
		return isImage
	case sniffed == "text/html":
		return isPage
	}
	return isOther
}

// fetch reads an address and returns what there is to show for it. The
// result is always usable: when there is nothing to show, or the fetch
// failed, it is a preview of kind none and the error says why.
func (s *Service) fetch(ctx context.Context, raw string) (*store.Preview, error) {
	p := &store.Preview{URL: raw, Kind: store.PreviewNone}
	res, body, err := s.fetcher.get(ctx, raw)
	if err != nil {
		return p, err
	}
	defer res.Body.Close()
	switch classify(res, body) {
	case isImage:
		name, w, h, err := s.Keep(body)
		if err != nil {
			return p, err
		}
		p.Kind, p.Image, p.ImageW, p.ImageH = store.PreviewImage, name, w, h
		return p, nil
	case isPage:
		meta := readPage(body, res.Header.Get("Content-Type"))
		if meta.title == "" {
			return p, errors.New("preview: the page has no title")
		}
		at := res.Request.URL // where the redirects ended
		p.Kind = store.PreviewPage
		p.Title = clean(meta.title, maxTitle)
		p.Description = clean(meta.description, maxDesc)
		p.Site = clean(meta.site, maxSite)
		if p.Site == "" {
			p.Site = strings.TrimPrefix(strings.ToLower(at.Hostname()), "www.")
		}
		if p.Description == p.Title {
			p.Description = ""
		}
		if meta.image != "" {
			// A page whose picture cannot be had is still worth its title.
			if ref, err := at.Parse(meta.image); err == nil {
				if name, w, h, err := s.thumb(ctx, ref.String()); err == nil {
					p.Image, p.ImageW, p.ImageH = name, w, h
				}
			}
		}
		return p, nil
	}
	return p, fmt.Errorf("preview: nothing to show for %s", res.Header.Get("Content-Type"))
}

// thumb fetches the picture a page names for itself.
func (s *Service) thumb(ctx context.Context, raw string) (name string, w, h int, err error) {
	res, body, err := s.fetcher.get(ctx, raw)
	if err != nil {
		return "", 0, 0, err
	}
	defer res.Body.Close()
	if classify(res, body) != isImage {
		return "", 0, 0, errors.New("preview: the page's picture is not a picture")
	}
	name, w, h, err = s.Keep(body)
	if err == nil && (w < minThumb || h < minThumb) {
		return "", 0, 0, errors.New("preview: the page's picture is too small to show")
	}
	return name, w, h, err
}

// Keep reads a picture (a PNG, JPEG, GIF or WebP), scales it down if it is
// large, and stores it. It returns the name the picture goes by from then
// on, and its size in pixels. What is stored is always a JPEG or a PNG made
// here, never the bytes that were sent: nothing in the file was chosen by
// the other side but the pixels.
func (s *Service) Keep(r io.Reader) (name string, w, h int, err error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxImageBytes+1))
	if err != nil {
		return "", 0, 0, err
	}
	if len(raw) > maxImageBytes {
		return "", 0, 0, errors.New("preview: picture too large")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return "", 0, 0, fmt.Errorf("preview: not a picture we can read: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxPixels/cfg.Height {
		return "", 0, 0, fmt.Errorf("preview: picture is %d x %d", cfg.Width, cfg.Height)
	}

	s.fetcher.decoding <- struct{}{}
	defer func() { <-s.fetcher.decoding }()
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", 0, 0, fmt.Errorf("preview: not a picture we can read: %w", err)
	}
	b := src.Bounds()
	w, h = b.Dx(), b.Dy()
	if long := max(w, h); long > maxEdge {
		w, h = max(w*maxEdge/long, 1), max(h*maxEdge/long, 1)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	if w == b.Dx() && h == b.Dy() {
		draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	} else {
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	}
	// A photo straight off a phone is stored sideways with a note saying
	// which way is up. Nothing downstream reads the note, so turn it here.
	dst = upright(dst, orientation(raw))
	w, h = dst.Bounds().Dx(), dst.Bounds().Dy()

	var out bytes.Buffer
	ext := ".jpg"
	if dst.Opaque() {
		err = jpeg.Encode(&out, dst, &jpeg.Options{Quality: 85})
	} else {
		ext = ".png"
		err = png.Encode(&out, dst)
	}
	if err != nil {
		return "", 0, 0, err
	}
	sum := sha256.Sum256(out.Bytes())
	name = hex.EncodeToString(sum[:]) + ext
	path := filepath.Join(s.dir, name)
	if _, err := os.Stat(path); err == nil {
		return name, w, h, nil // the same picture, linked from somewhere else
	}
	tmp, err := os.CreateTemp(s.dir, "incoming-*")
	if err != nil {
		return "", 0, 0, err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(out.Bytes()); err != nil {
		tmp.Close()
		return "", 0, 0, err
	}
	if err := tmp.Close(); err != nil {
		return "", 0, 0, err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", 0, 0, err
	}
	return name, w, h, nil
}

// pageMeta is what a page says about itself.
type pageMeta struct {
	title, description, image, site string
}

// readPage reads a page's title and its Open Graph and Twitter card tags,
// the ones written for exactly this. contentType is the response's, for the
// character set.
func readPage(r io.Reader, contentType string) pageMeta {
	r = io.LimitReader(r, maxPage)
	if conv, err := charset.NewReader(r, contentType); err == nil {
		r = conv
	}
	tags := map[string]string{}
	title := ""
	z := html.NewTokenizer(r)
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		name, hasAttr := z.TagName()
		switch string(name) {
		case "title":
			// The first one is the page's. Later ones are inside drawings.
			if title == "" && tt == html.StartTagToken && z.Next() == html.TextToken {
				title = string(z.Text())
			}
		case "meta":
			var key, content string
			for hasAttr {
				var k, v []byte
				k, v, hasAttr = z.TagAttr()
				switch string(k) {
				case "property", "name":
					if key == "" {
						key = strings.ToLower(strings.TrimSpace(string(v)))
					}
				case "content":
					content = string(v)
				}
			}
			if _, dup := tags[key]; key != "" && !dup && strings.TrimSpace(content) != "" {
				tags[key] = content
			}
		}
	}
	first := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(tags[k]); v != "" {
				return v
			}
		}
		return ""
	}
	m := pageMeta{
		title:       first("og:title", "twitter:title"),
		description: first("og:description", "twitter:description", "description"),
		image:       first("og:image:secure_url", "og:image", "og:image:url", "twitter:image", "twitter:image:src"),
		site:        first("og:site_name"),
	}
	if m.title == "" {
		m.title = title
	}
	return m
}

// clean makes text from a page safe and tidy to show: one line, no control
// characters (a terminal would obey them), no characters that reorder the
// text around them, and no longer than limit.
func clean(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r), r == '\u2028', r == '\u2029':
			return ' '
		case r >= '\u202a' && r <= '\u202e', r >= '\u2066' && r <= '\u2069', r == '\u200e', r == '\u200f', r == '\ufeff':
			return -1
		case r == unicode.ReplacementChar:
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > limit {
		s = strings.TrimRight(string(r[:limit-1]), " ") + "…"
	}
	return s
}

// orientation reads which way up a JPEG says it is: the EXIF orientation,
// 1 to 8. Anything else, or no answer, is 1: as stored.
func orientation(raw []byte) int {
	if len(raw) < 4 || raw[0] != 0xFF || raw[1] != 0xD8 {
		return 1
	}
	for at := 2; at+4 <= len(raw); {
		if raw[at] != 0xFF {
			return 1
		}
		marker := raw[at+1]
		if marker == 0xDA || marker == 0xD9 { // the picture itself starts
			return 1
		}
		size := int(raw[at+2])<<8 | int(raw[at+3])
		seg := at + 4
		end := at + 2 + size
		if size < 2 || end > len(raw) {
			return 1
		}
		if marker == 0xE1 && end-seg > 14 && string(raw[seg:seg+6]) == "Exif\x00\x00" {
			return exifOrientation(raw[seg+6 : end])
		}
		at = end
	}
	return 1
}

// exifOrientation finds the orientation tag in a TIFF header's first
// directory.
func exifOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var u16 func(b []byte) int
	var u32 func(b []byte) int
	switch string(t[:2]) {
	case "II":
		u16 = func(b []byte) int { return int(b[0]) | int(b[1])<<8 }
		u32 = func(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 | int(b[3])<<24 }
	case "MM":
		u16 = func(b []byte) int { return int(b[1]) | int(b[0])<<8 }
		u32 = func(b []byte) int { return int(b[3]) | int(b[2])<<8 | int(b[1])<<16 | int(b[0])<<24 }
	default:
		return 1
	}
	dir := u32(t[4:8])
	if dir < 8 || dir+2 > len(t) {
		return 1
	}
	n := u16(t[dir : dir+2])
	for i := range n {
		e := dir + 2 + 12*i
		if e+12 > len(t) {
			return 1
		}
		if u16(t[e:e+2]) == 0x0112 {
			if v := u16(t[e+8 : e+10]); v >= 1 && v <= 8 {
				return v
			}
			return 1
		}
	}
	return 1
}

// upright turns a picture the way its EXIF orientation says it should be
// seen.
func upright(src *image.RGBA, o int) *image.RGBA {
	if o <= 1 || o > 8 {
		return src
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		for x := range dw {
			var sx, sy int
			switch o {
			case 2: // mirrored
				sx, sy = w-1-x, y
			case 3: // upside down
				sx, sy = w-1-x, h-1-y
			case 4: // flipped top to bottom
				sx, sy = x, h-1-y
			case 5: // mirrored, then a quarter turn
				sx, sy = y, x
			case 6: // a quarter turn clockwise to fix
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8: // a quarter turn the other way
				sx, sy = w-1-y, x
			}
			copy(dst.Pix[dst.PixOffset(x, y):][:4], src.Pix[src.PixOffset(sx, sy):][:4])
		}
	}
	return dst
}
