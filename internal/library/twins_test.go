package library

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// One twin switched on in Instructions keeps the file it shares with a
// twin switched off, whichever comes first, and an emptied shared file is
// written again on the next sync.
func TestSharedInstructionsFileAcrossTwins(t *testing.T) {
	for _, on := range []string{"twin-app", "twin-cli"} {
		t.Run(on, func(t *testing.T) {
			h := sandbox(t)
			cfg := plugTwinPair(t, h)
			p := filepath.Join(cfg, "AGENTS.md")
			want := blockBegin + "\nUse tabs.\n" + blockEnd + "\n"
			shared := "Use tabs."
			ok(t)(SaveInstructions(InstructionsChange{Shared: &shared, Agents: []string{on}}))
			if s := read(t, p); s != want {
				t.Fatalf("after the switch:\n%q", s)
			}
			ok(t)(Sync())
			if s := read(t, p); s != want {
				t.Fatalf("after a sync:\n%q", s)
			}
			write(t, p, "")
			ok(t)(Sync())
			if s := read(t, p); s != want {
				t.Fatalf("a sync didn't write the emptied file again:\n%q", s)
			}
			ok(t)(SaveInstructions(InstructionsChange{Agents: []string{}}))
			if s := read(t, p); s != "" {
				t.Errorf("both off:\n%q", s)
			}
		})
	}
}

// Two agents sharing one skills folder and one MCP file are treated as one
// choice: giving a skill or server to either gives it to both, switching
// from one to the other keeps it for both, and taking it from one takes it
// from both, while ~/.agents/skills holders remain independent choices.
func TestTwinsAreOneChoice(t *testing.T) {
	h := sandbox(t)
	write(t, filepath.Join(h, ".twin-app", "client.json"), "{}")
	write(t, filepath.Join(h, ".twin-cli", "client.json"), "{}")
	write(t, filepath.Join(h, ".shared-a", "client.json"), "{}")
	plugAgents(t, h, twinAppSrc, twinCLISrc, `export const agent = {
  id: "shared-a", name: "Shared A", dir: "~/.shared-a", config: "~/.shared-a/client.json", model: "model",
  library: { skills: "~/.agents/skills" }
};`)
	cfg := filepath.Join(h, ".twin-shared")
	both := []string{"twin-app", "twin-cli"}
	agentsOf := func(kind, name string) []string {
		t.Helper()
		v, err := Read(nil)
		if err != nil {
			t.Fatal(err)
		}
		if kind == "skill" {
			for _, s := range v.Skills {
				if s.Name == name {
					return slices.Sorted(slices.Values(s.Agents))
				}
			}
		} else {
			for _, s := range v.Servers {
				if s.Name == name {
					return slices.Sorted(slices.Values(s.Agents))
				}
			}
		}
		t.Fatalf("no %s %s", kind, name)
		return nil
	}
	mcp := filepath.Join(cfg, "mcp.json")
	inFile := func() bool {
		t.Helper()
		var f struct {
			MCPServers map[string]any `json:"mcpServers"`
		}
		if b, err := os.ReadFile(mcp); err == nil && len(b) > 0 {
			if err := json.Unmarshal(b, &f); err != nil {
				t.Fatal(err)
			}
		}
		return f.MCPServers["fs"] != nil
	}

	v, err := Read(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range v.Agents {
		switch a.ID {
		case "twin-app", "twin-cli":
			other := "twin-app"
			if a.ID == "twin-app" {
				other = "twin-cli"
			}
			if !slices.Equal(a.SameSkills, []string{other}) || !slices.Equal(a.SameMCP, []string{other}) {
				t.Errorf("%s: same skills %v, same MCP %v", a.ID, a.SameSkills, a.SameMCP)
			}
		case "shared-a":
			if len(a.SameSkills) > 0 {
				t.Errorf("shared-a has twins: %v", a.SameSkills)
			}
		}
	}

	skill(t, filepath.Join(h, "src", "pdf"), "pdf", "PDFs")
	ok(t)(InstallSkills(filepath.Join(h, "src"), []string{"pdf"}, []string{"twin-app"}))
	if a := agentsOf("skill", "pdf"); !slices.Equal(a, both) {
		t.Errorf("given to twin-app: %v, want both", a)
	}
	ok(t)(SkillAgents("pdf", []string{"twin-cli"}))
	if a := agentsOf("skill", "pdf"); !slices.Equal(a, both) {
		t.Errorf("switched to twin-cli: %v, want both", a)
	}
	ok(t)(SkillAgents("pdf", []string{"twin-app", "claude"}))
	if a := agentsOf("skill", "pdf"); !slices.Equal(a, []string{"claude", "twin-app", "twin-cli"}) {
		t.Errorf("one of the two named: %v, want claude and both", a)
	}
	ok(t)(EverySkillAgents([]string{"twin-cli"}, false))
	if a := agentsOf("skill", "pdf"); !slices.Equal(a, []string{"claude"}) {
		t.Errorf("all off for twin-cli: %v, want only claude", a)
	}
	if _, err := os.Lstat(filepath.Join(cfg, "skills", "pdf")); !os.IsNotExist(err) {
		t.Errorf("the folder both read keeps the skill: %v", err)
	}

	ok(t)(SaveServer("", Server{Name: "fs", Transport: "stdio", Command: "npx", Args: []string{"-y", "@mcp/fs"}, Agents: []string{"twin-app"}}))
	if a := agentsOf("server", "fs"); !slices.Equal(a, both) || !inFile() {
		t.Errorf("given to twin-app: %v, in the file %v", a, inFile())
	}
	ok(t)(ServerAgents("fs", []string{"twin-cli"}))
	if a := agentsOf("server", "fs"); !slices.Equal(a, both) || !inFile() {
		t.Errorf("switched to twin-cli: %v, in the file %v", a, inFile())
	}
	r, err := Sync()
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(r.Changed, "twin-app") || slices.Contains(r.Changed, "twin-cli") {
		t.Errorf("a sync with nothing changed wrote %v", r.Changed)
	}
	ok(t)(EveryServerAgents([]string{"twin-app"}, false))
	if a := agentsOf("server", "fs"); len(a) != 0 || inFile() {
		t.Errorf("all off for twin-app: %v, in the file %v", a, inFile())
	}
	ok(t)(EveryServerAgents([]string{"twin-cli"}, true))
	if a := agentsOf("server", "fs"); !slices.Equal(a, both) || !inFile() {
		t.Errorf("Turn all on for twin-cli: %v, in the file %v", a, inFile())
	}

	func() {
		mu.Lock()
		defer mu.Unlock()
		l, err := load()
		if err != nil {
			t.Fatal(err)
		}
		l.server("fs").Agents = []string{"twin-cli"}
		if err := l.save(); err != nil {
			t.Fatal(err)
		}
	}()
	for range 2 {
		ok(t)(Sync())
		if !inFile() {
			t.Fatal("a server ticked for twin-cli alone left the file both share")
		}
	}
	r, err = Sync()
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(r.Changed, "twin-app") || slices.Contains(r.Changed, "twin-cli") {
		t.Errorf("one ticked for twin-cli alone is written again on each sync: %v", r.Changed)
	}
}

func TestTwinAloneHasNoTwin(t *testing.T) {
	h := sandbox(t)
	plugTwinAppOnly(t, h)
	skill(t, filepath.Join(h, "src", "pdf"), "pdf", "PDFs")
	ok(t)(InstallSkills(filepath.Join(h, "src"), []string{"pdf"}, []string{"twin-app"}))
	v, err := Read(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range v.Skills {
		if s.Name == "pdf" && !slices.Equal(s.Agents, []string{"twin-app"}) {
			t.Errorf("agents: %v", s.Agents)
		}
	}
	for _, a := range v.Agents {
		if a.ID == "twin-app" && (len(a.SameSkills) > 0 || len(a.SameMCP) > 0) {
			t.Errorf("twins with twin-app alone: %v %v", a.SameSkills, a.SameMCP)
		}
	}
}

// With the MCP router on, twin agents share one router entry in the file
// they both read, written once without churn on subsequent syncs.
func TestTwinsShareOneRouterEntry(t *testing.T) {
	h := hubSandbox(t)
	cfg := plugTwinPair(t, h)
	ok(t)(SaveServer("", Server{Name: "fs", Transport: "stdio", Command: "npx", Args: []string{"-y", "@mcp/fs"}, Agents: []string{"twin-cli"}}))
	ok(t)(SetMCPHub(true))
	p := filepath.Join(cfg, "mcp.json")
	if !strings.Contains(read(t, p), `"`+HubEntry+`"`) {
		t.Fatalf("no router entry:\n%s", read(t, p))
	}
	for i := range 2 {
		r, err := Sync()
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(r.Changed, "twin-app") || slices.Contains(r.Changed, "twin-cli") {
			t.Errorf("sync %d wrote the shared file again: %v\n%s", i, r.Changed, read(t, p))
		}
	}
}
