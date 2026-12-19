package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/gwtool"
	"github.com/yetone/magpie/internal/mcpauth"
	"github.com/yetone/magpie/internal/mcpauth/mcpauthtest"
	"github.com/yetone/magpie/internal/settings"
)

// ownMCPNames asks the gateway for magpie's own MCP servers, as the chat
// page plugin does, and gives each one's name and path.
func ownMCPNames(t *testing.T, s *Server) map[string]string {
	t.Helper()
	r := httptest.NewRequest("GET", OwnMCPPath, nil)
	r.RemoteAddr = "127.0.0.1:50000"
	w := httptest.NewRecorder()
	lanGuard(s.Handler()).ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("%s: %d %s", OwnMCPPath, w.Code, w.Body)
	}
	var got struct {
		Servers []OwnMCP `json:"servers"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Servers == nil {
		t.Fatalf("%s: %v %s", OwnMCPPath, err, w.Body)
	}
	out := map[string]string{}
	for _, m := range got.Servers {
		out[m.Name] = m.Path
	}
	return out
}

func toolsAre(t *testing.T, n int) {
	t.Helper()
	was := toolsOn
	toolsOn = func() (int, error) { return n, nil }
	t.Cleanup(func() { toolsOn = was })
}

// With nothing set up, no own server that needs no model is listed.
func TestOwnMCPNoneWhenNothingIsOn(t *testing.T) {
	fresh(t)
	toolsAre(t, 0)
	if got := ownMCPNames(t, New()); len(got) != 0 {
		t.Fatalf("listed %v", got)
	}
}

// The image MCP server is listed while image generation is enabled, and
// not after the user turns it off in Settings.
func TestOwnMCPListsImageWhileOn(t *testing.T) {
	s, _ := easeled(t)
	toolsAre(t, 0)
	if got := ownMCPNames(t, s); got[imageServerName] != ImageMCPPath {
		t.Fatalf("image on: %v", got)
	}
	st := settings.Load()
	st.ImageGen = "off"
	if err := settings.Save(st); err != nil {
		t.Fatal(err)
	}
	if got := ownMCPNames(t, s); got[imageServerName] != "" {
		t.Fatalf("image off: %v", got)
	}
}

func TestOwnUnreadyExplainsImageSetup(t *testing.T) {
	fresh(t)
	toolsAre(t, 0)
	if why := OwnUnready(imageServerName); !strings.Contains(why, "No model that draws images") {
		t.Fatalf("no image model: %q", why)
	}
	if why := OwnUnready("magpie-tools"); why != "" {
		t.Fatalf("another server: %q", why)
	}

	s, _ := easeled(t)
	t.Cleanup(s.imageStore.running.Wait)
	if why := OwnUnready(imageServerName); why != "" {
		t.Fatalf("image model is ready: %q", why)
	}
	if got := ownMCPNames(t, s); got[imageServerName] != ImageMCPPath {
		t.Fatalf("image server isn't listed: %v", got)
	}

	st := settings.Load()
	st.ImageGen = "off"
	if err := settings.Save(st); err != nil {
		t.Fatal(err)
	}
	if why := OwnUnready(imageServerName); !strings.Contains(why, "off in Settings") {
		t.Fatalf("image generation off: %q", why)
	}
	if got := ownMCPNames(t, s); got[imageServerName] != "" {
		t.Fatalf("image server remains listed while off: %v", got)
	}
}

// The plugin tools server is listed while a plugin is on and gives a
// tool, and not while the server is disabled or has no tools.
func TestOwnMCPListsPluginToolsWhileOn(t *testing.T) {
	fresh(t)
	s := New()
	toolsAre(t, 2)
	if got := ownMCPNames(t, s); got["magpie-tools"] != ToolsMCPPath {
		t.Fatalf("tools on: %v", got)
	}
	toolsAre(t, 0)
	if got := ownMCPNames(t, s); got["magpie-tools"] != "" {
		t.Fatalf("no plugin gives a tool: %v", got)
	}
	toolsAre(t, 2)
	stop := gwtool.Gate() // plugins/tools off
	defer stop()
	if got := ownMCPNames(t, s); got["magpie-tools"] != "" {
		t.Fatalf("plugins/tools off: %v", got)
	}
	defer gwtool.Serve(gwtool.PluginTools)()
	if got := ownMCPNames(t, s); got["magpie-tools"] != ToolsMCPPath {
		t.Fatalf("plugins/tools on: %v", got)
	}
}

func TestOwnMCPListsSignedInServers(t *testing.T) {
	fresh(t)
	toolsAre(t, 0)
	t.Setenv("PICA_ADDR", "")
	t.Setenv("MAGPIE_PUBLIC_URL", "")
	f := mcpauthtest.New(t)
	f.SignIn(t, "neon")
	token, _ := mcpauth.Token(t.Context(), "neon")
	h := lanGuard(New().Handler())
	list := func(hdr ...string) (string, []SignedInMCP) {
		t.Helper()
		r := httptest.NewRequest("GET", OwnMCPPath, nil)
		r.RemoteAddr = "127.0.0.1:50000"
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var got struct {
			SignedIn []SignedInMCP `json:"signedIn"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("%s: %d %s", OwnMCPPath, w.Code, w.Body)
		}
		return w.Body.String(), got.SignedIn
	}
	body, got := list()
	if len(got) != 1 || got[0] != (SignedInMCP{Name: "neon", URL: f.URL, Path: "/mcp/neon"}) {
		t.Fatalf("signed in: %+v", got)
	}
	if token == "" || strings.Contains(body, token) {
		t.Fatalf("the list carries the token (%q): %s", token, body)
	}

	// the path it names answers, with magpie's sign-in
	r := httptest.NewRequest("POST", got[0].Path, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	r.RemoteAddr = "127.0.0.1:50000"
	r.Host = "127.0.0.1:3425"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || f.Seen.Get("Authorization") != "Bearer "+token {
		t.Fatalf("%s: %d %s, the server got %q", got[0].Path, w.Code, w.Body, f.Seen.Get("Authorization"))
	}

	other := keyHeldToMCP(t, "Other", "github")
	if _, got := list("Authorization", "Bearer "+other); len(got) != 0 {
		t.Fatalf("a key held to github is told of %+v", got)
	}
	neon := keyHeldToMCP(t, "Neon", "neon")
	if _, got := list("Authorization", "Bearer "+neon); len(got) != 1 || got[0].Name != "neon" {
		t.Fatalf("a key given neon: %+v", got)
	}
}
