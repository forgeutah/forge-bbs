package forum

import (
	"regexp"
	"strings"
)

// Span kinds.
const (
	SpanText    = "text"
	SpanLink    = "link"
	SpanMention = "mention"
)

// Span is a run of a line of text: plain text, a link or an @handle.
type Span struct {
	Kind string `json:"kind"`
	// Text is what to show. For a mention it includes the @.
	Text string `json:"text"`
	// Target is the address of a link, or the handle a mention names in
	// lower case. Empty for plain text.
	Target string `json:"target,omitempty"`
}

// Block is a part of a post's body: a run of text, or a ``` fenced block of
// code. Text is set for code and Spans for text.
type Block struct {
	Code  bool   `json:"code"`
	Text  string `json:"text,omitempty"`
	Spans []Span `json:"spans,omitempty"`
}

var (
	// A link runs to the next space or bracket; trailing punctuation is
	// given back to the sentence below.
	linkRe = regexp.MustCompile(`https?://[^\s<>"'` + "`" + `]+`)
	// An @handle: the @ must not sit inside a word, so an email address is
	// not a mention.
	mentionRe = regexp.MustCompile(`(^|[^A-Za-z0-9._@-])@([A-Za-z0-9][A-Za-z0-9._-]{0,19})`)
)

// Body reads a post the way every front end draws it: plain text as
// written, ``` fences as code, with links and @handles picked out of the
// text. A fence left open runs to the end.
func Body(body string) []Block {
	var out []Block
	var text, code []string
	flushText := func() {
		if len(text) == 0 {
			return
		}
		out = append(out, Block{Spans: Inline(strings.Join(text, "\n"))})
		text = nil
	}
	flushCode := func() {
		out = append(out, Block{Code: true, Text: strings.Join(code, "\n")})
		code = nil
	}
	inCode := false
	for _, raw := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(strings.TrimSpace(raw), "```") {
			if inCode {
				flushCode()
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
		flushCode()
	}
	flushText()
	return out
}

// Inline splits a run of text into plain text, links and mentions. It is
// what a chat message is, and what each text block of a post holds.
func Inline(s string) []Span {
	var out []Span
	for {
		loc := linkRe.FindStringIndex(s)
		if loc == nil {
			return mentions(out, s)
		}
		link := strings.TrimRight(s[loc[0]:loc[1]], ".,;:!?)]}")
		out = mentions(out, s[:loc[0]])
		out = append(out, Span{Kind: SpanLink, Text: link, Target: link})
		s = s[loc[0]+len(link):]
	}
}

// mentions appends text that holds no links, picking out each @handle.
func mentions(out []Span, s string) []Span {
	last := 0
	for _, m := range mentionRe.FindAllStringSubmatchIndex(s, -1) {
		// m[2]:m[3] is what came before the @, m[4]:m[5] the handle.
		handle := strings.TrimRight(s[m[4]:m[5]], "._-")
		out = plain(out, s[last:m[3]])
		out = append(out, Span{Kind: SpanMention, Text: "@" + handle, Target: strings.ToLower(handle)})
		last = m[4] + len(handle)
	}
	return plain(out, s[last:])
}

// plain appends plain text, joining it to the text before it.
func plain(out []Span, s string) []Span {
	if s == "" {
		return out
	}
	if n := len(out); n > 0 && out[n-1].Kind == SpanText {
		out[n-1].Text += s
		return out
	}
	return append(out, Span{Kind: SpanText, Text: s})
}

// MaxPreviews is how many of a post's links are shown with a preview: the
// first ones written. A post that is a list of twenty links stays a list.
const MaxPreviews = 3

// Links returns the addresses in a post that get a preview, in the order
// written and each one once. A link inside a code block is left alone:
// that is an example, not somewhere the writer is sending people.
func Links(body string) []string {
	all := AllLinks(body)
	return all[:min(len(all), MaxPreviews)]
}

// AllLinks returns every address in a post, in the order written and each
// one once, leaving out the ones inside code blocks.
func AllLinks(body string) []string {
	var out []string
	seen := map[string]bool{}
	for _, b := range Body(body) {
		for _, sp := range b.Spans {
			if sp.Kind != SpanLink || seen[sp.Target] {
				continue
			}
			seen[sp.Target] = true
			out = append(out, sp.Target)
		}
	}
	return out
}
