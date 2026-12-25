package library

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/agent"
)

// A Pi in a WSL distro is offered MCP servers, written where the Pi there
// reads them: as on this machine, by the version the distro's pi gave its
// probe and the extensions its settings.json and the distro's npm folders
// have (leokon on Discord: only the Windows Pi was listed under MCP).
func TestWSLPiMCP(t *testing.T) {
	sandbox(t)
	root := map[string]string{"Ubuntu": t.TempDir(), "Debian": t.TempDir(), "Arch": t.TempDir()}
	homeOf := func(d string) string { return filepath.Join(root[d], "home", "me") }
	// Ubuntu: Pi 1.2.0, MCP of its own; Debian: Pi 0.98, before it, with
	// no extension; Arch: Pi 0.98 with pi-mcp-adapter 2, from the
	// distro's npm global folder (settings.json doesn't pin it)
	write(t, filepath.Join(homeOf("Ubuntu"), ".pi", "agent", "settings.json"), "{}\n")
	write(t, filepath.Join(homeOf("Debian"), ".pi", "agent", "settings.json"), "{}\n")
	write(t, filepath.Join(homeOf("Arch"), ".pi", "agent", "settings.json"), `{"packages": ["npm:pi-mcp-adapter"]}`+"\n")
	write(t, filepath.Join(homeOf("Arch"), ".npm-global", "lib", "node_modules", "pi-mcp-adapter", "package.json"), `{"name": "pi-mcp-adapter", "version": "2.4.0"}`)
	t.Cleanup(agent.FakeWSL(map[string]string{
		"Ubuntu": "home:/home/me\ndir:.pi\nbin:pi /usr/local/bin/pi\nver:pi 1.2.0\n",
		"Debian": "home:/home/me\ndir:.pi\nbin:pi /usr/local/bin/pi\nver:pi 0.98.0\n",
		"Arch":   "home:/home/me\ndir:.pi\nbin:pi /usr/local/bin/pi\nver:pi 0.98.0\n",
	}, root))

	want := map[string]struct {
		file   string
		format mcpFormat
		via    string
	}{
		"Ubuntu": {".pi/agent/mcp.json", fmtPiNative, ""},
		"Debian": {".pi/agent/mcp-adapter.json", fmtPi, "pi-mcp-adapter"},
		"Arch":   {".pi/agent/mcp.json", fmtPi, "pi-mcp-adapter"},
	}
	var all []string
	for d, w := range want {
		id := "pi@wsl:" + d
		all = append(all, id)
		tg := targetByID(id)
		if tg == nil {
			t.Fatalf("%s isn't a target: %v", id, ids(Targets()))
		}
		if tg.MCP == nil || tg.MCP.Path != filepath.Join(homeOf(d), w.file) || tg.MCP.Format != w.format || tg.MCPVia != w.via ||
			!tg.MCP.WSL || tg.MCP.Distro != d {
			t.Errorf("%s: mcp %+v via %q, want %+v", id, tg.MCP, tg.MCPVia, w)
		}
	}
	// the page lists it under MCP: its view names the file
	view, err := Read(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range view.Agents {
		if strings.HasPrefix(v.ID, "pi@wsl:") && v.MCP == "" {
			t.Errorf("%s has no MCP file in the page's view", v.ID)
		}
	}

	ok(t)(SaveServer("", Server{Name: "fetch", Transport: "stdio", Command: "uvx", Args: []string{"mcp-server-fetch"}, Agents: all}))
	for d, w := range want {
		if s := read(t, filepath.Join(homeOf(d), w.file)); !strings.Contains(s, `"fetch"`) || !strings.Contains(s, `"uvx"`) {
			t.Errorf("pi@wsl:%s %s:\n%s", d, w.file, s)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(home(), ".pi", "agent", "mcp.json")); strings.Contains(string(b), "fetch") {
		t.Error("this machine's Pi got the server")
	}
	// a Windows program is nothing it can start
	res, err := SaveServer("", Server{Name: "win", Transport: "stdio", Command: `C:\Program Files\nodejs\npx.cmd`, Args: []string{"x"}, Agents: []string{"pi@wsl:Ubuntu"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Problems) != 1 || res.Problems[0].Agent != "pi@wsl:Ubuntu" {
		t.Errorf("problems: %+v", res.Problems)
	}
	if strings.Contains(read(t, filepath.Join(homeOf("Ubuntu"), ".pi/agent/mcp.json")), `"win"`) {
		t.Error("the Windows program was given to pi@wsl")
	}
}
