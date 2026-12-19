package gateway

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// aiStudioGrounded is a Gemini API stream that searched with googleSearch:
// Google's grounding example's shape (ai.google.dev/gemini-api/docs/
// google-search), webSearchQueries, groundingChunks and groundingSupports
// with the answer.
var aiStudioGrounded = sse(
	`data: {"candidates":[{"content":{"parts":[{"text":"Spain won Euro 2024, defeating England 2-1 in the final."}],"role":"model"},"index":0}],"modelVersion":"gemini-2.5-flash"}`,
	`data: {"candidates":[{"content":{"parts":[{"text":" This victory marks Spain's record fourth European Championship title."}],"role":"model"},"finishReason":"STOP","index":0,"groundingMetadata":{"webSearchQueries":["UEFA Euro 2024 winner","who won euro 2024"],"searchEntryPoint":{"renderedContent":"<!-- HTML and CSS for the search widget -->"},"groundingChunks":[{"web":{"uri":"https://vertexaisearch.cloud.google.com/grounding-api-redirect/aljazeera","title":"aljazeera.com"}},{"web":{"uri":"https://vertexaisearch.cloud.google.com/grounding-api-redirect/uefa","title":"uefa.com"}}],"groundingSupports":[{"segment":{"startIndex":0,"endIndex":56,"text":"Spain won Euro 2024, defeating England 2-1 in the final."},"groundingChunkIndices":[0]}]}}],"usageMetadata":{"promptTokenCount":12,"candidatesTokenCount":30,"totalTokenCount":42},"modelVersion":"gemini-2.5-flash"}`,
)

type aiStudioCall struct {
	url, key, auth string
	body           []byte
}

// aiStudio saves the Google Gemini preset with an AI Studio key and gives
// a server whose client answers for generativelanguage.googleapis.com:
// the Gemini API with aiStudioGrounded and anything else with a 404 the
// test fails on.
func aiStudio(t *testing.T) (*Server, func() []aiStudioCall) {
	t.Helper()
	fresh(t)
	if err := provider.Save(provider.Provider{ID: "google", Name: "Google Gemini", Preset: "google",
		Chat: provider.AIStudioChat, Key: "AIza-k", Models: []string{"gemini-2.5-flash"}}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var calls []aiStudioCall
	s := New()
	s.client = &http.Client{Transport: countTransport(func(r *http.Request) (*http.Response, error) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		mu.Lock()
		calls = append(calls, aiStudioCall{r.URL.String(), r.Header.Get("x-goog-api-key"), r.Header.Get("Authorization"), b})
		mu.Unlock()
		reply := func(ct, body string) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {ct}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		}
		switch {
		case r.URL.Host != "generativelanguage.googleapis.com":
		case strings.HasPrefix(r.URL.Path, "/v1beta/models/") && strings.HasSuffix(r.URL.Path, ":streamGenerateContent"):
			return reply("text/event-stream", aiStudioGrounded)
		}
		t.Errorf("asked %s %s", r.Method, r.URL)
		return &http.Response{StatusCode: 404, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
	})}
	return s, func() []aiStudioCall {
		mu.Lock()
		defer mu.Unlock()
		return append([]aiStudioCall(nil), calls...)
	}
}

func geminiCalls(calls []aiStudioCall) []aiStudioCall {
	var out []aiStudioCall
	for _, c := range calls {
		if strings.Contains(c.url, "/v1beta/models/") {
			out = append(out, c)
		}
	}
	return out
}

func checkGoogleSearch(t *testing.T, what string, c aiStudioCall) {
	t.Helper()
	if c.url != "https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-flash:streamGenerateContent?alt=sse" {
		t.Errorf("%s: asked %s", what, c.url)
	}
	if c.key != "AIza-k" || c.auth != "" {
		t.Errorf("%s: signed key=%q auth=%q", what, c.key, c.auth)
	}
	if tools := gjson.GetBytes(c.body, "tools").Raw; tools != `[{"googleSearch":{}}]` {
		t.Errorf("%s: tools %s", what, tools)
	}
}

// A web search on an AI Studio key, with no tools of the client's own
// (Claude Code's WebSearch), is Gemini's googleSearch on the user's own key
// and credit, at AI Studio's Gemini API, and what it found comes back as
// the client's search result (cocoasoda on Discord).
func TestAIStudioKeySearchesByGoogleSearch(t *testing.T) {
	s, calls := aiStudio(t)
	code, _, raw, _ := request(t, s, "POST", "/v1/messages", "application/json",
		`{"model":"google/gemini-2.5-flash","max_tokens":1024,"messages":[{"role":"user","content":"Perform a web search for the query: who won euro 2024"}],"tools":[{"type":"web_search_20250305","name":"web_search","max_uses":8}]}`)
	body := string(raw)
	if code != 200 || !strings.Contains(body, "Spain won Euro 2024") {
		t.Fatalf("messages: %d %s", code, body)
	}
	if !strings.Contains(body, `"web_search_tool_result"`) || !strings.Contains(body, "aljazeera.com") || !strings.Contains(body, "grounding-api-redirect/uefa") {
		t.Errorf("the search isn't in the reply: %s", body)
	}
	gem := geminiCalls(calls())
	if len(gem) != 1 || len(calls()) != 1 {
		t.Fatalf("calls %d, Gemini %d", len(calls()), len(gem))
	}
	checkGoogleSearch(t, "search", gem[0])
	if !strings.Contains(gjson.GetBytes(gem[0].body, "contents").Raw, "who won euro 2024") {
		t.Errorf("contents %s", gem[0].body)
	}
}

// A Gemini client's own request (Gemini CLI) with googleSearch goes to AI
// Studio's Gemini API as it is, tools and all.
func TestAIStudioKeyRelaysGeminiClient(t *testing.T) {
	s, calls := aiStudio(t)
	code, _, raw, _ := request(t, s, "POST", "/v1beta/models/google/gemini-2.5-flash:streamGenerateContent?alt=sse", "application/json",
		`{"contents":[{"role":"user","parts":[{"text":"Who won the euro 2024?"}]}],"tools":[{"googleSearch":{}}]}`)
	if code != 200 || !strings.Contains(string(raw), "Spain won Euro 2024") || !strings.Contains(string(raw), "groundingMetadata") {
		t.Fatalf("gemini stream: %d %s", code, raw)
	}
	gem := geminiCalls(calls())
	if len(gem) != 1 || len(calls()) != 1 {
		t.Fatalf("calls %+v", calls())
	}
	checkGoogleSearch(t, "relay", gem[0])
}

// Only an AI Studio key's own Gemini API searches this way: a Google
// sign-in, Vertex, a relay's Gemini URL and an image model keep what they
// did.
func TestGeminiKeySearchesScope(t *testing.T) {
	plain := &Request{WebSearch: true, Messages: []Message{{Role: "user", Parts: []Part{{Kind: Text, Text: "news?"}}}}}
	tools := &Request{WebSearch: true, Messages: plain.Messages, Tools: []Tool{{Name: "bash"}}}
	none := &Request{WebSearch: true, Messages: plain.Messages, Tools: tools.Tools, ToolChoice: "none"}
	studio := provider.Provider{ID: "google", Chat: provider.AIStudioChat, Gemini: provider.AIStudioGemini, Key: "k"}
	if !geminiKeySearches(studio) {
		t.Fatal("an AI Studio key doesn't search by its Gemini API")
	}
	if !searchesFor(studio, provider.Gemini, "gemini-2.5-flash", plain) || !searchesFor(studio, provider.Gemini, "gemini-2.5-flash", none) {
		t.Error("an AI Studio key without tools doesn't search by googleSearch")
	}
	if searchesFor(studio, provider.Gemini, "gemini-2.5-flash", tools) {
		t.Error("an AI Studio key with function tools is said to search by googleSearch, which would be dropped")
	}
	if searchesFor(studio, provider.Gemini, "gemini-2.5-flash-image", plain) || searchesFor(studio, provider.Chat, "gemini-2.5-flash", plain) {
		t.Error("an image model, or AI Studio's Chat, is said to search by itself")
	}
	relay := provider.Provider{ID: "relay", Gemini: "https://relay.example/v1beta", Key: "k"}
	if geminiKeySearches(relay) {
		t.Error("a relay's Gemini URL searches by googleSearch")
	}
	signin := provider.Provider{ID: "antigravity", Account: &provider.Account{Agent: "antigravity", User: "u"}, Gemini: provider.AIStudioGemini}
	if geminiKeySearches(signin) {
		t.Error("a Google sign-in is taken for an AI Studio key")
	}
}
