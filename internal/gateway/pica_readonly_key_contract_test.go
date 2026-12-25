package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/update"
)

// Pica still keeps a read-only key to stats routes: every model, MCP and
// write route is refused before an upstream is reached, from this computer
// and from another, and the routes it reads tell no gateway or upstream
// key back.
func TestPicaReadOnlyKeyContract(t *testing.T) {
	fresh(t)
	t.Setenv("PICA_ADDR", "")
	var reached atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":30,"completion_tokens":5}}`)
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "plan", Name: "Pica Plan", Key: "upstream-secret", Chat: up.URL + "/v1", Models: []string{"m1"}}); err != nil {
		t.Fatal(err)
	}
	keys, secrets := newCaller(t, "Pica display", "Pica laptop")
	if _, err := access.Update("access-key", access.Change{Key: keys[0].ID, ReadOnly: true}); err != nil {
		t.Fatal(err)
	}
	display, full := secrets[0], secrets[1]

	mux := New().routes()
	for _, p := range mux.patterns {
		if readOnlyRoutes[p] == slices.Contains(picaReadOnlyRefused, p) {
			t.Errorf("route %q is in neither readOnlyRoutes nor Pica's refused list, or in both", p)
		}
	}
	for p := range readOnlyRoutes {
		if !slices.Contains(mux.patterns, p) {
			t.Errorf("readOnlyRoutes names %q but the router doesn't have it", p)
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
	if c, b := do("POST", "/v1/chat/completions", "192.168.1.9:5000", full); c != http.StatusOK {
		t.Fatalf("a full key's request: %d %.200s", c, b)
	}
	reached.Store(0)

	for _, from := range []string{"192.168.1.9:5000", "127.0.0.1:5000"} {
		for _, p := range picaReadOnlyRefused {
			for _, mp := range picaRequestsFor(p) {
				c, b := do(mp[0], mp[1], from, display)
				if c != http.StatusForbidden || !strings.Contains(b, ReadOnlyCode) {
					t.Errorf("read-only key from %s: %s %s (%s): %d %.200s", from, mp[0], mp[1], p, c, b)
				}
			}
		}
		for _, path := range []string{"/v1/responses", "/responses"} {
			c, b := do("GET", path, from, display,
				"Upgrade", "websocket", "Connection", "Upgrade",
				"Sec-WebSocket-Version", "13", "Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
			if c != http.StatusForbidden || !strings.Contains(b, ReadOnlyCode) {
				t.Errorf("read-only key from %s: WebSocket on %s: %d %.200s", from, path, c, b)
			}
		}
		if c, b := do("POST", "/v1//chat/completions", from, display); c == http.StatusOK || strings.Contains(b, `"choices"`) {
			t.Errorf("read-only key from %s: an unclean chat path: %d %.200s", from, c, b)
		}
		if n := reached.Load(); n != 0 {
			t.Fatalf("read-only key from %s: the upstream was reached %d times", from, n)
		}
		for _, p := range picaSortedRoutePatterns(readOnlyRoutes) {
			for _, mp := range picaRequestsFor(p) {
				c, b := do(mp[0], mp[1], from, display)
				if c == http.StatusForbidden || c == http.StatusUnauthorized {
					t.Errorf("read-only key from %s: %s %s refused: %d %.200s", from, mp[0], mp[1], c, b)
				}
				for _, secret := range append(slices.Clone(secrets), "upstream-secret") {
					if strings.Contains(b, secret) {
						t.Errorf("read-only key from %s: %s %s tells a secret: %.200s", from, mp[0], mp[1], b)
					}
				}
			}
		}
		if c, b := do("GET", "/v1/magpie/usage", from, display); c != http.StatusOK || !strings.Contains(b, "Pica laptop") {
			t.Errorf("read-only key from %s: usage summary: %d %.300s", from, c, b)
		}
		if c, b := do("GET", "/v1/magpie/quotas", from, display); c != http.StatusOK || strings.Contains(b, provider.KeyHeldCode) {
			t.Errorf("read-only key from %s: quotas: %d %.300s", from, c, b)
		}
	}

	if c, b := do("POST", "/v1/chat/completions", "192.168.1.9:5000", full); c != http.StatusOK {
		t.Errorf("a full key's request after read-only checks: %d %.200s", c, b)
	}
	if _, err := access.Update("access-key", access.Change{Key: keys[0].ID}); err != nil {
		t.Fatal(err)
	}
	if c, b := do("POST", "/v1/chat/completions", "192.168.1.9:5000", display); c != http.StatusOK {
		t.Errorf("a formerly read-only key given full access: %d %.200s", c, b)
	}
}

// picaReadOnlyRefused are every Pica route a read-only key may not use. A
// router route in neither list is a surface a new route must classify.
var picaReadOnlyRefused = []string{
	"GET " + provider.RemoteLibraryPath, "GET " + provider.RemoteAgentModelsPath,
	"POST " + provider.RemoteUpdatePath, mgmtPattern,
	"GET " + SkillsArchivePath, "GET " + SkillsPullPath,
	"GET " + update.UpstreamPath + "{sum}",
	"POST " + AgentConfigPath,
	"GET /v1/models", "GET /models", "GET /v1/models/{id...}", "GET /muse-code/models",
	"GET /api/hello", "GET /api/version", "GET /api/tags",
	"POST /api/show", "POST /api/chat", "POST /api/generate",
	"POST /v1/magpie/usage/requests", "POST " + provider.RemoteRefreshPath,
	"POST " + provider.RemoteCodexResetPath,
	"GET " + ClaudeRunsPath, "GET " + HeapPath, "GET " + CPUPath, "GET " + GoroutinesPath,
	"POST " + RestartPath, AdminPath, "POST " + KeysPath, "GET " + KeysPath,
	"DELETE " + KeysPath + "/{id}", "POST " + OIDCKeysPath,
	"GET " + update.PushPath, "POST " + update.PushPath,
	"GET /v1/magpie/route", "GET /v1/magpie/trace",
	"GET /v1/magpie/omarchy", "OPTIONS /v1/magpie/omarchy",
	"POST " + UnrestPath, "POST " + MCPReconnectPath, "GET " + ToldPath, "POST " + ToldPath,
	"POST /v1/chat/completions", "POST /chat/completions",
	"POST /v1/responses", "POST /responses", "GET /v1/responses", "GET /responses",
	"POST /v1/responses/compact", "POST /responses/compact",
	"POST /v1/messages", "POST /messages", "POST /v1/systemone",
	"POST /v1/messages/count_tokens",
	"POST /v1/images/generations", "POST /images/generations", "POST /v1/images/edits", "POST /images/edits",
	"POST /v1/embeddings", "POST /embeddings", "POST /v1/rerank", "POST /rerank",
	"POST /v1/decisions", "POST /decisions",
	"POST /v1/audio/transcriptions", "POST /audio/transcriptions",
	"POST /v1/audio/translations", "POST /audio/translations",
	"POST /v1/audio/speech", "POST /audio/speech",
	"GET /v1/realtime", "GET /realtime",
	"POST /v1/videos", "POST /videos", "GET /v1/videos/{id}", "GET /videos/{id}",
	"GET /v1/videos/{id}/content", "GET /videos/{id}/content",
	"POST " + NativePath + "{provider}/{path...}", "GET " + NativePath + "{provider}/{path...}",
	"DELETE " + NativePath + "{provider}/{path...}", "PUT " + NativePath + "{provider}/{path...}",
	"PATCH " + NativePath + "{provider}/{path...}",
	"POST " + claudeMCPPath + "{token}", "/mcp/{name}", "/mcp/run/{name}",
	SettingsMCPPath, ToolsMCPPath, ToolsMCPOne + "{plugin}",
	HubMCPPath + "{agent}", HubMCPAll, CodexPath + "/", "GET " + CodexCatalogPath,
	"GET /v1beta/models", "POST /v1beta/models/{call...}", "POST " + interactionsPath, "/",
}
