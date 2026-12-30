package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/preview"
	"github.com/forgeutah/forge-bbs/internal/store"
)

// previewServer runs the real server with one post in general that links a
// picture, the picture already fetched.
func previewServer(t *testing.T) (addr string) {
	t.Helper()
	cfg := config{Dev: true, DataDir: t.TempDir()}
	st, err := store.Open(filepath.Join(cfg.DataDir, "bbs.db"))
	if err != nil {
		t.Fatal(err)
	}
	pv, err := preview.New(st, filepath.Join(cfg.DataDir, "media"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	author, err := st.UpsertMember(ctx, store.Identity{ForgeUserID: 7, Email: "dana@example.com", Name: "dana"})
	if err != nil {
		t.Fatal(err)
	}
	boards, err := st.Boards(ctx, author.ID)
	if err != nil {
		t.Fatal(err)
	}
	const link = "https://pics.example/sunset.png"
	if _, err := st.CreateThread(ctx, boards[0].ID, author.ID, "Sunset over Utah Lake", store.KindShow, "from the trail "+link); err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 300, 200))
	for y := range 200 {
		for x := range 300 {
			img.SetNRGBA(x, y, color.NRGBA{R: 240, G: uint8(60 + y/2), B: uint8(x / 2), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	name, w, h, err := pv.Keep(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SavePreview(ctx, &store.Preview{URL: link, Kind: store.PreviewImage, Image: name, ImageW: w, ImageH: h}); err != nil {
		t.Fatal(err)
	}

	srv, err := newServer(cfg, st, hub.New(), pv)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close(); st.Close() })
	return ln.Addr().String()
}

// arrive signs in as a new member and goes past the welcome steps, to the
// list of posts, where the one post there is shows whole on its card.
func arrive(t *testing.T, addr string) *terminal {
	t.Helper()
	client, err := dial(t, addr, "clint")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	term := openTerminal(t, client)
	term.expect("Signed in as clint")
	term.send("\x1b") // skip the welcome steps
	term.expect("from the trail")
	return term
}

// until reads the terminal's output until it holds want, raw: escape
// sequences and all.
func (term *terminal) until(want string) string {
	term.t.Helper()
	deadline := time.After(10 * time.Second)
	for !strings.Contains(term.seen.String(), want) {
		select {
		case chunk, ok := <-term.out:
			if !ok {
				term.t.Fatalf("session closed before %q was sent", want)
			}
			term.seen.WriteString(chunk)
		case <-deadline:
			raw := term.seen.String()
			term.t.Fatalf("timed out waiting for %q; the last output was:\n%q", want, raw[max(len(raw)-600, 0):])
		}
	}
	return term.seen.String()
}

// A terminal that speaks the Kitty graphics protocol gets the picture sent
// through it, over SSH, the first time the post is on screen: which is on
// the list, before anything is opened.
func TestKittyTerminalGetsThePictureOverSSH(t *testing.T) {
	term := arrive(t, previewServer(t))

	// With a picture to draw, the server asks the terminal what it can do:
	// a Kitty graphics query among other things, ending with a request for
	// its device attributes.
	raw := term.until("\x1b[c")
	if !strings.Contains(raw, "i=7577,s=1,v=1,a=q;") {
		t.Fatalf("no Kitty graphics query was sent: %q", raw[:min(len(raw), 200)])
	}
	// Answer as kitty does: yes to the query, its name, the size of a cell
	// (20 pixels tall, 10 wide), and its attributes last.
	io.WriteString(term.in, "\x1b_Gi=7577;OK\x1b\\"+"\x1bP>|kitty(0.42.1)\x1b\\"+"\x1b[6;20;10t"+"\x1b[?62;c")

	// The picture arrives: a PNG sent in the stream itself (nothing else
	// can cross SSH), to be placed by the cells that follow.
	raw = term.until("\U0010EEEE")
	head := ""
	for _, seq := range strings.Split(raw, "\x1b_G")[1:] {
		if h, _, _ := strings.Cut(seq, ";"); !strings.Contains(h, "a=q") {
			head = h
			break
		}
	}
	if head == "" {
		t.Fatal("placeholder cells were sent but no picture")
	}
	for _, want := range []string{"f=100", "U=1", "c=30", "r=10"} {
		if !strings.Contains(head, want) {
			t.Errorf("the upload %q is missing %s", head, want)
		}
	}
	if strings.Contains(head, "t=f") || strings.Contains(head, "t=s") || strings.Contains(head, "t=t") {
		t.Errorf("the upload %q names a file or shared memory, which the member's machine does not have", head)
	}
}

// A terminal that says nothing about pictures still gets one, drawn with
// half-block characters.
func TestPlainTerminalGetsHalfBlocks(t *testing.T) {
	term := arrive(t, previewServer(t))
	term.until("\x1b[c")
	// No answer. The server stops waiting after a second.
	term.until("▀")
}

// Getting to a link from a terminal: the address goes over SSH as a
// hyperlink the terminal can open on a click, and y sends it to the
// member's clipboard.
func TestLinksCrossSSH(t *testing.T) {
	const link = "https://pics.example/sunset.png"
	term := arrive(t, previewServer(t))
	// The post's text is on screen by now, the address in it.
	raw := term.seen.String()
	at := strings.Index(raw, "\x1b]8;")
	if at < 0 {
		t.Fatalf("no hyperlink was sent; the screen was:\n%q", raw[:min(len(raw), 600)])
	}
	if got := raw[at:min(at+120, len(raw))]; !strings.Contains(got, ";"+link+"\x07") && !strings.Contains(got, ";"+link+"\x1b\\") {
		t.Fatalf("the address is not sent as a hyperlink to itself: %q", got)
	}
	if !strings.Contains(raw[at:], "\x1b]8;;") {
		t.Fatal("the hyperlink is never closed")
	}

	// Onto the list, onto the post, and y.
	term.send("ly")
	term.until("\x1b]52;c;")
	want := base64.StdEncoding.EncodeToString([]byte(link))
	term.until(want)
	term.expect("copied · " + link)
}
