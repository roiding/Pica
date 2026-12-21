package library

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	toml "github.com/pelletier/go-toml/v2"
	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/gateway"
)

func TestHubToolsAndCalls(t *testing.T) {
	hubSandbox(t)
	var seen http.Header
	srv := httptest.NewServer(mcpHandler(t, false, &seen))
	t.Cleanup(srv.Close)
	fake := fakeStdio(t, "ok", nil)
	fake.Agents = []string{"claude", "codex"}
	fake.DisabledTools = []string{"b"}
	ok(t)(SaveServer("", *fake))
	ok(t)(SaveServer("", Server{Name: "web", Transport: "http", URL: srv.URL, Agents: []string{"claude"}}))
	ctx := context.Background()
	h := theHub{}

	if h.On() || len(h.Tools(ctx, "claude")) != 0 {
		t.Fatal("the hub lists tools while it is off")
	}
	ok(t)(SetMCPHub(true))
	if !h.On() {
		t.Fatal("the hub isn't on")
	}
	if got, want := hubNames(h.Tools(ctx, "claude")), []string{"fake/a", "fake/c", "web/a", "web/b"}; !slices.Equal(got, want) {
		t.Fatalf("claude's tools %v, want %v", got, want)
	}
	if got, want := hubNames(h.Tools(ctx, "codex")), []string{"fake/a", "fake/c"}; !slices.Equal(got, want) {
		t.Fatalf("codex's tools %v, want %v", got, want)
	}
	if got := h.Tools(ctx, "gemini"); len(got) != 0 {
		t.Fatalf("gemini, given no server, lists %v", got)
	}
	res, err := h.Call(ctx, "claude", "fake", "a", json.RawMessage(`{"x":1}`))
	if err != nil || !strings.HasPrefix(hubText(t, res), `a {"x":1} pid=`) {
		t.Fatalf("fake's a: %s %v", res, err)
	}
	res, err = h.Call(ctx, "claude", "web", "b", json.RawMessage(`{}`))
	if err != nil || hubText(t, res) != "remote s-1" {
		t.Fatalf("web's b: %s %v", res, err)
	}
	if _, err := h.Call(ctx, "claude", "fake", "b", json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), "turned off") {
		t.Errorf("a tool turned off ran: %v", err)
	}
	if _, err := h.Call(ctx, "codex", "web", "a", json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), "isn't switched on for codex") {
		t.Errorf("a server not ticked for codex ran: %v", err)
	}
	ok(t)(SetMCPHub(false))
	if len(h.Tools(ctx, "claude")) != 0 {
		t.Error("the hub lists tools after it was turned off")
	}
}
func TestHubServerDiesAndIdles(t *testing.T) {
	hubSandbox(t)
	fake := fakeStdio(t, "ok", nil)
	fake.Agents = []string{"claude"}
	ok(t)(SaveServer("", *fake))
	ok(t)(SetMCPHub(true))
	h := theHub{}
	ctx := context.Background()
	pid := func() string {
		t.Helper()
		res, err := h.Call(ctx, "claude", "fake", "a", json.RawMessage(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		return strings.SplitAfter(hubText(t, res), "pid=")[1]
	}
	p1 := pid()
	_, err := h.Call(ctx, "claude", "fake", "die", json.RawMessage(`{}`))
	if err == nil || !strings.Contains(err.Error(), "exited (5)") || !strings.Contains(err.Error(), "lost the database") {
		t.Fatalf("a server that died answered %v, want its exit and last line", err)
	}
	p2 := pid()
	if p2 == p1 {
		t.Fatalf("the call after it died ran in the dead server's pid %s", p1)
	}
	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	_, err = h.Call(short, "claude", "fake", "slow", json.RawMessage(`{}`))
	cancel()
	if err == nil || !strings.Contains(err.Error(), "didn't answer in time") {
		t.Fatalf("a call never answered gave %v", err)
	}
	if p := pid(); p != p2 {
		t.Errorf("a call that timed out restarted the server (%s, then %s)", p2, p)
	}
}
func TestHubLink(t *testing.T) {
	hubSandbox(t)
	want := strings.TrimRight(gateway.URL(), "/") + gateway.HubMCPAll
	link, err := HubLink("cursor")
	if err != nil {
		t.Fatal(err)
	}
	const cursor = "cursor://anysphere.cursor-deeplink/mcp/install?name=magpie&config="
	if !strings.HasPrefix(link, cursor) {
		t.Fatalf("cursor's link %q", link)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(link, cursor))
	if err != nil {
		t.Fatal(err)
	}
	var c map[string]string
	if err := json.Unmarshal(raw, &c); err != nil || len(c) != 1 || c["url"] != want {
		t.Fatalf("cursor's config %s (%v), want url %s", raw, err, want)
	}
	link, err = HubLink("vscode")
	if err != nil {
		t.Fatal(err)
	}
	q, found := strings.CutPrefix(link, "vscode:mcp/install?")
	if !found {
		t.Fatalf("vscode's link %q", link)
	}
	q, err = url.QueryUnescape(q)
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]string
	if err := json.Unmarshal([]byte(q), &v); err != nil || v["name"] != "magpie" || v["type"] != "http" || v["url"] != want || len(v) != 3 {
		t.Fatalf("vscode's config %s (%v), want magpie at %s", q, err, want)
	}
	if _, err := HubLink("javascript:alert(1)"); err == nil {
		t.Fatal("an app with no install link was given one")
	}
}
func codexCommand(t *testing.T, h, name string) string {
	t.Helper()
	var c struct {
		Servers map[string]struct {
			Command string `toml:"command"`
		} `toml:"mcp_servers"`
	}
	data, err := os.ReadFile(filepath.Join(h, ".codex", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := toml.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	return c.Servers[name].Command
}

func storedCommand(t *testing.T, name string) string {
	t.Helper()
	var l Library
	if err := json.Unmarshal([]byte(read(t, path())), &l); err != nil {
		t.Fatal(err)
	}
	for _, s := range l.MCP {
		if s.Name == name {
			return s.Command
		}
	}
	t.Fatalf("library.json has no %s", name)
	return ""
}

func TestOwnServerFromElsewhereRunsThisMagpie(t *testing.T) {
	h := sandbox(t)
	here := filepath.Join(h, "Programs", "Magpie", "magpie-windows-amd64.exe")
	if runtime.GOOS == "windows" {
		here += ".exe"
	}
	write(t, here, "")
	thisMagpie(t, here)
	stored := filepath.Join(h, "Downloads", "magpie-windows-amd64.exe")
	write(t, stored, "")
	if err := os.Remove(stored); err != nil {
		t.Fatal(err)
	}
	seedLibrary(t, Server{Name: settingsServerName, Transport: "stdio", Command: stored, Args: []string{"mcp", "settings"}, Agents: []string{"codex"}})
	v, err := load()
	if err != nil {
		t.Fatal(err)
	}
	if got := v.server(settingsServerName).Command; got != here {
		t.Fatalf("read as %q, want this magpie %q", got, here)
	}
	ok(t)(Sync())
	if got := codexCommand(t, h, settingsServerName); got != here {
		t.Errorf("Codex starts %q, want %q", got, here)
	}
	if got := storedCommand(t, settingsServerName); got != here {
		t.Errorf("library.json keeps %q, want %q", got, here)
	}
}

func TestSettingsServerCarriesPicaAddress(t *testing.T) {
	sandbox(t)
	thisMagpie(t, "/opt/pica")
	t.Setenv("PICA_ADDR", "127.0.0.1:4555")
	t.Setenv("MAGPIE_ADDR", "127.0.0.1:3425")
	s := Server{Name: settingsServerName, Command: magpieCommand, Args: []string{"mcp", "settings"}}
	selfCommand(&s)
	if !ownServer(&s) || carried(&s).Command != magpieCommand {
		t.Fatalf("Settings MCP is not portable: %+v", s)
	}
	if s.Env["PICA_ADDR"] != "127.0.0.1:4555" {
		t.Fatalf("Pica address not passed to its MCP server: %v", s.Env)
	}
	if _, ok := s.Env["MAGPIE_ADDR"]; ok {
		t.Fatalf("Magpie address leaked into Pica's MCP server: %v", s.Env)
	}
	t.Setenv("PICA_ADDR", "")
	serverWithoutAddress := Server{Command: magpieCommand, Args: []string{"mcp", "settings"}}
	selfCommand(&serverWithoutAddress)
	if len(serverWithoutAddress.Env) != 0 {
		t.Fatalf("inherited Magpie address used without PICA_ADDR: %v", serverWithoutAddress.Env)
	}
}

func TestUsersOwnServerStaysAsItIs(t *testing.T) {
	h := sandbox(t)
	here := filepath.Join(h, "Programs", "magpie")
	write(t, here, "")
	thisMagpie(t, here)
	otherBuild := filepath.Join(h, "dev", "magpie-dev")
	write(t, otherBuild, "")
	mine := map[string]string{
		"gone-tool":    `C:\Users\me\tools\imagetool.exe`,
		"magpie-cli":   `C:\Users\me\tools\magpie-helper.exe`,
		"pinned-build": otherBuild,
		"npx-server":   "npx",
	}
	seedLibrary(t,
		Server{Name: "gone-tool", Transport: "stdio", Command: mine["gone-tool"], Args: []string{"mcp", "settings"}, Agents: []string{"codex"}},
		Server{Name: "magpie-cli", Transport: "stdio", Command: mine["magpie-cli"], Args: []string{"serve"}, Agents: []string{"codex"}},
		Server{Name: "pinned-build", Transport: "stdio", Command: mine["pinned-build"], Args: []string{"mcp", "settings"}, Agents: []string{"codex"}},
		Server{Name: "npx-server", Transport: "stdio", Command: "npx", Args: []string{"-y", "@mcp/fs"}, Agents: []string{"codex"}},
	)
	ok(t)(Sync())
	for name, want := range mine {
		if got := storedCommand(t, name); got != want {
			t.Errorf("%s: library.json has %q, want the user's %q", name, got, want)
		}
		if got := codexCommand(t, h, name); got != want {
			t.Errorf("%s: Codex starts %q, want the user's %q", name, got, want)
		}
	}
}

// Old libraries can still name a deleted built-in's server. That is inert
// compatibility data: its command is repaired if it is a magpie binary,
// and no image tool is registered again.
func TestOldMCPImageLibraryEntryIsOnlyCompatibilityData(t *testing.T) {
	sandbox(t)
	seedLibrary(t, Server{Name: "magpie-image", Transport: "stdio", Command: "/gone/magpie", Args: []string{"mcp", "image"}, Agents: []string{"codex"}})
	ok(t)(Sync())
	l, err := load()
	if err != nil {
		t.Fatal(err)
	}
	if got := l.server("magpie-image"); got == nil {
		t.Fatal("the old Library entry was not preserved")
	}
	for _, m := range featured {
		if m.ID == "magpie-image" {
			t.Fatal("the deleted image tool was registered again")
		}
	}
}

func TestWSLTargets(t *testing.T) {
	h := wslSandbox(t)
	want := map[string][3]string{
		wslCodex:  {".codex/AGENTS.md", ".codex/config.toml", ".codex/skills"},
		wslClaude: {".claude/CLAUDE.md", ".claude.json", ".claude/skills"},
		wslPi:     {".pi/agent/AGENTS.md", ".pi/agent/mcp.json", ".pi/agent/skills"},
		wslOmO:    {".omo/agent/AGENTS.md", ".omo/agent/mcp.json", ".omo/agent/skills"},
	}
	for id, w := range want {
		tg := targetByID(id)
		if tg == nil {
			t.Fatalf("%s isn't a target: %v", id, ids(Targets()))
		}
		mcp := ""
		if tg.MCP != nil {
			mcp = tg.MCP.Path
		}
		at := func(rel string) string {
			if rel == "" {
				return ""
			}
			return filepath.Join(h, rel)
		}
		if tg.Instructions != at(w[0]) || mcp != at(w[1]) || tg.Skills != at(w[2]) || tg.Copy {
			t.Errorf("%s: %+v (mcp %s)", id, tg, mcp)
		}
	}
	for _, kind := range []string{"instructions", "mcp", "skills"} {
		if id, err := Takes("Codex · WSL Ubuntu-24.04", kind); err != nil || id != wslCodex {
			t.Errorf("Takes %s: %s %v", kind, id, err)
		}
	}
	if tg := targetOf(&agent.Agent{ID: "codex@wsl:Stopped", WSL: "Stopped"}); tg != nil {
		t.Errorf("stopped distro: %+v", tg)
	}
}

func TestWSLServers(t *testing.T) {
	h := wslSandbox(t)
	ok(t)(SaveServer("", Server{Name: "fetch", Transport: "stdio", Command: "uvx", Args: []string{"mcp-server-fetch"},
		Agents: []string{"codex", wslCodex, wslClaude, wslOmO}}))
	if s := read(t, filepath.Join(h, ".codex/config.toml")); !strings.Contains(s, "[mcp_servers.fetch]") || !strings.Contains(s, `command = "uvx"`) || !strings.Contains(s, `model = "gpt-5.5"`) {
		t.Errorf("codex@wsl config.toml:\n%s", s)
	}
	if s := read(t, filepath.Join(h, ".claude.json")); !strings.Contains(s, `"fetch"`) || !strings.Contains(s, `"uvx"`) {
		t.Errorf("claude@wsl .claude.json:\n%s", s)
	}
	if s := read(t, filepath.Join(h, ".omo/agent/mcp.json")); !strings.Contains(s, `"fetch"`) {
		t.Errorf("omo@wsl mcp.json:\n%s", s)
	}
	res, err := SaveServer("", Server{Name: "win", Transport: "stdio", Command: `C:\Program Files\nodejs\npx.cmd`, Args: []string{"x"},
		Agents: []string{"codex", wslCodex}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Problems) != 1 || res.Problems[0].Agent != wslCodex || res.Problems[0].What != "mcp:win" {
		t.Errorf("problems: %+v", res.Problems)
	}
	if strings.Contains(read(t, filepath.Join(h, ".codex/config.toml")), "mcp_servers.win") {
		t.Error("the Windows program was given to codex@wsl")
	}
	if !strings.Contains(read(t, filepath.Join(home(), ".codex/config.toml")), "mcp_servers.win") {
		t.Error("this machine's codex didn't get it")
	}
}

func TestCarriedSettingsServerIsEachComputersMagpie(t *testing.T) {
	h := sandbox(t)
	mac := filepath.Join(h, "mac", "Magpie.app", "Contents", "MacOS", "magpie")
	win := filepath.Join(h, "win", "magpie-windows-amd64.exe")
	write(t, mac, "")
	write(t, win, "")
	own := func(cmd string) Server {
		return Server{Name: settingsServerName, Transport: "stdio", Command: cmd, Args: []string{"mcp", "settings"}, Agents: []string{"codex"}}
	}
	user := Server{Name: "fs", Transport: "stdio", Command: "npx", Args: []string{"-y", "@mcp/fs"}, Agents: []string{"codex"}}
	thisMagpie(t, mac)
	seedLibrary(t, own(mac), user)
	onMac, err := Collect()
	if err != nil {
		t.Fatal(err)
	}
	thisMagpie(t, win)
	seedLibrary(t, own(win), user)
	onWin, err := Collect()
	if err != nil {
		t.Fatal(err)
	}
	if mustJSON(t, onMac) != mustJSON(t, onWin) {
		t.Fatalf("one library carried two ways:\n%s\n%s", mustJSON(t, onMac), mustJSON(t, onWin))
	}
	for _, s := range onMac.MCP {
		if s.Name == settingsServerName && s.Command != magpieCommand {
			t.Errorf("carried as %q, want %q", s.Command, magpieCommand)
		}
	}
	ok(t)(Put(onMac))
	if got := storedCommand(t, settingsServerName); got != win {
		t.Errorf("library.json keeps %q, want %q", got, win)
	}
	if got := codexCommand(t, h, settingsServerName); got != win {
		t.Errorf("Codex starts %q, want %q", got, win)
	}
	old := *onMac
	old.MCP = []*Server{{Name: settingsServerName, Transport: "stdio", Command: "/Volumes/gone-1439/Magpie.app/Contents/MacOS/magpie", Args: []string{"mcp", "settings"}, Agents: []string{"codex"}}}
	ok(t)(Put(&old))
	if got := codexCommand(t, h, settingsServerName); got != win {
		t.Errorf("an old bundle: Codex starts %q, want %q", got, win)
	}
}

func TestSettingsServerIsOptInAndHereOnly(t *testing.T) {
	sandbox(t)
	list, err := MarketServers("")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(list, func(m MarketServer) bool { return m.ID == settingsServerName && m.OptIn }) {
		t.Fatalf("%s not in Discover as opt-in: %+v", settingsServerName, list)
	}
	ok(t)(InstallServer(settingsServerName, nil, []string{"claude"}))
	l, err := load()
	if err != nil {
		t.Fatal(err)
	}
	s := l.server(settingsServerName)
	if s == nil || strings.Join(s.Args, " ") != "mcp settings" || !hereOnly(s) || !hubServerOf(s).HereOnly {
		t.Fatalf("settings server: %+v", s)
	}
	if !strings.HasPrefix(s.Command, "/") {
		t.Fatalf("the settings server didn't get this program's path: %q", s.Command)
	}
	other := Server{Name: "conf", Transport: "stdio", Command: "/opt/other/magpie", Args: []string{"mcp", "settings"}}
	if serverKey(&other) != serverKey(s) {
		t.Fatalf("keys %q and %q", serverKey(&other), serverKey(s))
	}
}

func TestThirdPartyMemoryServersStayInstallable(t *testing.T) {
	sandbox(t)
	ok(t)(InstallServer("nowledge-mem", nil, []string{"claude"}))
	if _, err := InstallServer("everme-memory", nil, []string{"claude"}); err == nil {
		t.Fatal("EverMe added without its token")
	}
	ok(t)(InstallServer("everme-memory", map[string]string{"EVERME_AGENT_ID": "agt_1", "EVERME_AGENT_TOKEN": "evt_x"}, []string{"claude"}))
	l, err := load()
	if err != nil {
		t.Fatal(err)
	}
	n, e := l.server("nowledge-mem"), l.server("everme-memory")
	if n == nil || n.Transport != "http" || n.URL != "http://127.0.0.1:14242/mcp" {
		t.Fatalf("nowledge %+v", n)
	}
	if e == nil || e.Command != "npx" || strings.Join(e.Args, " ") != "-y @everme/memory-mcp" || e.Env["EVERME_AGENT_TOKEN"] != "evt_x" {
		t.Fatalf("everme %+v", e)
	}
}

func TestHubDirectServerStaysInEachAgentConfig(t *testing.T) {
	h := hubSandbox(t)
	claude := filepath.Join(h, ".claude.json")
	codex := filepath.Join(h, ".codex/config.toml")
	write(t, claude, `{"mcpServers": {"mine": {"command": "x"}}}`)
	write(t, codex, "")
	ok(t)(SaveServer("", Server{Name: "index", Transport: "stdio", Command: "npx", Args: []string{"-y", "indexer"}, Agents: []string{"claude", "codex"}, Hub: HubDirect}))
	ok(t)(SaveServer("", Server{Name: "web", Transport: "http", URL: "https://example.com/mcp", Agents: []string{"claude", "codex"}, Hub: "shared"}))
	entries := func(id string) map[string]map[string]any {
		t.Helper()
		e, err := targetByID(id).MCP.entries()
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	names := func(id string) []string {
		var out []string
		for k := range entries(id) {
			out = append(out, k)
		}
		slices.Sort(out)
		return out
	}
	before := map[string]string{}
	for _, id := range []string{"claude", "codex"} {
		b, _ := json.Marshal(entries(id)["index"])
		before[id] = string(b)
	}
	ok(t)(SetMCPHub(true))
	for id, want := range map[string][]string{"claude": {"index", HubEntry, "mine"}, "codex": {"index", HubEntry}} {
		if got := names(id); !slices.Equal(got, want) {
			t.Fatalf("%s with the hub on: %v, want %v\n%s\n%s", id, got, want, read(t, claude), read(t, codex))
		}
	}
	for _, id := range []string{"claude", ""} {
		var got []string
		for _, s := range hubServers(id) {
			got = append(got, s.Name)
		}
		if !slices.Equal(got, []string{"web"}) {
			t.Errorf("the hub serves %q: %v, want only web", id, got)
		}
	}
	ok(t)(ServerHub("index", false))
	for _, id := range []string{"claude", "codex"} {
		if got := names(id); slices.Contains(got, "index") || !slices.Contains(got, HubEntry) {
			t.Fatalf("%s with index shared: %v\n%s\n%s", id, got, read(t, claude), read(t, codex))
		}
	}
	ok(t)(ServerHub("index", true))
	ok(t)(ServerHub("web", true))
	if got := names("claude"); !slices.Equal(got, []string{"index", "mine", "web"}) {
		t.Fatalf("claude with every server direct: %v\n%s", got, read(t, claude))
	}
	if got := names("codex"); !slices.Equal(got, []string{"index", "web"}) {
		t.Fatalf("codex with every server direct: %v\n%s", got, read(t, codex))
	}
	for _, id := range []string{"claude", "codex"} {
		b, _ := json.Marshal(entries(id)["index"])
		if string(b) != before[id] {
			t.Errorf("%s's direct entry changed: %s, was %s", id, b, before[id])
		}
	}
}
