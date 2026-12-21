package library

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/gateway"
)

func hubSandbox(t *testing.T) string {
	t.Helper()
	h := sandbox(t)
	t.Cleanup(hubStopAll)
	t.Cleanup(resyncs.Wait)
	return h
}

func resetCards(t *testing.T) {
	t.Helper()
	cards.Lock()
	cards.m, cards.path = nil, ""
	cards.Unlock()
	t.Cleanup(func() {
		cards.Lock()
		cards.m, cards.path = nil, ""
		cards.Unlock()
	})
}

func hubText(t *testing.T, res json.RawMessage) string {
	t.Helper()
	var r struct {
		Content []struct{ Text string } `json:"content"`
	}
	if err := json.Unmarshal(res, &r); err != nil || len(r.Content) == 0 {
		t.Fatalf("result %s: %v", res, err)
	}
	return r.Content[0].Text
}

func hubNames(ts []gateway.HubTool) []string {
	var out []string
	for _, tool := range ts {
		out = append(out, tool.Server+"/"+tool.Tool)
	}
	slices.Sort(out)
	return out
}

func registryEntry(t *testing.T, s string) *registryServer {
	t.Helper()
	var r registryServer
	if err := json.Unmarshal([]byte(s), &r); err != nil {
		t.Fatal(err)
	}
	return &r
}

func valueOf(o ordered, k string) (any, bool) {
	for _, e := range o {
		if e.k == k {
			return e.v, true
		}
	}
	return nil, false
}

func viewOf(t *testing.T, id string) *AgentView {
	t.Helper()
	v, err := Read(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range v.Agents {
		if a.ID == id {
			return &a
		}
	}
	return nil
}

func wslSubagentAgents(t *testing.T) map[string]SubagentAgentView {
	t.Helper()
	v, err := Read(nil)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]SubagentAgentView{}
	for _, a := range v.SubagentAgents {
		if strings.Contains(a.ID, "@wsl:") {
			m[a.ID] = a
		}
	}
	return m
}

func wslHookAgents(t *testing.T) map[string]HookAgentView {
	t.Helper()
	v, err := Read(nil)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]HookAgentView{}
	for _, a := range v.HookAgents {
		if strings.Contains(a.ID, "@wsl:") {
			m[a.ID] = a
		}
	}
	return m
}

func thisMagpie(t *testing.T, exe string) {
	t.Helper()
	old := selfExe
	selfExe = func() (string, error) { return exe, nil }
	t.Cleanup(func() { selfExe = old })
}

func seedLibrary(t *testing.T, servers ...Server) {
	t.Helper()
	l := Library{MCP: []*Server{}, Applied: map[string]*Applied{}}
	for i := range servers {
		l.MCP = append(l.MCP, &servers[i])
	}
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	write(t, path(), string(b))
}

func wslSandbox(t *testing.T) string {
	t.Helper()
	sandbox(t)
	root := t.TempDir()
	homeDir := filepath.Join(root, "home", "me")
	write(t, filepath.Join(homeDir, ".codex", "config.toml"), "model = \"gpt-5.5\"\n")
	write(t, filepath.Join(homeDir, ".claude", "settings.json"), "{}\n")
	write(t, filepath.Join(homeDir, ".pi", "agent", "settings.json"), "{}\n")
	write(t, filepath.Join(homeDir, ".omo", "agent", "settings.json"), "{}\n")
	t.Cleanup(agent.FakeWSL(map[string]string{
		"Ubuntu-24.04": "home:/home/me\ndir:.codex\ndir:.claude\ndir:.pi\ndir:.omo\n",
	}, map[string]string{"Ubuntu-24.04": root}))
	return homeDir
}

const (
	wslCodex  = "codex@wsl:Ubuntu-24.04"
	wslClaude = "claude@wsl:Ubuntu-24.04"
	wslPi     = "pi@wsl:Ubuntu-24.04"
	wslOmO    = "omo@wsl:Ubuntu-24.04"
)
