package library

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/gateway"
)

func TestHubEntrySwapPreservesAgentOwnConfig(t *testing.T) {
	h := hubSandbox(t)
	claude := filepath.Join(h, ".claude.json")
	write(t, claude, `{"numStartups": 3, "mcpServers": {"mine": {"command": "x"}}}`)
	codex := filepath.Join(h, ".codex/config.toml")
	write(t, codex, "[mcp_servers.magpie]\ncommand = \"their-own\"\n")
	ok(t)(SaveServer("", Server{Name: "fs", Transport: "stdio", Command: "npx", Args: []string{"-y", "fs"}, Agents: []string{"claude", "codex"}}))
	ok(t)(SaveServer("", Server{Name: "web", Transport: "http", URL: "https://example.com/mcp", Agents: []string{"claude"}}))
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
	if got := names("claude"); !slices.Equal(got, []string{"fs", "mine", "web"}) {
		t.Fatalf("claude before: %v", got)
	}
	ok(t)(SetMCPHub(true))
	if got := names("claude"); !slices.Equal(got, []string{"magpie", "mine"}) {
		t.Fatalf("claude with the hub on: %v\n%s", got, read(t, claude))
	}
	if u, _ := entries("claude")["magpie"]["url"].(string); !strings.HasSuffix(u, gateway.HubMCPPath+"claude") {
		t.Errorf("claude's hub entry: %v", entries("claude")["magpie"])
	}
	if got := names("codex"); !slices.Equal(got, []string{"fs", "magpie"}) || entries("codex")["magpie"]["command"] != "their-own" {
		t.Fatalf("codex's own magpie entry was overwritten: %v\n%s", got, read(t, codex))
	}
	ok(t)(SetMCPHub(false))
	if got := names("claude"); !slices.Equal(got, []string{"fs", "mine", "web"}) {
		t.Fatalf("claude with the hub off: %v\n%s", got, read(t, claude))
	}
	if !strings.Contains(read(t, claude), `"numStartups": 3`) {
		t.Errorf("claude's own keys lost:\n%s", read(t, claude))
	}
}

func TestHubConnectAndNameTaken(t *testing.T) {
	h := hubSandbox(t)
	claude := filepath.Join(h, ".claude.json")
	write(t, claude, `{"mcpServers": {}}`)
	ok(t)(SaveServer("", Server{Name: "fs", Transport: "stdio", Command: "npx", Args: []string{"-y", "fs"}}))
	ok(t)(SetMCPHub(true))
	hubState := func() string {
		t.Helper()
		v, err := Read(nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range v.Agents {
			if a.ID == "claude" {
				return a.Hub
			}
		}
		t.Fatal("no claude in the view")
		return ""
	}
	if got := hubState(); got != "" {
		t.Fatalf("claude given no server: hub %q", got)
	}
	if strings.Contains(read(t, claude), `"magpie"`) {
		t.Fatalf("unconnected agent has a hub entry:\n%s", read(t, claude))
	}
	ok(t)(EveryServerAgents([]string{"claude"}, true))
	if got := hubState(); got != "on" {
		t.Fatalf("connected agent: hub %q", got)
	}
	e, err := targetByID("claude").MCP.entries()
	if err != nil {
		t.Fatal(err)
	}
	if u, _ := e["magpie"]["url"].(string); !strings.HasSuffix(u, gateway.HubMCPPath+"claude") || e["fs"] != nil {
		t.Fatalf("connected claude:\n%s", read(t, claude))
	}
	ok(t)(SaveServer("", Server{Name: "magpie", Transport: "stdio", Command: "npx", Args: []string{"x"}, Agents: []string{"codex"}}))
	ce, err := targetByID("codex").MCP.entries()
	if err != nil {
		t.Fatal(err)
	}
	if ce["magpie"]["command"] != "npx" {
		t.Errorf("the library's own magpie entry was replaced: %v", ce["magpie"])
	}
}

func TestHubSessionsAndServerClassification(t *testing.T) {
	for _, c := range []struct {
		server Server
		want   bool
	}{
		{Server{Transport: "stdio", Command: "npx", Args: []string{"server-filesystem"}}, false},
		{Server{Transport: "stdio", Command: "magpie", Args: []string{"mcp", "image"}}, false},
		{Server{Transport: "http", URL: "http://10.0.0.2:3425/mcp/magpie/hub"}, true},
		{Server{Transport: "http", URL: "http://10.0.0.2:3425/mcp/magpie/hub/claude"}, true},
		{Server{Transport: "http", URL: "https://example.com/x/mcp/magpie/hub"}, false},
	} {
		if got := keepsSession(&c.server); got != c.want {
			t.Errorf("%+v: keepsSession = %v, want %v", c.server, got, c.want)
		}
	}
	settings := hubServerOf(&Server{Transport: "stdio", Command: "magpie", Args: []string{"mcp", "settings"}})
	if !settings.HereOnly || !settings.Program {
		t.Errorf("Settings MCP classification: %+v", settings)
	}
	oldImage := hubServerOf(&Server{Transport: "stdio", Command: "magpie", Args: []string{"mcp", "image"}})
	if !oldImage.HereOnly || !oldImage.Program {
		t.Errorf("old image entry is still inert compatibility data: %+v", oldImage)
	}
	remote := hubServerOf(&Server{Transport: "http", URL: "http://10.0.0.2:3425/mcp/magpie/hub"})
	if !remote.HereOnly || remote.Program {
		t.Errorf("another router's classification: %+v", remote)
	}
	ordinary := hubServerOf(&Server{Transport: "stdio", Command: "npx", Args: []string{"server-filesystem"}})
	if ordinary.HereOnly || !ordinary.Program {
		t.Errorf("ordinary MCP classification: %+v", ordinary)
	}
}

func TestHubSendsSessionToAnotherRouter(t *testing.T) {
	hubSandbox(t)
	metas := make(chan string, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m struct {
			ID     *int   `json:"id"`
			Method string `json:"method"`
			Params struct {
				Meta json.RawMessage `json:"_meta"`
			} `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if m.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "s-1")
		}
		w.Header().Set("Content-Type", "application/json")
		switch m.Method {
		case "initialize":
			w.Write([]byte(`{"jsonrpc":"2.0","id":` + strconv.Itoa(*m.ID) + `,"result":{"protocolVersion":"2025-06-18","capabilities":{"tools":{}}}}`))
		case "tools/list":
			w.Write([]byte(`{"jsonrpc":"2.0","id":` + strconv.Itoa(*m.ID) + `,"result":{"tools":[{"name":"a"}]}}`))
		case "tools/call":
			metas <- string(m.Params.Meta)
			w.Write([]byte(`{"jsonrpc":"2.0","id":` + strconv.Itoa(*m.ID) + `,"result":{"content":[{"type":"text","text":"ok"}]}}`))
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	t.Cleanup(srv.Close)
	ok(t)(SaveServer("", Server{Name: "router", Transport: "http", URL: srv.URL + gateway.HubMCPAll, Agents: []string{"claude"}}))
	ok(t)(SetMCPHub(true))
	hub := theHub{}
	ctx := context.Background()
	if _, err := hub.Call(gateway.WithHubCaller(ctx, gateway.HubCaller{Session: "hub-claude-one"}), "claude", "router", "a", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if got := <-metas; got != `{"magpie/session":"hub-claude-one"}` {
		t.Errorf("another router was sent _meta %q", got)
	}
	if _, err := hub.Call(ctx, "claude", "router", "a", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if got := <-metas; got != "" {
		t.Errorf("no session: another router was sent _meta %q", got)
	}
}

func TestWSLInstructionsAndStoppedBehavior(t *testing.T) {
	const distro = "Ubuntu-24.04"
	h := wslSandbox(t)
	write(t, filepath.Join(h, ".codex/AGENTS.md"), "Mine.\n")
	shared, extra := "Be brief.", "Use apt."
	res := ok(t)(SaveInstructions(InstructionsChange{Shared: &shared, Agents: []string{wslCodex}, Extra: map[string]*string{wslCodex: &extra}}))
	if s := read(t, filepath.Join(h, ".codex/AGENTS.md")); !strings.HasPrefix(s, "Mine.\n") || !strings.Contains(s, "Be brief.\n\nUse apt.") {
		t.Errorf("codex@wsl AGENTS.md:\n%s", s)
	}
	for _, dir := range []string{filepath.Dir(extraPath(wslCodex)), res.Backup} {
		es, _ := os.ReadDir(dir)
		var names []string
		for _, e := range es {
			names = append(names, e.Name())
		}
		if !slices.ContainsFunc(names, func(n string) bool { return strings.HasPrefix(n, "codex@wsl") && !strings.Contains(n, ":") }) {
			t.Errorf("%s: %v", dir, names)
		}
	}
	root := filepath.Dir(filepath.Dir(h))
	away := root + ".away"
	agent.StopFakeWSL(distro)
	if err := os.Rename(root, away); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := os.Stat(away); err == nil {
			os.Rename(away, root)
		}
		agent.StartFakeWSL(distro)
	})
	runs := agent.FakeWSLRuns(distro)
	if v := viewOf(t, wslCodex); v == nil || v.Asleep != distro || v.Unseen || v.Path != filepath.Join(h, ".codex", "AGENTS.md") {
		t.Errorf("stopped Codex row: %+v", v)
	}
	if tg := targetByID(wslCodex); tg != nil {
		t.Errorf("stopped distro is still a target: %+v", tg)
	}
	if n := agent.FakeWSLRuns(distro); n != runs {
		t.Errorf("stopped distro was probed %d times", n-runs)
	}
	if err := os.Rename(away, root); err != nil {
		t.Fatal(err)
	}
	agent.StartFakeWSL(distro)
	if res, err := Woken(); err != nil || res == nil {
		t.Fatalf("no sync once the distro started: %+v %v", res, err)
	}
}

func TestWSLStoppedHooksAndSubagents(t *testing.T) {
	const distro = "Ubuntu-24.04"
	h := wslSandbox(t)
	runningHooks := wslHookAgents(t)
	runningSubagents := wslSubagentAgents(t)
	if len(runningHooks) == 0 || runningHooks[wslCodex].No == "" || !runningHooks[wslCodex].WSL {
		t.Fatalf("WSL hooks while running: %+v", runningHooks)
	}
	if len(runningSubagents) == 0 || runningSubagents[wslClaude].Dir != filepath.Join(h, ".claude", "agents") {
		t.Fatalf("WSL subagents while running: %+v", runningSubagents)
	}
	agent.StopFakeWSL(distro)
	root := filepath.Dir(filepath.Dir(h))
	away := root + ".away"
	if err := os.Rename(root, away); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := os.Stat(away); err == nil {
			os.Rename(away, root)
		}
		agent.StartFakeWSL(distro)
	})
	runs := agent.FakeWSLRuns(distro)
	stoppedHooks := wslHookAgents(t)
	stoppedSubagents := wslSubagentAgents(t)
	for id, a := range stoppedSubagents {
		if a.Asleep != distro {
			t.Errorf("subagent row %s while stopped: %+v", id, a)
		}
		a.Asleep = ""
		stoppedSubagents[id] = a
	}
	if !reflect.DeepEqual(stoppedHooks, runningHooks) {
		t.Errorf("stopped hooks %+v, running %+v", stoppedHooks, runningHooks)
	}
	if !reflect.DeepEqual(stoppedSubagents, runningSubagents) {
		t.Errorf("stopped subagents %+v, running %+v", stoppedSubagents, runningSubagents)
	}
	l, err := load()
	if err != nil {
		t.Fatal(err)
	}
	l.Hooks = append(l.Hooks, &Hook{Name: "notify", Event: "turn-end", Command: "notify-send done", Agents: []string{wslCodex}})
	if err := l.save(); err != nil {
		t.Fatal(err)
	}
	if _, err := SaveSubagent("", Subagent{Name: "reviewer", Description: "Reviews a diff", Prompt: "Review it.", Agents: []string{wslClaude}}); err != nil {
		t.Fatal(err)
	}
	if n := agent.FakeWSLRuns(distro); n != runs {
		t.Errorf("stopped distro was probed %d times", n-runs)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Errorf("something was written into the stopped distro: %v", err)
	}
	if err := os.Rename(away, root); err != nil {
		t.Fatal(err)
	}
	agent.StartFakeWSL(distro)
	res, err := Woken()
	if err != nil || res == nil {
		t.Fatalf("no sync once the distro started: %+v %v", res, err)
	}
	if s := read(t, filepath.Join(h, ".claude", "agents", "reviewer.md")); !strings.Contains(s, "Review it.") {
		t.Errorf("subagent was not written once the distro started:\n%s", s)
	}
}

func TestLinuxHomeFromWSLPaths(t *testing.T) {
	for in, want := range map[string]string{
		`\\wsl.localhost\Ubuntu\home\me`: "/home/me",
		`\\wsl$\Ubuntu-24.04\root`:       "/root",
		`\\WSL.LOCALHOST\Ubuntu`:         "/",
		`C:\Users\me`:                    "",
		"/tmp/x/home/me":                 "",
	} {
		if got := linuxHome(in); got != want {
			t.Errorf("linuxHome(%s) = %q, want %q", in, got, want)
		}
	}
}
