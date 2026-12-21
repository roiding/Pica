package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
)

// Pica keeps a held key's unknown-model answer inside the key's own
// catalog. A routing group whose only member is gone, off or disabled must
// not tell the key the hidden provider, model or group names through any
// model-shaped route, list or count_tokens.
func TestPicaKeyGroupEmptyLeaksNothing(t *testing.T) {
	fresh(t)
	plan := &fake{t: t, ctype: "application/json", reply: `{}`}
	spare := &fake{t: t, ctype: "application/json", reply: `{}`}
	twoProviders(t, plan, spare)
	for _, p := range []provider.Provider{
		{ID: "pica-hidden", Name: "Pica Hidden Vendor", Chat: "https://pica-hidden.invalid/v1", Key: "k-hidden", Models: []string{"pica-secret-model", "pica-embedding-secret"}},
		{ID: "pica-off", Name: "Pica Off Vendor", Chat: "https://pica-off.invalid/v1", Key: "k-off", Models: []string{"pica-offmodel"}, Off: true},
		{ID: "pica-veiled", Name: "Pica Veiled Vendor", Chat: "https://pica-veiled.invalid/v1", Key: "k-veiled", Models: []string{"pica-veiled-a"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	for _, g := range []provider.Group{
		{ID: "gone", Name: "Pica Gone Group", Members: []string{"removed/x"}, Routing: provider.Ordered},
		{ID: "off", Name: "Pica Off Group", Members: []string{"pica-off/pica-offmodel"}, Routing: provider.Ordered},
		{ID: "veiled", Name: "Pica Veiled Group", Members: []string{"pica-veiled/pica-veiled-a"}, Routing: provider.Ordered},
	} {
		if err := provider.SaveGroup(g); err != nil {
			t.Fatal(err)
		}
	}
	if err := provider.SetDisabledModels([]string{"pica-veiled/*"}); err != nil {
		t.Fatal(err)
	}
	keys, secrets := newCaller(t, "Pica held", "Pica plan")
	for i, models := range [][]string{{"group/gone"}, {"plan/*"}} {
		if _, err := access.Update("models-key", access.Change{Key: keys[i].ID, Models: models}); err != nil {
			t.Fatal(err)
		}
	}
	hidden := []string{
		"pica-hidden", "Pica Hidden Vendor", "pica-secret-model", "pica-embedding-secret",
		"pica-off", "Pica Off Vendor", "pica-offmodel", "pica-veiled", "Pica Veiled Vendor",
		"pica-veiled-a", "Pica Veiled Group", "spare/m2",
	}

	h := New().Handler()
	do := func(secret, method, path, body string) (int, string) {
		t.Helper()
		var r *http.Request
		if body != "" {
			r = httptest.NewRequest(method, path, strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
		} else {
			r = httptest.NewRequest(method, path, nil)
		}
		r.Header.Set("Authorization", "Bearer "+secret)
		r.Header.Set("x-api-key", secret)
		r.Header.Set("anthropic-version", "2023-06-01")
		r.RemoteAddr = "192.168.1.20:5555"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	type emptyReq struct{ method, path, body string }
	asking := func(model string) []emptyReq {
		return []emptyReq{
			{"POST", "/v1/chat/completions", `{"model":"` + model + `","messages":[{"role":"user","content":"hi"}]}`},
			{"POST", "/v1/responses", `{"model":"` + model + `","input":"hi"}`},
			{"POST", "/v1/messages", `{"model":"` + model + `","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`},
			{"POST", "/v1/messages/count_tokens", `{"model":"` + model + `","messages":[{"role":"user","content":"hi"}]}`},
			{"POST", "/v1beta/models/" + model + ":generateContent", `{"contents":[{"parts":[{"text":"hi"}]}]}`},
			{"POST", "/v1beta/models/" + model + ":countTokens", `{"contents":[{"parts":[{"text":"hi"}]}]}`},
			{"POST", "/v1/embeddings", `{"model":"` + model + `","input":"hi"}`},
			{"POST", "/api/chat", `{"model":"` + model + `","messages":[{"role":"user","content":"hi"}],"stream":false}`},
			{"GET", "/v1/models/" + model, ""},
		}
	}
	lists := []emptyReq{
		{"GET", "/v1/models", ""},
		{"GET", "/v1/models?format=text", ""},
		{"GET", "/v1/models?kind=all", ""},
		{"GET", "/v1beta/models", ""},
		{"GET", "/models", ""},
		{"GET", "/api/tags", ""},
		{"GET", CodexCatalogPath, ""},
		{"GET", "/v1/magpie/quotas?kept=1", ""},
	}
	for key, secret := range secrets {
		requests := append([]emptyReq{}, lists...)
		for _, model := range []string{
			"group/gone", "group/off", "gone", "group/veiled",
			"pica-hidden/pica-secret-model", "pica-off/pica-offmodel", "pica-secret-model",
			"pica-secret", "nothing-at-all", "auto/pica-secret-model", "group/veiled", "pica-veiled-a",
		} {
			requests = append(requests, asking(model)...)
		}
		for _, q := range requests {
			code, body := do(secret, q.method, q.path, q.body)
			if code == http.StatusOK && q.body != "" && !strings.Contains(strings.ToLower(q.path), "count") && !strings.Contains(body, "no model") {
				t.Errorf("key %d: %s %s %s served: %s", key, q.method, q.path, q.body, body)
			}
			asked := picaAskedModel(q)
			told := body
			if asked != "" {
				told = strings.ReplaceAll(told, provider.CanonicalRef(asked), "")
				told = strings.ReplaceAll(told, asked, "")
			}
			for _, word := range hidden {
				if key == 1 && word == "spare/m2" {
					continue
				}
				if strings.Contains(told, word) {
					t.Errorf("key %d: %s %s %s told it %q: %d %s", key, q.method, q.path, q.body, word, code, body)
					break
				}
			}
		}
	}
}

func picaAskedModel(q struct{ method, path, body string }) string {
	if i := strings.Index(q.body, `"model":"`); i >= 0 {
		asked := q.body[i+9:]
		if end := strings.Index(asked, `"`); end >= 0 {
			return asked[:end]
		}
	}
	if rest, ok := strings.CutPrefix(q.path, "/v1beta/models/"); ok {
		asked, _, _ := strings.Cut(rest, ":")
		return asked
	}
	if rest, ok := strings.CutPrefix(q.path, "/v1/models/"); ok {
		return rest
	}
	return ""
}
