package sessions

// Shared text matching for the said index and transcript lookups: a
// search finds the words of a session's own parsed parts, never a client
// history file that Pica no longer browses.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/klauspost/compress/zstd"
)

// Hit is where a session said what was searched for: a few words either
// side of the match, on one line.
type Hit struct {
	Role   string `json:"role"`
	Kind   string `json:"kind"`
	Before string `json:"before"`
	Match  string `json:"match"`
	After  string `json:"after"`
}

const (
	hitBefore = 36  // runes kept before a match
	hitAfter  = 120 // and after it
	hitSpan   = 80  // most runes a match spans to take in every term
)

// fold is a text lowered rune by rune, so a rune's index in it is its index
// in the text itself.
func fold(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// NeedleOf is a query as it is matched: lowered, its spaces made one.
func NeedleOf(q string) string {
	return fold(strings.Join(strings.Fields(q), " "))
}

// needleTerms are what a needle (NeedleOf) asks one part to hold, each
// somewhere in it: its words, and words in quotes as one phrase, side by
// side.
func needleTerms(needle string) []string {
	var out []string
	seen := map[string]bool{}
	put := func(t string) {
		if t = strings.TrimSpace(t); t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	segs := strings.Split(needle, `"`)
	paired := len(segs)%2 == 1
	for i, seg := range segs {
		if i%2 == 1 && (paired || i < len(segs)-1) {
			put(seg)
			continue
		}
		for _, w := range strings.Fields(seg) {
			put(w)
		}
	}
	return out
}

// matchIn is where in text (its runes, each run of space one) every term
// is, as one match: from the first term to the end of the last when they
// are hitSpan runes or fewer apart, else the first alone; at and n count
// runes. ok is false unless every term is there.
func matchIn(text []rune, terms []string) (at, n int, ok bool) {
	if len(terms) == 0 {
		return 0, 0, false
	}
	low := fold(string(text))
	lo, hi, first := -1, -1, 0
	for i, t := range terms {
		b := strings.Index(low, t)
		if b < 0 {
			return 0, 0, false
		}
		if lo < 0 || b < lo {
			lo, first = b, i
		}
		hi = max(hi, b+len(t))
	}
	at = utf8.RuneCountInString(low[:lo])
	end := utf8.RuneCountInString(low[:hi])
	if end-at > hitSpan {
		end = at + utf8.RuneCountInString(terms[first])
	}
	return at, end - at, true
}

// matchText is matchIn over text, else over text with its URL escapes
// undone (urlUnescaped), its spaces again made one: lucgry on Discord
// found nothing by api.example.com in %2Fapi.example.com. matched is the
// text the match is in.
func matchText(text []rune, terms []string) (matched []rune, at, n int, ok bool) {
	if at, n, ok = matchIn(text, terms); ok {
		return text, at, n, true
	}
	plain, escaped := urlUnescaped(string(text))
	if !escaped {
		return text, 0, 0, false
	}
	matched = []rune(strings.Join(strings.Fields(plain), " "))
	if at, n, ok = matchIn(matched, terms); ok {
		return matched, at, n, true
	}
	return text, 0, 0, false
}

// urlUnescaped is text with each run of URL escapes (%2F, %E4%BD%A0)
// undone, and whether there was one; a run that doesn't make UTF-8 is
// left as it is.
func urlUnescaped(text string) (string, bool) {
	if !strings.Contains(text, "%") {
		return text, false
	}
	hex := func(c byte) (byte, bool) {
		switch {
		case '0' <= c && c <= '9':
			return c - '0', true
		case 'a' <= c && c <= 'f':
			return c - 'a' + 10, true
		case 'A' <= c && c <= 'F':
			return c - 'A' + 10, true
		}
		return 0, false
	}
	var b strings.Builder
	changed := false
	for i := 0; i < len(text); {
		j, run := i, []byte(nil)
		for j+2 < len(text) && text[j] == '%' {
			h, ok1 := hex(text[j+1])
			l, ok2 := hex(text[j+2])
			if !ok1 || !ok2 {
				break
			}
			run = append(run, h<<4|l)
			j += 3
		}
		switch {
		case len(run) > 0 && utf8.Valid(run):
			b.Write(run)
			changed = true
			i = j
		case len(run) > 0:
			b.WriteString(text[i:j])
			i = j
		default:
			b.WriteByte(text[i])
			i++
		}
	}
	if !changed {
		return text, false
	}
	return b.String(), true
}

// hitIn finds needle (from NeedleOf) in a part's text, every term of it
// (needleTerms) somewhere in the part, its spaces taken as one, and cuts
// the snippet round the match (matchText).
func hitIn(p Part, needle string) (Hit, bool) {
	if needle == "" || p.Text == "" {
		return Hit{}, false
	}
	text, at, n, ok := matchText([]rune(strings.Join(strings.Fields(p.Text), " ")), needleTerms(needle))
	if !ok {
		return Hit{}, false
	}
	from, to := max(0, at-hitBefore), min(len(text), at+n+hitAfter)
	h := Hit{Role: p.Role, Kind: p.Kind, Before: string(text[from:at]), Match: string(text[at : at+n]), After: string(text[at+n : to])}
	if from > 0 {
		h.Before = "…" + strings.TrimLeft(h.Before, " ")
	}
	if to < len(text) {
		h.After = strings.TrimRight(h.After, " ") + "…"
	}
	return h, true
}

// said says whether a part is something the user or the model said, a
// match there worth more than one in a tool's output or the model's thoughts.
func said(p Part) bool {
	return p.Kind == "text" && (p.Role == "user" || p.Role == "assistant")
}

// searched says whether a part is read at all: not the context an agent
// sends before every request, nor an image.
func searched(p Part) bool {
	return p.Role != "system" && p.Kind != "context" && p.Kind != "image"
}

// rawWords are the needle's words an agent's file must hold byte for
// byte, every one of them on the line a part is read from. A word that
// may be JSON- or URL-escaped is left out, not looked for.
func rawWords(needle string) []string {
	var out []string
	for _, t := range needleTerms(needle) {
	words:
		for _, w := range strings.Fields(t) {
			for _, r := range w {
				if r < 0x20 || r == '"' || r == '\\' || r == '<' || r == '>' || r == '&' || r == 0x2028 || r == 0x2029 || r == utf8.RuneError {
					continue words
				}
				if r >= utf8.RuneSelf && !unicode.Is(unicode.Han, r) && !unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
					continue words
				}
			}
			for _, piece := range strings.FieldsFunc(w, urlEscaped) {
				if !slicesContains(out, piece) {
					out = append(out, piece)
				}
			}
		}
	}
	return out
}

func slicesContains(words []string, word string) bool {
	for _, w := range words {
		if w == word {
			return true
		}
	}
	return false
}

// urlEscaped says whether a URL may write r escaped: any ASCII but a
// letter, a digit and - _ . ~.
func urlEscaped(r rune) bool {
	return r < utf8.RuneSelf && !('a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' || strings.ContainsRune("-_.~", r))
}

// mayHold says whether one of the session files under path can hold needle
// at all, read as bytes in lowered chunks; a packed file or one not read
// says yes. Pica's shipped readers do not browse native files; this is for a
// caller that already owns a file and only wants to skip a certain miss.
func mayHold(ctx context.Context, path, needle string) bool {
	if !nativeReads() {
		return false
	}
	if needle == "" || packed(path) {
		return true
	}
	if strings.HasSuffix(path, ".zst") {
		f, err := os.Open(path)
		if err != nil {
			return true
		}
		defer f.Close()
		dec, err := zstd.NewReader(f, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(16<<20))
		if err != nil {
			return true
		}
		defer dec.Close()
		return containsFoldReader(ctx, io.LimitReader(dec, 32<<20), []byte(needle))
	}
	f, err := os.Open(path)
	if err != nil {
		return true
	}
	defer f.Close()
	return containsFoldReader(ctx, f, []byte(needle))
}

func containsFoldReader(ctx context.Context, r io.Reader, needle []byte) bool {
	keep := len(needle) - 1
	buf := make([]byte, 64<<10+keep)
	have := 0
	for {
		if ctx.Err() != nil {
			return true
		}
		n, err := io.ReadFull(r, buf[have:])
		have += n
		if containsFold(buf[:have], needle) {
			return true
		}
		if err != nil {
			return !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF)
		}
		copy(buf, buf[have-keep:have])
		have = keep
	}
}

func containsFold(b, needle []byte) bool {
	if len(needle) == 0 {
		return true
	}
	first := needle[0]
	upper := first
	if 'a' <= first && first <= 'z' {
		upper = first - 'a' + 'A'
	}
	for len(b) >= len(needle) {
		lim := b[:len(b)-len(needle)+1]
		i := bytesIndexByte(lim, first)
		if upper != first {
			ulim := lim
			if i >= 0 {
				ulim = lim[:i]
			}
			if k := bytesIndexByte(ulim, upper); k >= 0 {
				i = k
			}
		}
		if i < 0 {
			return false
		}
		if equalFoldASCII(b[i:i+len(needle)], needle) {
			return true
		}
		b = b[i+1:]
	}
	return false
}

func bytesIndexByte(b []byte, c byte) int {
	return bytes.IndexByte(b, c)
}

func equalFoldASCII(a, lower []byte) bool {
	for i, c := range a {
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lower[i] {
			return false
		}
	}
	return true
}

func rawNeedle(needle string) string {
	long := ""
	for _, w := range rawWords(needle) {
		if len(w) > len(long) {
			long = w
		}
	}
	return long
}

type matcher struct {
	needle string
	hit    Hit
	found  bool
}

func (m *matcher) add(p Part) bool {
	if !searched(p) {
		return true
	}
	if m.found && !said(p) {
		return true
	}
	h, ok := hitIn(p, m.needle)
	if !ok {
		return true
	}
	m.hit, m.found = h, true
	return !said(p)
}

func linesFile(s Session) bool {
	switch s.Agent {
	case "opencode", "zcode", "antigravity", "devin":
		return false
	case "cursor":
		return strings.HasSuffix(s.Path, ".jsonl")
	}
	return true
}

func typedPart(p Part) (Part, bool) {
	if p.Role != "user" || p.Kind != "text" {
		return Part{}, false
	}
	text := strings.TrimSpace(p.Text)
	if text == "" || strings.HasPrefix(text, "<") {
		return Part{}, false
	}
	return Part{Role: "user", Kind: "text", Text: text}, true
}

// SearchSession is a fixture-only helper: the shipped build offers no
// client-facing native history search.
func SearchSession(ctx context.Context, s Session, needle string) (Hit, bool, error) {
	return searchSession(ctx, s, needle, false)
}

func searchSession(ctx context.Context, s Session, needle string, typed bool) (Hit, bool, error) {
	if !Reads(s.Agent) {
		return Hit{}, false, ErrNotRead
	}
	if !HasTranscript(s.Agent) || s.Path == "" {
		return Hit{}, false, ErrNoTranscript
	}
	raw := rawNeedle(needle)
	if linesFile(s) && !mayHold(ctx, s.Path, raw) {
		return Hit{}, false, nil
	}
	var keep func([]byte) bool
	if raw != "" {
		var words [][]byte
		for _, w := range rawWords(needle) {
			words = append(words, []byte(w))
		}
		keep = func(b []byte) bool {
			for _, w := range words {
				if !containsFold(b, w) {
					return false
				}
			}
			return true
		}
	}
	m := matcher{needle: needle}
	err := readTranscriptOf(s, keep, func(_ bool, p Part) bool {
		if typed {
			q, ok := typedPart(p)
			if !ok {
				return ctx.Err() == nil
			}
			p = q
		}
		return ctx.Err() == nil && m.add(p)
	})
	if err == nil {
		err = ctx.Err()
	}
	return m.hit, m.found, err
}
