package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/middleware"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// picaScopeVendor records the system each candidate was sent, and only
// the second one answers so the request fails over from the first.
type picaScopeVendor struct {
	mu      sync.Mutex
	systems []string
	status  int
}

func (v *picaScopeVendor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body struct {
		System json.RawMessage `json:"system"`
	}
	json.Unmarshal(raw, &body)
	v.mu.Lock()
	v.systems = append(v.systems, string(body.System))
	v.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if v.status != 0 {
		w.WriteHeader(v.status)
		io.WriteString(w, `{"type":"error","error":{"type":"api_error","message":"next"}}`)
		return
	}
	io.WriteString(w, rhAnthropicJSON)
}

func (v *picaScopeVendor) seen() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]string(nil), v.systems...)
}

type picaAttemptVendor struct {
	mu     sync.Mutex
	bodies []string
	status int
}

func (v *picaAttemptVendor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	v.mu.Lock()
	v.bodies = append(v.bodies, string(raw))
	v.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if v.status != 0 {
		w.WriteHeader(v.status)
		io.WriteString(w, `{"type":"error","error":{"type":"api_error","message":"next"}}`)
		return
	}
	io.WriteString(w, rhAnthropicJSON)
}

func (v *picaAttemptVendor) seen() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]string(nil), v.bodies...)
}

func onScopedMiddleware(t *testing.T, src string, options map[string]any) {
	t.Helper()
	t.Cleanup(plugin.Settle)
	mw := filepath.Join(t.TempDir(), "pica-scope.middleware.js")
	if err := os.WriteFile(mw, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(plugin.List{Plugins: []plugin.Entry{{Spec: mw, Options: options}}})
	os.MkdirAll(settings.Dir(), 0o755)
	if err := os.WriteFile(filepath.Join(settings.Dir(), "plugins.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	middleware.Reload()
	t.Cleanup(middleware.Reload)
}

func onAttemptMiddleware(t *testing.T, src string) {
	t.Helper()
	t.Cleanup(plugin.Settle)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x.middleware.js"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"pica-attempt-leak","magpie":{"middleware":"./x.middleware.js","extensions":{"attempts":true}}}`
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(plugin.List{Plugins: []plugin.Entry{{Spec: dir}}})
	os.MkdirAll(settings.Dir(), 0o755)
	if err := os.WriteFile(filepath.Join(settings.Dir(), "plugins.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	middleware.Reload()
	t.Cleanup(middleware.Reload)
}

// Pica's scope applies to every middleware hook, not only onAttempt. A
// provider-scoped onRequest must not rewrite the first candidate before
// routing decides; after failover the second candidate starts from the
// same body and sees its own target. The reply hooks follow the provider
// that actually answered.
func TestPicaMiddlewareScopeThroughGateway(t *testing.T) {
	fresh(t)
	first := &picaScopeVendor{status: http.StatusInternalServerError}
	second := &picaScopeVendor{}
	firstUp, secondUp := httptest.NewServer(first), httptest.NewServer(second)
	t.Cleanup(firstUp.Close)
	t.Cleanup(secondUp.Close)
	for _, p := range []provider.Provider{
		{ID: "pica-scope-first", Name: "First", Key: "k", Models: []string{"m"}, Anthropic: firstUp.URL},
		{ID: "pica-scope-second", Name: "Second", Key: "k", Models: []string{"m"}, Anthropic: secondUp.URL},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := provider.SaveGroup(provider.Group{
		Name: "pica-scope", Members: []string{"pica-scope-first/m", "pica-scope-second/m"}, Routing: provider.Ordered,
	}); err != nil {
		t.Fatal(err)
	}
	onScopedMiddleware(t, `
export function onRequest(body, ctx) {
  if (ctx.target.provider === "pica-scope-second") body.system = "scoped-for-second";
  return body;
}
export function onResponse(body, ctx) {
  body.answeredBy = ctx.target.provider;
  return body;
}`, map[string]any{"scope": map[string]any{
		"providers": []any{"pica-scope-second"},
		"protocols": []any{"anthropic"},
	}})

	code, reply := post(t, "/v1/messages", `{"model":"group/pica-scope","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, reply)
	}
	if got := first.seen(); len(got) != 1 || got[0] != "" {
		t.Fatalf("the first candidate saw %q, want an unscoped body", got)
	}
	if got := second.seen(); len(got) != 1 || !strings.Contains(got[0], "scoped-for-second") {
		t.Fatalf("the second candidate saw %q", got)
	}
	var answered struct {
		AnsweredBy string `json:"answeredBy"`
	}
	if err := json.Unmarshal([]byte(reply), &answered); err != nil {
		t.Fatal(err)
	}
	if answered.AnsweredBy != "pica-scope-second" {
		t.Fatalf("the reply was bound to %q, want the provider that answered", answered.AnsweredBy)
	}
}

// An onAttempt repair is for the candidate that failed and its next try
// only. Once failover moves on, the next candidate starts from the body
// onRequest left, without the repair the earlier candidate asked for.
func TestPicaMiddlewareAttemptRepairDoesNotLeak(t *testing.T) {
	fresh(t)
	first := &picaAttemptVendor{status: http.StatusInternalServerError}
	second := &picaAttemptVendor{}
	firstUp, secondUp := httptest.NewServer(first), httptest.NewServer(second)
	t.Cleanup(firstUp.Close)
	t.Cleanup(secondUp.Close)
	for _, p := range []provider.Provider{
		{ID: "pica-attempt-first", Name: "First", Key: "k", Models: []string{"m"}, Anthropic: firstUp.URL},
		{ID: "pica-attempt-second", Name: "Second", Key: "k", Models: []string{"m"}, Anthropic: secondUp.URL},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := provider.SaveGroup(provider.Group{
		Name: "pica-attempt", Members: []string{"pica-attempt-first/m", "pica-attempt-second/m"}, Routing: provider.Ordered,
	}); err != nil {
		t.Fatal(err)
	}
	onAttemptMiddleware(t, `
export function onAttempt(body, ctx) {
  ctx.state.n = (ctx.state.n || 0) + 1;
  if (ctx.target.provider === "pica-attempt-first" && ctx.state.n === 1) {
    return {retry: true, body: {...body, repaired: true}};
  }
  return undefined;
}`)

	code, reply := post(t, "/v1/messages", `{"model":"group/pica-attempt","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, reply)
	}
	firstBodies := first.seen()
	if len(firstBodies) != 2 {
		t.Fatalf("the first candidate saw %d bodies, want the original and one repair: %q", len(firstBodies), firstBodies)
	}
	if strings.Contains(firstBodies[0], `"repaired":true`) {
		t.Fatalf("the first try was already repaired: %s", firstBodies[0])
	}
	if !strings.Contains(firstBodies[1], `"repaired":true`) {
		t.Fatalf("the same candidate's retry wasn't repaired: %s", firstBodies[1])
	}
	secondBodies := second.seen()
	if len(secondBodies) != 1 || strings.Contains(secondBodies[0], `"repaired":true`) {
		t.Fatalf("the failover candidate saw %q, want one unrepaired body", secondBodies)
	}
}
