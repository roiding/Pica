package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/mcpauth/mcpauthtest"
)

// A body past an MCP route's limit is refused whole: whitespace padding or a
// second JSON-RPC message after the limit must not be read and run. A body
// exactly at the limit still works, with or without Content-Length.
func TestOwnMCPRejectsOversizedBody(t *testing.T) {
	for _, tc := range []struct {
		name  string
		path  string
		limit int
	}{
		{"image", ImageMCPPath, visionMCPBody},
		{"settings", SettingsMCPPath, 1 << 20},
		{"tools", ToolsMCPPath, toolsMCPBody},
		{"hub", HubMCPPath + "claude", hubBody},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			h := lanGuard(New().Handler())
			call := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
			bounded := call + strings.Repeat(" ", tc.limit-len(call))
			post := func(body string, length int64) *httptest.ResponseRecorder {
				t.Helper()
				r := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(body))
				r.RemoteAddr, r.Host = "127.0.0.1:50000", "127.0.0.1:3425"
				r.ContentLength = length
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				return w
			}
			if w := post(bounded, -1); w.Code != http.StatusOK {
				t.Fatalf("a body exactly at the limit must work: %d %s", w.Code, w.Body)
			}
			for _, suffix := range []string{" ", `{"jsonrpc":"2.0","id":2,"method":"ping"}`} {
				body := bounded + suffix
				for _, length := range []int64{-1, int64(len(body))} {
					if w := post(body, length); w.Code != http.StatusRequestEntityTooLarge {
						t.Errorf("a %d-byte body (Content-Length %d) past the %d-byte limit: got HTTP %d, want 413; reply %.200s", len(body), length, tc.limit, w.Code, w.Body)
					}
				}
			}
		})
	}
}

// A signed-in MCP server magpie proxies has a wider 32 MiB body limit, but a
// chunked body one byte past it must still be refused whole.
func TestMCPProxyRejectsOversizedBody(t *testing.T) {
	fresh(t)
	f := mcpauthtest.New(t)
	f.SignIn(t, "neon")
	gw := httptest.NewServer(New().Handler())
	defer gw.Close()
	const limit = 32 << 20
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call"}`
	bounded := call + strings.Repeat(" ", limit-len(call))
	post := func(body string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, gw.URL+"/mcp/neon", struct{ *strings.Reader }{strings.NewReader(body)})
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := post(bounded); code != http.StatusOK {
		t.Fatalf("a body exactly at the limit must go through: %d", code)
	}
	n := len(f.Calls)
	if code := post(bounded + " "); code != http.StatusRequestEntityTooLarge {
		t.Errorf("a body one byte past the limit: got HTTP %d, want 413", code)
	}
	if len(f.Calls) != n {
		t.Errorf("an oversized body reached the server: %q", f.Calls[n:])
	}
}
