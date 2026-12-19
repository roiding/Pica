package gateway

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// searchAskingRequests are the three ways a client offers its provider's
// own web search, each for xiaomi's model: Codex's web_search on
// Responses, Claude Code's web_search_20250305 on Messages, and a Chat
// client's web_search_options.
func searchAskingRequests(model string) []struct{ name, path, body string } {
	return []struct{ name, path, body string }{
		{"Codex", "/v1/responses", `{"model":"` + model + `","stream":true,"store":false,"reasoning":{"effort":"medium"},"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}],
			"tools":[{"type":"function","name":"shell","description":"run","parameters":{"type":"object","properties":{}}},{"type":"web_search","external_web_access":false}]}`},
		{"Claude Code", "/v1/messages", `{"model":"` + model + `","max_tokens":100,"stream":true,"messages":[{"role":"user","content":"hi"}],
			"tools":[{"name":"Read","description":"read","input_schema":{"type":"object"}},{"type":"web_search_20250305","name":"web_search","max_uses":8}]}`},
		{"Chat", "/v1/chat/completions", `{"model":"` + model + `","stream":true,"messages":[{"role":"user","content":"hi"}],"web_search_options":{}}`},
	}
}

// A request that offers web search to a provider that declares no native
// search is refused 400, on the client's own API and through a
// translation: not sent with the tool dropped, and never answered by a
// search of magpie's own. Nothing reaches the provider.
func TestSearchOfferedWithoutNativeSearchIsRefused(t *testing.T) {
	srv, seen := relayOfEvery(t)
	fresh(t)
	if err := provider.Save(provider.Provider{ID: "xiaomi", Name: "Xiaomi MiMo", Key: "k",
		Chat: srv.URL + "/v1", Responses: srv.URL + "/v1", Anthropic: srv.URL,
		Models: []string{"mimo-v2.6-flash"}}); err != nil {
		t.Fatal(err)
	}
	for _, r := range searchAskingRequests("xiaomi/mimo-v2.6-flash") {
		t.Run(r.name, func(t *testing.T) {
			seen()
			code, body := post(t, r.path, r.body)
			if code != http.StatusBadRequest || !strings.Contains(body, "does not support web search") {
				t.Fatalf("%s: %d %s", r.name, code, body)
			}
			if paths, bodies := seen(); len(paths) != 0 || len(bodies) != 0 {
				t.Fatalf("%s: a refused search reached the provider: %v %v", r.name, paths, bodies)
			}
		})
	}
}

// The same three requests to providers that declare native search reach
// them on an API that runs the tool offered, and the search comes back as
// the client's. The declaration covers Responses' and Messages' search
// tools where the provider has those URLs, and Chat's web_search_options
// where Chat is its only API.
func TestSearchOfferedToADeclaredProviderSearches(t *testing.T) {
	srv, seen := relayOfEvery(t, true)
	for _, tc := range []struct {
		name, id string
		p        provider.Provider
		asks     []string
	}{
		{"Responses and Messages", "xiaomi", provider.Provider{Searches: true,
			Responses: srv.URL + "/v1", Anthropic: srv.URL}, []string{"Codex", "Claude Code"}},
		{"Chat alone", "chatty", provider.Provider{Searches: true, Chat: srv.URL + "/v1"}, []string{"Chat"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			p := tc.p
			p.ID, p.Name, p.Key, p.Models = tc.id, tc.id, "k", []string{"mimo-v2.6-flash"}
			if err := provider.Save(p); err != nil {
				t.Fatal(err)
			}
			for _, r := range searchAskingRequests(p.ID + "/mimo-v2.6-flash") {
				if !slices.Contains(tc.asks, r.name) {
					continue
				}
				t.Run(r.name, func(t *testing.T) {
					seen()
					code, body := post(t, r.path, r.body)
					if code != http.StatusOK || !strings.Contains(body, "searched") {
						t.Fatalf("%s: %d %s", r.name, code, body)
					}
					paths, bodies := seen()
					if len(paths) != 1 || len(bodies) != 1 {
						t.Fatalf("%s: the search was sent %v %v, want once", r.name, paths, bodies)
					}
				})
			}
		})
	}
}

// A provider said to search with Chat alone runs a client's search on that
// API, and the declaration reaches it as Chat's own web_search_options. A
// provider with an Anthropic or Responses URL too is offered the tool that
// API spells, so its declaration says nothing about Chat: its request is
// refused there rather than sent a search it doesn't run (#359).
func TestChatSearchDeclarationIsReadOnChatAlone(t *testing.T) {
	for _, tc := range []struct {
		name  string
		extra func(p *provider.Provider, url string)
		code  int
	}{
		{"Chat alone", func(*provider.Provider, string) {}, http.StatusOK},
		{"beside Messages", func(p *provider.Provider, url string) { p.Anthropic = url }, http.StatusBadRequest},
		{"beside Responses", func(p *provider.Provider, url string) { p.Responses = url + "/v1" }, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, seen := relayOfEvery(t)
			fresh(t)
			p := provider.Provider{ID: "relay", Name: "Relay", Key: "k", Chat: srv.URL + "/v1",
				Models: []string{"mimo-v2.6-flash"}, Searches: true}
			tc.extra(&p, srv.URL)
			if err := provider.Save(p); err != nil {
				t.Fatal(err)
			}
			code, body := post(t, "/v1/chat/completions", `{"model":"relay/mimo-v2.6-flash","stream":true,
				"messages":[{"role":"user","content":"hi"}],"web_search_options":{}}`)
			if code != tc.code {
				t.Fatalf("%d %s", code, body)
			}
			paths, bodies := seen()
			if tc.code != http.StatusOK {
				if !strings.Contains(body, "does not support web search") || len(paths) != 0 {
					t.Fatalf("%d %s; reached %v", code, body, paths)
				}
				return
			}
			if len(bodies) != 1 || !strings.Contains(bodies[0], `"web_search_options"`) || !strings.Contains(body, "searched") {
				t.Fatalf("the search didn't go as Chat's own: %v %s", bodies, body)
			}
		})
	}
}

// A compaction is a summary request, never a search: the web_search tool
// Codex offers every turn with makes it no search, so a relay that runs
// no search of its own is not refused a compaction for carrying it, and
// Pica runs no search of its own in its place. The trigger goes as Codex
// wrote it, as a compaction a relay carries does (#1099).
func TestCompactionOfferingSearchIsNotRefused(t *testing.T) {
	srv, seen := relayOfEvery(t)
	fresh(t)
	if err := provider.Save(provider.Provider{ID: "xiaomi", Name: "Xiaomi MiMo", Key: "k",
		Responses: srv.URL + "/v1", Models: []string{"mimo-v2.6-flash"}}); err != nil {
		t.Fatal(err)
	}
	seen()
	code, body := post(t, "/v1/responses", `{"model":"xiaomi/mimo-v2.6-flash","stream":true,"store":false,
		"tools":[{"type":"function","name":"shell","parameters":{"type":"object"}},{"type":"web_search"}],
		"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]},{"type":"compaction_trigger"}]}`)
	if code != http.StatusOK || !strings.Contains(body, "ok") {
		t.Fatalf("%d %s", code, body)
	}
	paths, bodies := seen()
	// the one request Codex made, to the relay, and nothing searched here
	if len(paths) != 1 || len(bodies) != 1 || !strings.Contains(bodies[0], `"compaction_trigger"`) {
		t.Fatalf("the compaction was sent %v %v", paths, bodies)
	}
}
