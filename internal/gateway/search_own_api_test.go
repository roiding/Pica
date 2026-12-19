package gateway

import (
	"net/http"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// A request that offers web search reaches a provider that declares native
// search on the API it was sent to. Without that declaration it is refused
// rather than translated, having the search tool dropped, or answered by a
// search of magpie's own. Chat's web_search_options is a passthrough-only
// signal: a translated request has already built a native search tool.
func TestSearchOfferedWithoutNativeSearchIsRefused(t *testing.T) {
	for _, searches := range []bool{false, true} {
		name := "not declared"
		if searches {
			name = "declared"
		}
		t.Run(name, func(t *testing.T) {
			srv, seen := relayOfEvery(t, searches)
			fresh(t)
			p := provider.Provider{ID: "xiaomi", Name: "Xiaomi MiMo", Key: "k",
				Chat: srv.URL + "/v1", Responses: srv.URL + "/v1", Anthropic: srv.URL,
				Models: []string{"mimo-v2.6-flash"}}
			model := p.ID + "/mimo-v2.6-flash"
			if searches {
				searchesOn(t, provider.Responses, srv.URL)
				searchesOn(t, provider.Anthropic, srv.URL)
				p.Searches = true
			}
			if err := provider.Save(p); err != nil {
				t.Fatal(err)
			}
			for _, r := range []struct {
				name, path, body string
				search           bool
			}{
				{"Codex", "/v1/responses", `{"model":"` + model + `","stream":true,"store":false,"reasoning":{"effort":"medium"},"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}],
					"tools":[{"type":"function","name":"shell","description":"run","parameters":{"type":"object","properties":{}}},{"type":"web_search","external_web_access":false}]}`, true},
				{"Claude Code", "/v1/messages", `{"model":"` + model + `","max_tokens":100,"stream":true,"messages":[{"role":"user","content":"hi"}],
					"tools":[{"name":"Read","description":"read","input_schema":{"type":"object"}},{"type":"web_search_20250305","name":"web_search","max_uses":8}]}`, true},
				{"Chat", "/v1/chat/completions", `{"model":"` + model + `","stream":true,"messages":[{"role":"user","content":"hi"}]}`},
			} {
				t.Run(r.name, func(t *testing.T) {
					seen()
					code, body := post(t, r.path, r.body)
					if r.search {
						if code != http.StatusOK || !strings.Contains(body, "searched") {
							t.Fatalf("%s: %d %s", r.name, code, body)
						}
						if paths, bodies := seen(); len(paths) == 0 || len(bodies) == 0 {
							t.Fatalf("%s: declared search did not reach the provider: %v %v", r.name, paths, bodies)
						}
						return
					}
					if code != http.StatusOK || !strings.Contains(body, "ok") {
						t.Fatalf("%s: %d %s", r.name, code, body)
					}
					if paths, _ := seen(); len(paths) != 1 || paths[0] != "/v1/chat/completions" {
						t.Fatalf("%s: Chat request went to %v", r.name, paths)
					}
				})
			}
		})
	}
}
