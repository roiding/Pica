package gateway

import (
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
