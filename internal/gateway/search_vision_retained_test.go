package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// codexSearchBody is the SearchRequest Codex's web.run sends.
func codexSearchBody(model string) string {
	return `{"id":"search-session","model":"` + model + `","input":[{"type":"message","id":"msg_search","role":"user","content":[{"type":"input_text","text":"find this"},{"type":"input_image","image_url":"https://example.com/image.png"}]}],"commands":{"search_query":[{"q":"OpenAI news","recency":7,"domains":["openai.com"]}],"open":[{"ref_id":"https://openai.com","lineno":12}]},"settings":{"user_location":{"type":"approximate","country":"US","city":"San Francisco"},"search_context_size":"low","filters":{"allowed_domains":["openai.com"],"blocked_domains":["example.com"]},"image_settings":{"max_results":4,"caption":true},"allowed_callers":["direct"],"external_web_access":true},"max_output_tokens":2500}`
}

// codexSearchPost sends a search as Codex sends it to its provider.
func codexSearchPost(h http.Handler, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer magpie")
	r.Header.Set("x-openai-actor-authorization", "magpie")
	r.Header.Set("x-codex-turn-metadata", `{"turn_id":"t1"}`)
	r.Header.Set("originator", "codex_exec")
	r.Header.Set("User-Agent", "codex_exec/0.162.1 (Linux 6.8; x86_64)")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

type searchReply struct {
	EncryptedOutput *string `json:"encrypted_output"`
	Output          string  `json:"output"`
	Results         []any   `json:"results"`
}

func readSearchReply(t *testing.T, w *httptest.ResponseRecorder) searchReply {
	t.Helper()
	var v searchReply
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &v) != nil {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	return v
}

// Volcengine Ark's Responses API runs web_search on every preset region;
// its Chat and Anthropic APIs don't. BytePlus ModelArk doesn't run it.
func TestArkSearchesOnResponses(t *testing.T) {
	pre, err := provider.FromPreset("volcengine")
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(provider.Presets(), func(d provider.PresetDef) bool { return d.ID == "volcengine" })
	if i < 0 || len(provider.Presets()[i].Regions) == 0 {
		t.Fatal("Volcengine Ark's preset has no regions")
	}
	for _, r := range provider.Presets()[i].Regions {
		if r.Responses == "" {
			continue
		}
		p := pre
		p.Chat, p.Responses, p.Anthropic = r.Chat, r.Responses, r.Anthropic
		if !searchesItself(p, provider.Responses) {
			t.Errorf("Ark's %s doesn't search by itself on its Responses API (%s)", r.ID, r.Responses)
		}
		for _, proto := range []provider.Protocol{provider.Chat, provider.Anthropic} {
			if searchesItself(p, proto) {
				t.Errorf("Ark's %s searches by itself on %s", r.ID, proto)
			}
		}
	}
	if searchesItself(provider.Provider{ID: "byteplus", Responses: "https://ark.ap-southeast.bytepluses.com/api/v3"}, provider.Responses) {
		t.Error("BytePlus ModelArk searches by itself")
	}
}

// Codex's web.run on a ChatGPT account's model goes to the ChatGPT
// backend's search on the account's sign-in, the model as the backend
// knows it, and the rest of the request as it came. An account out of its
// allowance passes it to the next, and the backend's answer goes back as
// it is. Both the /v1 route and CodexPath's route reach it.
func TestCodexWebRunSearchesOnChatGPTAccount(t *testing.T) {
	for _, tc := range []struct{ name, path string }{
		{"v1", "/v1/alpha/search"},
		{"CodexPath", CodexPath + "/alpha/search"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			codexSignedIn(t, "spare@example.com")
			var mu sync.Mutex
			var paths, tried []string
			var heads []http.Header
			var bodies []map[string]any
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				var q map[string]any
				json.Unmarshal(b, &q)
				mu.Lock()
				paths = append(paths, r.URL.Path)
				tried = append(tried, r.Header.Get("chatgpt-account-id"))
				heads = append(heads, r.Header.Clone())
				bodies = append(bodies, q)
				mu.Unlock()
				if r.Header.Get("chatgpt-account-id") == "acct-1" {
					w.WriteHeader(http.StatusTooManyRequests)
					io.WriteString(w, `{"error":{"type":"usage_limit_reached","message":"The usage limit has been reached"}}`)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, `{"encrypted_output":"ciphertext","output":"OpenAI news from acct-2","results":[{"type":"text_result","ref_id":"turn0search0","url":"https://example.com/result"}]}`)
			}))
			t.Cleanup(up.Close)
			was := provider.CodexBase
			provider.CodexBase = up.URL + "/backend-api/codex"
			t.Cleanup(func() { provider.CodexBase = was })

			h := New().Handler()
			got := readSearchReply(t, codexSearchPost(h, tc.path, codexSearchBody("codex/gpt-5.5")))
			if got.Output != "OpenAI news from acct-2" || got.EncryptedOutput == nil || *got.EncryptedOutput != "ciphertext" || len(got.Results) != 1 {
				t.Fatalf("answered %+v", got)
			}
			if strings.Join(tried, ",") != "acct-1,acct-2" {
				t.Fatalf("accounts asked %v", tried)
			}
			for i, hd := range heads {
				if paths[i] != "/backend-api/codex/alpha/search" {
					t.Fatalf("went to %s", paths[i])
				}
				if a := hd.Get("Authorization"); a == "" || a == "Bearer magpie" || hd.Get("x-openai-actor-authorization") != "" {
					t.Fatalf("magpie's own token or actor header went on: %v", hd)
				}
				if hd.Get("x-codex-turn-metadata") != `{"turn_id":"t1"}` || hd.Get("originator") != "codex_cli_rs" || hd.Get("Accept") == "text/event-stream" {
					t.Fatalf("headers %v", hd)
				}
				q := bodies[i]
				cmds, _ := q["commands"].(map[string]any)
				if q["model"] != "gpt-5.5" || q["id"] != "search-session" || cmds["open"] == nil || q["settings"] == nil || q["max_output_tokens"] != float64(2500) {
					t.Fatalf("body %v", q)
				}
			}
		})
	}
}

type refusingImageUp struct {
	name         string
	sees         bool
	refusal      string
	refuseAlways bool
	mu           sync.Mutex
	request      int
}

func (u *refusingImageUp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	u.mu.Lock()
	u.request++
	u.mu.Unlock()
	if !u.sees && (u.refuseAlways || strings.Contains(string(body), "data:image/")) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, cmpOr(u.refusal, catpawImageRefusal))
		return
	}
	if strings.Contains(string(body), `"stream":true`) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(
			`data: {"id":"x","choices":[{"index":0,"delta":{"role":"assistant","content":"from `+u.name+`"}}]}`,
			`data: {"id":"x","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`,
			`data: [DONE]`,
		))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"id":"x","choices":[{"index":0,"message":{"role":"assistant","content":"from `+u.name+`"},"finish_reason":"stop"}]}`)
}

func (u *refusingImageUp) asked() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.request
}

func saveImageRoute(t *testing.T, id, model string, sees bool) *refusingImageUp {
	t.Helper()
	up := &refusingImageUp{name: id, sees: sees}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	p := provider.Provider{ID: id, Name: id, Chat: srv.URL + "/v1", Key: "k", Models: []string{model}}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive(id, p.Chat, []catalog.Model{{ID: model, Images: true, ImageInput: imageInputBool(true)}}); err != nil {
		t.Fatal(err)
	}
	return up
}

func saveImageGroup(t *testing.T, members ...string) {
	t.Helper()
	if err := provider.SaveGroup(provider.Group{ID: "g", Name: "G", Members: members, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}
}

func imageAttemptRested(tries []Try) bool {
	return len(tries) > 0 && tries[0].Rest != nil && tries[0].Rest.By != "off"
}

func TestGroupMemberThatRefusesAnImageGoesToTheNext(t *testing.T) {
	fresh(t)
	first := saveImageRoute(t, "first", "one", false)
	second := saveImageRoute(t, "second", "two", true)
	saveImageGroup(t, "first/one", "second/two")
	s := New()
	rec := blindAsk(s, "/v1/responses", codexImage("group/g"))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "from second") || first.asked() != 1 || second.asked() != 1 {
		t.Fatalf("%d %s (first %d, second %d)", rec.Code, rec.Body.String(), first.asked(), second.asked())
	}
	if tries := lastRoute(s).Tries; len(tries) != 2 || imageAttemptRested(tries) {
		t.Fatalf("the member that refused the image rested: %+v", tries)
	}
	rec = blindAsk(s, "/v1/chat/completions", `{"model":"group/g","messages":[{"role":"user","content":"hello"}]}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "from first") || first.asked() != 2 || second.asked() != 1 {
		t.Fatalf("a text turn after the refusal: %d %s (first %d, second %d)", rec.Code, rec.Body.String(), first.asked(), second.asked())
	}
}

// A 400 about the request itself still ends the group at the member that
// gave it, image or none: only a refusal of the image moves on, and only
// when the try carried one.
func TestImageRefusalMovesOnOnlyForAnImage(t *testing.T) {
	for _, tc := range []struct {
		name, path, body, refusal, want string
		refusalIsImage                  bool
	}{
		{
			name:    "a bad request with an image",
			path:    "/v1/responses",
			body:    codexImage("group/g"),
			refusal: `{"error":{"message":"messages: field required"}}`,
			want:    "messages: field required",
		},
		{
			name:           "an image refusal's words with no image",
			path:           "/v1/chat/completions",
			body:           `{"model":"group/g","messages":[{"role":"user","content":"hello"}]}`,
			refusal:        catpawImageRefusal,
			want:           "cannot take images",
			refusalIsImage: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			first := saveImageRoute(t, "first", "one", false)
			second := saveImageRoute(t, "second", "two", true)
			first.refusal, first.refuseAlways = tc.refusal, true
			saveImageGroup(t, "first/one", "second/two")
			s := New()
			rec := blindAsk(s, tc.path, tc.body)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), tc.want) {
				t.Fatalf("%d %s (first %d, second %d): want the 400, the next member not asked", rec.Code, rec.Body.String(), first.asked(), second.asked())
			}
			if first.asked() != 1 || second.asked() != 0 {
				t.Fatalf("first %d, second %d: want the member that refused alone asked", first.asked(), second.asked())
			}
			if tries := lastRoute(s).Tries; len(tries) != 1 {
				t.Fatalf("candidate switched on a request that shouldn't: %+v", tries)
			}
			if tc.refusalIsImage && !imageRefused(http.StatusBadRequest, []byte(tc.refusal)) {
				t.Fatalf("the refusal was not an image refusal: %s", tc.refusal)
			}
		})
	}
}

// A lone member that turns an image away ends the turn with the vendor's
// words and doesn't rest: the next text turn is its own again. Pica does
// not describe the image for another model or keep a cross-request cache
// of the refusal.
func TestLoneMemberThatRefusesAnImageDoesntRest(t *testing.T) {
	fresh(t)
	solo := saveImageRoute(t, "solo", "only", false)
	saveImageGroup(t, "solo/only")
	s := New()
	rec := blindAsk(s, "/v1/responses", codexImage("group/g"))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "cannot take images") || solo.asked() != 1 {
		t.Fatalf("the image: %d %s (solo asked %d)", rec.Code, rec.Body.String(), solo.asked())
	}
	if tries := lastRoute(s).Tries; len(tries) != 1 || imageAttemptRested(tries) {
		t.Fatalf("the lone member that refused the image rested: %+v", tries)
	}
	rec = blindAsk(s, "/v1/chat/completions", `{"model":"group/g","messages":[{"role":"user","content":"hello"}]}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "from solo") || solo.asked() != 2 {
		t.Fatalf("a text turn after the refusal: %d %s (solo asked %d)", rec.Code, rec.Body.String(), solo.asked())
	}
}
