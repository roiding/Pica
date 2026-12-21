package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/update"
)

// Pica's gateway keys still choose the models surface and the MCP surface
// independently. The route table is classified before anything is read,
// a model-only key is refused MCP, an MCP-only key is refused model routes,
// and a refused request reaches no upstream.
func TestPicaKeySurfaceContract(t *testing.T) {
	fresh(t)
	t.Setenv("PICA_ADDR", "")
	var reached atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":30,"completion_tokens":5}}`)
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "pica-plan", Name: "Pica Plan", Key: "upstream-secret", Chat: up.URL + "/v1", Models: []string{"m1"}}); err != nil {
		t.Fatal(err)
	}
	keys, secrets := newCaller(t, "Pica MCP only", "Pica models only", "Pica both")
	if _, err := access.Update("models-key", access.Change{Key: keys[0].ID, Models: []string{access.NoModels}}); err != nil {
		t.Fatal(err)
	}
	if _, err := access.Update("mcp-key", access.Change{Key: keys[1].ID, MCP: []string{access.NoMCP}}); err != nil {
		t.Fatal(err)
	}
	mcpOnly, modelsOnly, both := secrets[0], secrets[1], secrets[2]

	mux := New().routes()
	classified := map[string]int{}
	for _, p := range picaKeySurfaceNeither {
		classified[p]++
	}
	for p := range keyModelRoutes {
		classified[p]++
	}
	for p := range keyMCPRoutes {
		classified[p]++
	}
	for _, p := range mux.patterns {
		if classified[p] != 1 {
			t.Errorf("route %q is in %d of the model, MCP and neither lists: say which surface it uses", p, classified[p])
		}
	}
	for p := range classified {
		if !slices.Contains(mux.patterns, p) {
			t.Errorf("%q is named but the router doesn't have it", p)
		}
	}

	h := lanGuard(New().Handler())
	do := func(method, path, from, secret string, hdr ...string) (int, string) {
		var body io.Reader
		if method == "POST" || method == "PUT" {
			body = strings.NewReader(chatReq)
		}
		r := httptest.NewRequest(method, path, body)
		r.RemoteAddr = from
		r.Header.Set("Authorization", "Bearer "+secret)
		r.Header.Set("Content-Type", "application/json")
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	refused := func(who, from string, routes map[string]bool, secret, code string) {
		for _, p := range picaSortedRoutePatterns(routes) {
			for _, mp := range picaRequestsFor(p) {
				c, b := do(mp[0], mp[1], from, secret)
				if c != http.StatusForbidden || !strings.Contains(b, code) {
					t.Errorf("%s from %s: %s %s (%s): %d %.200s", who, from, mp[0], mp[1], p, c, b)
				}
			}
		}
	}
	for _, from := range []string{"192.168.1.9:5000", "127.0.0.1:5000"} {
		reached.Store(0)
		refused("MCP-only key", from, keyModelRoutes, mcpOnly, KeyNoModelsCode)
		for _, path := range []string{"/v1/responses", "/responses"} {
			c, b := do("GET", path, from, mcpOnly,
				"Upgrade", "websocket", "Connection", "Upgrade",
				"Sec-WebSocket-Version", "13", "Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
			if c != http.StatusForbidden || !strings.Contains(b, KeyNoModelsCode) {
				t.Errorf("MCP-only key from %s: WebSocket on %s: %d %.200s", from, path, c, b)
			}
		}
		if c, b := do("POST", "/v1//chat/completions", from, mcpOnly); c == http.StatusOK || strings.Contains(b, `"choices"`) {
			t.Errorf("MCP-only key from %s: an unclean chat path: %d %.200s", from, c, b)
		}
		if n := reached.Load(); n != 0 {
			t.Fatalf("MCP-only key from %s: the upstream was reached %d times", from, n)
		}
		refused("models-only key", from, keyMCPRoutes, modelsOnly, KeyNoMCPCode)

		for _, secret := range []string{modelsOnly, both} {
			if c, b := do("POST", "/v1/chat/completions", from, secret); c != http.StatusOK || !strings.Contains(b, `"choices"`) {
				t.Errorf("a key with models from %s: chat: %d %.200s", from, c, b)
			}
		}
		for _, secret := range []string{mcpOnly, both} {
			if c, b := do("GET", OwnMCPPath, from, secret); c != http.StatusOK || strings.Contains(b, "gateway_key_") {
				t.Errorf("a key with MCP servers from %s: %s: %d %.200s", from, OwnMCPPath, c, b)
			}
		}
	}

	// Every remaining route is judged by the guard alone: a route a key
	// may use can wait or stream, so it isn't run end to end here.
	var passed atomic.Bool
	g := keySurfaceGuard(mux, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { passed.Store(true) }))
	judge := func(who access.Identity, routes map[string]bool) {
		for _, p := range picaSortedRoutePatterns(routes) {
			for _, mp := range picaRequestsFor(p) {
				passed.Store(false)
				r := httptest.NewRequest(mp[0], mp[1], nil)
				w := httptest.NewRecorder()
				g.ServeHTTP(w, r.WithContext(access.WithIdentity(r.Context(), who)))
				if !passed.Load() {
					t.Errorf("%s: %s %s (%s) refused: %d %.200s", who.KeyName, mp[0], mp[1], p, w.Code, w.Body)
				}
			}
		}
	}
	judge(access.Identity{KeyName: "MCP only", Models: []string{access.NoModels}}, keyMCPRoutes)
	judge(access.Identity{KeyName: "Models only", MCP: []string{access.NoMCP}}, keyModelRoutes)
	judge(access.Identity{KeyName: "Issued", Issuer: &access.Identity{MCP: []string{access.NoMCP}}}, keyModelRoutes)
	passed.Store(false)
	r := httptest.NewRequest("POST", HubMCPAll, nil)
	r = r.WithContext(access.WithIdentity(r.Context(), access.Identity{
		KeyName: "Issued", Issuer: &access.Identity{MCP: []string{access.NoMCP}},
	}))
	g.ServeHTTP(httptest.NewRecorder(), r)
	if passed.Load() {
		t.Error("a key issued under one with no MCP reached the hub")
	}
}

func TestPicaDoesNotExposeGatewayWebRun(t *testing.T) {
	mux := New().routes()
	for _, route := range []string{"POST /v1/alpha/search", "POST /alpha/search"} {
		if slices.Contains(mux.patterns, route) {
			t.Errorf("removed gateway search route is registered: %s", route)
		}
	}

	h := New().Handler()
	for _, path := range []string{"/v1/alpha/search", "/alpha/search", CodexPath + "/alpha/search"} {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"provider/model"}`))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Errorf("removed gateway search route %s returned %d: %.200s", path, w.Code, w.Body)
		}
	}
}

// picaKeySurfaceNeither are Pica's routes that use neither a model nor an
// MCP server. A router route in none of the three lists is a surface a new
// route must classify.
var picaKeySurfaceNeither = []string{
	"GET /{$}", "GET /v1", "GET /v1/{$}",
	"GET /v1/magpie/usage", "GET /v1/magpie/usage/requests", "POST /v1/magpie/usage/requests",
	"GET /v1/magpie/limit", "GET /v1/magpie/concurrency", "GET /v1/magpie/library",
	"GET " + KeyPagePath,
	"GET " + provider.RemoteLibraryPath,
	"GET " + SkillsArchivePath, "GET " + SkillsPullPath,
	"GET " + update.UpstreamPath + "{sum}",
	"GET " + keyPageData, "GET " + JoinPagePath, "GET " + joinData, "POST " + joinData, "GET " + CAPath,
	"POST " + provider.RemoteProvePath, "POST " + provider.RemoteUpdatePath, "GET " + update.PushPath, "POST " + update.PushPath,
	"POST " + RestartPath, AdminPath, "POST " + KeysPath, "GET " + KeysPath,
	"DELETE " + KeysPath + "/{id}", "POST " + OIDCKeysPath,
	"GET " + ClaudeRunsPath, "GET " + HeapPath, "GET " + CPUPath, "GET " + GoroutinesPath,
	"GET /v1/magpie/omarchy", "OPTIONS /v1/magpie/omarchy",
	"POST " + UnrestPath, "POST " + MCPReconnectPath, "GET " + ToldPath, "POST " + ToldPath,
	"POST " + claudeMCPPath + "{token}",
	"/",
}

var picaRouteWildcard = regexp.MustCompile(`\{[a-z]+(\.\.\.)?\}`)

func picaSortedRoutePatterns(routes map[string]bool) []string {
	out := make([]string, 0, len(routes))
	for p := range routes {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

func picaRequestsFor(pattern string) [][2]string {
	methods, path := []string{"GET", "POST", "PUT", "DELETE"}, pattern
	if m, p, ok := strings.Cut(pattern, " "); ok {
		methods, path = []string{m}, p
	}
	switch {
	case path == "/":
		path = "/no/such/route"
	case strings.HasSuffix(path, "{$}"):
		path = strings.TrimSuffix(path, "{$}")
	case strings.HasSuffix(path, "/"):
		path += "x"
	}
	path = picaRouteWildcard.ReplaceAllString(path, "x")
	out := make([][2]string, 0, len(methods))
	for _, m := range methods {
		out = append(out, [2]string{m, path})
	}
	return out
}
