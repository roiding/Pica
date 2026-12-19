package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// citedBlock is a text block of an Anthropic reply, with its citations.
type citedBlock struct {
	Text      string
	Citations []map[string]any
}

// textBlocksOf are an Anthropic reply's text blocks, from its stream or
// its body, and the types of all its blocks in order.
func textBlocksOf(t *testing.T, body string, stream bool) ([]citedBlock, []string) {
	t.Helper()
	var blocks []citedBlock
	var types []string
	if !stream {
		var out struct {
			Content []struct {
				Type      string           `json:"type"`
				Text      string           `json:"text"`
				Citations []map[string]any `json:"citations"`
			} `json:"content"`
		}
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatalf("%v: %s", err, body)
		}
		for _, c := range out.Content {
			types = append(types, c.Type)
			if c.Type == "text" {
				blocks = append(blocks, citedBlock{c.Text, c.Citations})
			}
		}
		return blocks, types
	}
	at := map[float64]int{} // a stream's block index, to its text block
	for _, ev := range events(body) {
		switch ev["type"] {
		case "content_block_start":
			b := ev["content_block"].(map[string]any)
			types = append(types, b["type"].(string))
			if b["type"] == "text" {
				at[ev["index"].(float64)] = len(blocks)
				blocks = append(blocks, citedBlock{})
			}
		case "content_block_delta":
			i, ok := at[ev["index"].(float64)]
			if !ok {
				continue
			}
			d := ev["delta"].(map[string]any)
			switch d["type"] {
			case "text_delta":
				blocks[i].Text += d["text"].(string)
			case "citations_delta":
				// a citation comes before the text it is for, as
				// Anthropic's stream sends it
				if blocks[i].Text != "" {
					t.Fatalf("citation after the block's text: %s", body)
				}
				blocks[i].Citations = append(blocks[i].Citations, d["citation"].(map[string]any))
			}
		}
	}
	return blocks, types
}

// The pages a search found are cited in the answer's text as Anthropic's
// own web search cites them (H20 on Discord: text blocks came back with no
// citations): each line naming a page's URL is a text block whose citations
// are web_search_result_location entries, the lines between them a block
// with none, streamed or not.
func TestSearchCitedAsAnthropics(t *testing.T) {
	hits := []Hit{
		{Title: "Go downloads", URL: "https://go.dev/dl/", PageAge: "1 day ago",
			Cited: "go1.27.1 (released 2026-10-01) includes security fixes."},
		{Title: "Release History", URL: "https://go.dev/doc/devel/release"},
	}
	dl := map[string]any{"type": "web_search_result_location", "url": "https://go.dev/dl/", "title": "Go downloads",
		"encrypted_index": "", "cited_text": "go1.27.1 (released 2026-10-01) includes security fixes."}
	release := map[string]any{"type": "web_search_result_location", "url": "https://go.dev/doc/devel/release", "title": "Release History",
		"encrypted_index": "", "cited_text": ""}
	want := []citedBlock{
		{Text: "Let me check."},
		{Text: "Go 1.27.1 is out ([Go downloads](https://go.dev/dl/)).\n", Citations: []map[string]any{dl}},
		{Text: "It fixes bugs; see https://example.com/notes.\n"},
		{Text: "\n- History: https://go.dev/doc/devel/release。", Citations: []map[string]any{release}},
	}
	chunks := []string{
		"Go 1.27.1 is out ([Go downloads](https://go.d",
		"ev/dl/)).\nIt fixes bugs; see https://example.com/notes.\n\n- History: https://go.dev/doc/devel/release",
		"。",
	}
	for _, stream := range []bool{true, false} {
		t.Run(map[bool]string{true: "stream", false: "body"}[stream], func(t *testing.T) {
			var raw string
			if stream {
				rec := httptest.NewRecorder()
				e := &anthropicEncoder{w: newSSEWriter(rec), model: "m"}
				e.event(Event{Kind: KText, Text: "Let me check."})
				e.event(Event{Kind: KSearch, Text: "latest go", Hits: hits})
				for _, c := range chunks {
					e.event(Event{Kind: KText, Text: c})
				}
				e.finish()
				raw = rec.Body.String()
			} else {
				raw = string(renderAnthropic(Result{Parts: []Part{
					{Kind: Text, Text: "Let me check."},
					{Kind: Search, Text: "latest go", Hits: hits},
					{Kind: Text, Text: strings.Join(chunks, "")},
				}}, "m"))
			}
			blocks, types := textBlocksOf(t, raw, stream)
			if !reflect.DeepEqual(types, []string{"text", "server_tool_use", "web_search_tool_result", "text", "text", "text"}) {
				t.Fatalf("blocks %v\n%s", types, raw)
			}
			if !reflect.DeepEqual(blocks, want) {
				t.Fatalf("text blocks\n got %#v\nwant %#v\n%s", blocks, want, raw)
			}
		})
	}
}

// A reply with no search in it is said as before: one text block, no
// citations, though it names an address.
func TestNoSearchNoCitations(t *testing.T) {
	text := "See https://go.dev/dl/.\nAnd more.\n"
	var out struct {
		Content []map[string]any `json:"content"`
	}
	json.Unmarshal(renderAnthropic(Result{Parts: []Part{{Kind: Text, Text: text}}}, "m"), &out)
	if !reflect.DeepEqual(out.Content, []map[string]any{{"type": "text", "text": text}}) {
		t.Fatalf("%v", out.Content)
	}
	rec := httptest.NewRecorder()
	e := &anthropicEncoder{w: newSSEWriter(rec), model: "m"}
	e.event(Event{Kind: KText, Text: "See https://go.dev/dl/."})
	e.event(Event{Kind: KText, Text: "\nAnd more.\n"})
	e.finish()
	blocks, _ := textBlocksOf(t, rec.Body.String(), true)
	if !reflect.DeepEqual(blocks, []citedBlock{{Text: text}}) || strings.Contains(rec.Body.String(), "citation") {
		t.Fatalf("%#v\n%s", blocks, rec.Body.String())
	}
}

// A URL is cited only whole: a longer path, a query or another host is
// not the page found.
func TestCitesOnlyTheWholeURL(t *testing.T) {
	hits := []Hit{{Title: "A", URL: "https://x.dev/a/"}, {Title: "B", URL: "https://x.dev/b"}}
	for line, want := range map[string][]string{
		"https://x.dev/a":                      {"https://x.dev/a/"},
		"(https://x.dev/a/), https://x.dev/b.": {"https://x.dev/a/", "https://x.dev/b"},
		"**https://x.dev/b**":                  {"https://x.dev/b"},
		"https://x.dev/b then https://x.dev/a": {"https://x.dev/b", "https://x.dev/a/"},
		"https://x.dev/a.html":                 nil,
		"https://x.dev/bb":                     nil,
		"https://x.dev/b?q=1":                  nil,
		"https://x.dev/b_c":                    nil,
		"no address":                           nil,
	} {
		var got []string
		for _, c := range citesOf(line, hits) {
			got = append(got, c["url"].(string))
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q cites %v, want %v", line, got, want)
		}
	}
}
