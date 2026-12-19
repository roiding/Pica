package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// searchingRelay is a fake relay of OpenAI's API that answers Codex's
// web.run at /v1/alpha/search and a turn at /v1/responses, and records
// what reached it.
type searchingRelay struct {
	*httptest.Server
	mu     sync.Mutex
	paths  []string
	bodies []map[string]any
	heads  []http.Header
	status int
}

func newSearchingRelay(t *testing.T) *searchingRelay {
	t.Helper()
	f := &searchingRelay{status: 200}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var q map[string]any
		json.Unmarshal(b, &q)
		f.mu.Lock()
		f.paths = append(f.paths, r.URL.Path)
		f.bodies = append(f.bodies, q)
		f.heads = append(f.heads, r.Header.Clone())
		status := f.status
		f.mu.Unlock()
		switch r.URL.Path {
		case "/v1/alpha/search":
			if status != 200 {
				http.Error(w, `{"error":"no search here"}`, status)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"encrypted_output":"relay-cipher","output":"OpenAI news from the relay","results":[{"type":"text_result","ref_id":"turn0search0","url":"https://example.com/r"}]}`)
		case "/v1/responses":
			if q["stream"] == true {
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"object\":\"response\",\"status\":\"in_progress\",\"model\":\"gpt-5.5\",\"output\":[]}}\n\n"+
					"event: response.output_item.done\ndata: {\"type\":\"response.output_item.done\",\"output_index\":0,\"item\":{\"type\":\"message\",\"id\":\"msg_1\",\"role\":\"assistant\",\"status\":\"completed\",\"content\":[{\"type\":\"output_text\",\"text\":\"Go 1.27.1 is out.\",\"annotations\":[]}]}}\n\n"+
					"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"object\":\"response\",\"status\":\"completed\",\"model\":\"gpt-5.5\",\"output\":[{\"type\":\"message\",\"id\":\"msg_1\",\"role\":\"assistant\",\"status\":\"completed\",\"content\":[{\"type\":\"output_text\",\"text\":\"Go 1.27.1 is out.\",\"annotations\":[]}]}],\"usage\":{\"input_tokens\":5,\"output_tokens\":5,\"total_tokens\":10}}}\n\n")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"id":"resp_1","object":"response","status":"completed","model":"gpt-5.5","output":[{"type":"web_search_call","id":"ws_1","status":"completed","action":{"type":"search","query":"go"}},{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Go 1.27.1 is out.","annotations":[]}]}],"usage":{"input_tokens":5,"output_tokens":5,"total_tokens":10}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *searchingRelay) reached() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.paths...)
}

func (f *searchingRelay) reset(status int) {
	f.mu.Lock()
	f.paths, f.bodies, f.heads, f.status = nil, nil, nil, status
	f.mu.Unlock()
}

// A relay that does not run web.run itself is told so: with no vendor
// route behind the model, the gateway never substitutes another model or
// a search API.
func TestCodexWebRunUnsupportedOnRelay(t *testing.T) {
	fresh(t)
	relay := newSearchingRelay(t)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "relay-k", Responses: relay.URL + "/v1", Models: []string{"gpt-5.5"}}); err != nil {
		t.Fatal(err)
	}
	h := New().Handler()
	for _, path := range []string{"/v1/alpha/search", CodexPath + "/alpha/search"} {
		relay.reset(200)
		got := readSearchReply(t, codexSearchPost(h, path, codexSearchBody("relay/gpt-5.5")))
		if !strings.Contains(got.Output, "does not support native web search") || got.EncryptedOutput != nil {
			t.Fatalf("%s: answered %+v", path, got)
		}
		if len(relay.reached()) != 0 {
			t.Fatalf("%s: unsupported search reached the relay: %v", path, relay.reached())
		}
	}
}

// A relay of OpenAI's API that runs Codex's web.run itself, set to search
// the web by itself, is sent web.run as Codex sent it and its answer is
// returned as it is. When the relay fails, the model is told in web.run's
// output with a 200 so the turn does not end; the gateway never searches
// in its place.
func TestCodexWebRunGoesToRelayThatSearches(t *testing.T) {
	fresh(t)
	relay := newSearchingRelay(t)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "relay-k", Responses: relay.URL + "/v1", Models: []string{"gpt-5.5"}, Searches: true}); err != nil {
		t.Fatal(err)
	}
	h := New().Handler()

	for _, path := range []string{"/v1/alpha/search", CodexPath + "/alpha/search"} {
		relay.reset(200)
		got := readSearchReply(t, codexSearchPost(h, path, codexSearchBody("relay/gpt-5.5")))
		if got.Output != "OpenAI news from the relay" || got.EncryptedOutput == nil || *got.EncryptedOutput != "relay-cipher" || len(got.Results) != 1 {
			t.Fatalf("%s: answered %+v", path, got)
		}
		if p := relay.reached(); len(p) != 1 || p[0] != "/v1/alpha/search" {
			t.Fatalf("%s: relay reached %v", path, p)
		}
		q, hd := relay.bodies[0], relay.heads[0]
		cmds, _ := q["commands"].(map[string]any)
		if q["model"] != "gpt-5.5" || q["id"] != "search-session" || cmds["open"] == nil || cmds["search_query"] == nil || q["settings"] == nil || q["max_output_tokens"] != float64(2500) {
			t.Fatalf("%s: body %v", path, q)
		}
		if hd.Get("Authorization") != "Bearer relay-k" || hd.Get("x-openai-actor-authorization") != "" ||
			hd.Get("x-codex-turn-metadata") != `{"turn_id":"t1"}` || hd.Get("originator") != "codex_exec" {
			t.Fatalf("%s: headers %v", path, hd)
		}
	}

	relay.reset(404)
	got := readSearchReply(t, codexSearchPost(h, "/v1/alpha/search", codexSearchBody("relay/gpt-5.5")))
	if !strings.Contains(got.Output, "Relay's native web search failed") || !strings.Contains(got.Output, "404") ||
		!strings.Contains(got.Output, "does not support native web search") || got.EncryptedOutput != nil {
		t.Fatalf("relay failing: %+v", got)
	}
	if p := relay.reached(); len(p) != 1 || p[0] != "/v1/alpha/search" {
		t.Fatalf("relay failing reached %v", p)
	}
}

// In a routing group the switch is the leading member's: a group led by a
// relay that searches sends web.run to it, while one led by a provider
// that doesn't gets the unsupported-search reply even if a later member
// searches.
func TestCodexWebRunInGroupFollowsLeadingMember(t *testing.T) {
	fresh(t)
	relay := newSearchingRelay(t)
	other := newSearchingRelay(t)
	for _, p := range []provider.Provider{
		{ID: "relay", Name: "Relay", Key: "relay-k", Responses: relay.URL + "/v1", Models: []string{"gpt-5.5"}, Searches: true},
		{ID: "plain", Name: "Plain", Key: "plain-k", Responses: other.URL + "/v1", Models: []string{"gpt-5.5"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	h := New().Handler()
	group := func(members ...string) {
		t.Helper()
		if err := provider.SaveGroup(provider.Group{ID: "g", Name: "G", Members: members, Routing: provider.Ordered}); err != nil {
			t.Fatal(err)
		}
	}

	group("relay/gpt-5.5", "plain/gpt-5.5")
	relay.reset(200)
	other.reset(200)
	got := readSearchReply(t, codexSearchPost(h, "/v1/alpha/search", codexSearchBody("group/g")))
	if got.Output != "OpenAI news from the relay" || len(relay.reached()) != 1 || len(other.reached()) != 0 {
		t.Fatalf("relay first: %+v, relay %v, plain %v", got, relay.reached(), other.reached())
	}
	if relay.bodies[0]["model"] != "gpt-5.5" {
		t.Fatalf("relay asked for %v", relay.bodies[0]["model"])
	}

	relay.reset(200)
	other.reset(200)
	group("plain/gpt-5.5", "relay/gpt-5.5")
	got = readSearchReply(t, codexSearchPost(h, "/v1/alpha/search", codexSearchBody("group/g")))
	if !strings.Contains(got.Output, "does not support native web search") || got.EncryptedOutput != nil ||
		len(relay.reached()) != 0 || len(other.reached()) != 0 {
		t.Fatalf("plain first: %+v, relay %v, plain %v", got, relay.reached(), other.reached())
	}
}

// A web_search tool reaches a provider that runs web search itself as the
// client sent it. A relay that does not search natively is refused before
// the turn reaches it; the gateway does not substitute its own search.
func TestResponsesWebSearchToolToRelayThatSearches(t *testing.T) {
	fresh(t)
	relay := newSearchingRelay(t)
	body := `{"model":"relay/gpt-5.5","stream":false,"input":[{"role":"user","content":[{"type":"input_text","text":"What is the latest Go release?"}]}],"tools":[{"type":"web_search","external_web_access":true}]}`
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "relay-k", Responses: relay.URL + "/v1", Models: []string{"gpt-5.5"}, Searches: true}); err != nil {
		t.Fatal(err)
	}
	relay.reset(200)
	rec := httptest.NewRecorder()
	New().Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body)))
	if rec.Code != 200 || len(relay.bodies) == 0 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	tools, _ := relay.bodies[0]["tools"].([]any)
	found := false
	for _, tool := range tools {
		if m, _ := tool.(map[string]any); m["type"] == "web_search" {
			found = true
		}
	}
	if !found {
		t.Fatalf("native relay was sent no web_search: %v", relay.bodies[0]["tools"])
	}

	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "relay-k", Responses: relay.URL + "/v1", Models: []string{"gpt-5.5"}}); err != nil {
		t.Fatal(err)
	}
	for _, stream := range []string{"false", "true"} {
		body := `{"model":"relay/gpt-5.5","stream":` + stream + `,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"latest news"}]}],"tools":[{"type":"web_search"}]}`
		relay.reset(200)
		rec = httptest.NewRecorder()
		New().Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "does not support web search") {
			t.Fatalf("unsupported relay stream=%s: %d %s", stream, rec.Code, rec.Body.String())
		}
		if len(relay.reached()) != 0 {
			t.Fatalf("unsupported stream=%s web search reached the relay: %v", stream, relay.reached())
		}
	}
}
