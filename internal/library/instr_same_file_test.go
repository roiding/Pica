package library

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	twinAppSrc = `export const agent = {
  id: "twin-app", name: "Twin", dir: "~/.twin-app", config: "~/.twin-app/client.json", model: "model",
  library: { instructions: "~/.twin-shared/AGENTS.md", mcp: "~/.twin-shared/mcp.json", mcpFormat: "claude", skills: "~/.twin-shared/skills" }
};`
	twinCLISrc = `export const agent = {
  id: "twin-cli", name: "Twin CLI", dir: "~/.twin-cli", config: "~/.twin-cli/client.json", model: "model",
  library: { instructions: "~/.twin-shared/AGENTS.md", mcp: "~/.twin-shared/mcp.json", mcpFormat: "claude", skills: "~/.twin-shared/skills" }
};`
	claudeForkSrc = `export const agent = {
  id: "claude-fork", name: "cf", dir: "~/.claude-fork", config: "~/.claude-fork/client.json", model: "model",
  library: { instructions: "~/.claude/CLAUDE.md", mcp: "~/.claude.json", mcpFormat: "claude", skills: "~/.claude/skills" }
};`
)

func plugTwinPair(t *testing.T, h string) string {
	t.Helper()
	write(t, filepath.Join(h, ".twin-app", "client.json"), "{}")
	write(t, filepath.Join(h, ".twin-cli", "client.json"), "{}")
	plugAgents(t, h, twinAppSrc, twinCLISrc)
	return filepath.Join(h, ".twin-shared")
}

func plugTwinAppOnly(t *testing.T, h string) string {
	t.Helper()
	write(t, filepath.Join(h, ".twin-app", "client.json"), "{}")
	plugAgents(t, h, twinAppSrc)
	return filepath.Join(h, ".twin-shared")
}

// savedLib is the library as saved.
func savedLib(t *testing.T) *Library {
	t.Helper()
	mu.Lock()
	defer mu.Unlock()
	lib, err := load()
	if err != nil {
		t.Fatal(err)
	}
	return lib
}

// Agents reading one instructions file are one row, named for all of them;
// switching it on or off writes the file once, and the row stays on while
// the file holds the part of any of them.
func TestOneInstructionsRowAFile(t *testing.T) {
	cases := []struct {
		name, file, row string
		ids             []string
		setup           func(t *testing.T, h string)
	}{
		{"plugin-twins", ".twin-shared/AGENTS.md", "Twin · Twin CLI", []string{"twin-app", "twin-cli"}, func(t *testing.T, h string) {
			plugTwinPair(t, h)
		}},
		{"claude-fork", ".claude/CLAUDE.md", "cf · Claude Code", []string{"claude", "claude-fork"}, func(t *testing.T, h string) {
			write(t, filepath.Join(h, ".claude-fork", "client.json"), "{}")
			plugAgents(t, h, claudeForkSrc)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := sandbox(t)
			c.setup(t, h)
			p := filepath.Join(h, c.file)
			for _, id := range c.ids {
				if tg := targetByID(id); tg == nil || tg.Instructions != p {
					t.Fatalf("%s: %+v", id, tg)
				}
			}
			rowsOf := func() []AgentInstructions {
				t.Helper()
				v, err := ReadInstructions()
				if err != nil {
					t.Fatal(err)
				}
				var out []AgentInstructions
				for _, a := range v.Agents {
					if a.Path == p {
						out = append(out, a)
					}
				}
				if len(out) != 1 {
					t.Fatalf("%d rows for %s: %+v", len(out), p, out)
				}
				r := out[0]
				if got := slices.Sorted(slices.Values(append([]string{r.Agent}, r.Same...))); !slices.Equal(got, c.ids) {
					t.Fatalf("row's agents %v, want %v", got, c.ids)
				}
				if r.Name != c.row {
					t.Fatalf("row named %q, want %q", r.Name, c.row)
				}
				return out
			}
			written := func(res *Result) int {
				n := 0
				for _, id := range res.Changed {
					if slices.Contains(c.ids, id) {
						n++
					}
				}
				return n
			}
			shared := "Use tabs."
			ok(t)(SaveInstructions(InstructionsChange{Shared: &shared}))
			r := rowsOf()[0]
			if r.On {
				t.Fatalf("on before the switch: %+v", r)
			}
			want := blockBegin + "\nUse tabs.\n" + blockEnd + "\n"
			res := ok(t)(SaveInstructions(InstructionsChange{Agents: []string{r.Agent}}))
			if s := read(t, p); s != want {
				t.Fatalf("after the switch:\n%q", s)
			}
			if n := written(res); n != 1 {
				t.Errorf("switched on, the file was written %d times: %v", n, res.Changed)
			}
			if r := rowsOf()[0]; !r.On || r.Edited {
				t.Fatalf("row after the switch: %+v", r)
			}
			ok(t)(SaveInstructions(InstructionsChange{Agents: c.ids}))
			r = rowsOf()[0]
			if o := savedLib(t).instrOwner(targetByID(r.Agent), Targets()); !r.On || r.Agent != o || r.Edited {
				t.Fatalf("both on: row %+v, owner %q", r, o)
			}
			if s := read(t, p); s != want {
				t.Fatalf("both on:\n%q", s)
			}
			res = ok(t)(SaveInstructions(InstructionsChange{Agents: []string{}}))
			if s := read(t, p); s != "" {
				t.Fatalf("switched off:\n%q", s)
			}
			if n := written(res); n != 1 {
				t.Errorf("switched off, the file was written %d times: %v", n, res.Changed)
			}
			if r := rowsOf()[0]; r.On {
				t.Fatalf("row after the switch off: %+v", r)
			}
		})
	}
}

// Shared folders on another computer are grouped on Skills and MCP.
func TestOneInstructionsRowAFileElsewhere(t *testing.T) {
	sandbox(t)
	cfg := "/Users/mo/.twin-shared"
	sh := func() *shape {
		return &shape{Instructions: cfg + "/AGENTS.md", MCP: cfg + "/mcp.json", Skills: cfg + "/skills"}
	}
	shared := &shape{Instructions: "/Users/mo/.config/goose/.goosehints", Skills: "/Users/mo/.agents/skills"}
	kimi := &shape{Instructions: "/Users/mo/.config/goose/.goosehints", Skills: "/Users/mo/.agents/skills"}
	if err := SetElsewhere(nil, []Computer{{ID: "mac", Name: "Mo's Mac", At: time.Now(), Agents: []HereAgent{
		{ID: "twin-cli", Name: "Twin CLI", Shape: sh()},
		{ID: "twin-app", Name: "Twin", Shape: sh()},
		{ID: "goose", Name: "Goose", Shape: shared},
		{ID: "kimi", Name: "Kimi Code", Shape: kimi},
	}}}); err != nil {
		t.Fatal(err)
	}
	v, err := ReadInstructions()
	if err != nil {
		t.Fatal(err)
	}
	var rows []AgentInstructions
	for _, a := range v.Agents {
		if a.Path == "/Users/mo/.config/goose/.goosehints" {
			rows = append(rows, a)
		}
	}
	if len(rows) != 1 || rows[0].Name != "Goose · Kimi Code" || !slices.Equal(rows[0].Elsewhere, []string{"Mo's Mac"}) ||
		!slices.Equal(slices.Sorted(slices.Values(append([]string{rows[0].Agent}, rows[0].Same...))), []string{"goose", "kimi"}) {
		t.Fatalf("rows: %+v", rows)
	}
	var twinRows []AgentInstructions
	for _, a := range v.Agents {
		if a.Path == cfg+"/AGENTS.md" {
			twinRows = append(twinRows, a)
		}
	}
	if len(twinRows) != 1 || twinRows[0].Name != "Twin · Twin CLI" || !slices.Equal(twinRows[0].Elsewhere, []string{"Mo's Mac"}) ||
		!slices.Equal(slices.Sorted(slices.Values(append([]string{twinRows[0].Agent}, twinRows[0].Same...))), []string{"twin-app", "twin-cli"}) {
		t.Fatalf("twin rows: %+v", twinRows)
	}

	lv, err := Read(nil)
	if err != nil {
		t.Fatal(err)
	}
	twins := map[string][2][]string{}
	for _, a := range lv.Agents {
		twins[a.ID] = [2][]string{a.SameSkills, a.SameMCP}
	}
	if g := twins["twin-cli"]; !slices.Equal(g[0], []string{"twin-app"}) || !slices.Equal(g[1], []string{"twin-app"}) {
		t.Errorf("twin-cli's twins: %v", g)
	}
	if g := twins["twin-app"]; !slices.Equal(g[0], []string{"twin-cli"}) || !slices.Equal(g[1], []string{"twin-cli"}) {
		t.Errorf("twin-app's twins: %v", g)
	}
	// ~/.agents/skills, which many read, makes no twins
	if g := twins["goose"]; len(g[0]) != 0 || len(g[1]) != 0 {
		t.Errorf("goose's twins: %v", g)
	}
}

// When one twin is installed here and another computer syncing the library
// has both twins sharing one folder there, the two become twins here too:
// one chip on Skills/MCP and one row on Instructions.
func TestTwinOnAnotherComputerOfOneHere(t *testing.T) {
	h := sandbox(t)
	localCfg := plugTwinAppOnly(t, h)
	remoteCfg := "/Users/mo/.twin-shared"
	sh := func() *shape {
		return &shape{Instructions: remoteCfg + "/AGENTS.md", MCP: remoteCfg + "/mcp.json", Skills: remoteCfg + "/skills"}
	}
	if err := SetElsewhere(nil, []Computer{{ID: "mac", Name: "Mo's Mac", At: time.Now(), Agents: []HereAgent{
		{ID: "twin-cli", Name: "Twin CLI", Shape: sh()},
		{ID: "twin-app", Name: "Twin", Shape: sh()},
		{ID: "shared-a", Name: "Shared A", Shape: &shape{Skills: "/Users/mo/.agents/skills"}},
		{ID: "shared-b", Name: "Shared B", Shape: &shape{Skills: "/Users/mo/.agents/skills"}},
	}}}); err != nil {
		t.Fatal(err)
	}
	lv, err := Read(nil)
	if err != nil {
		t.Fatal(err)
	}
	twins := map[string][2][]string{}
	for _, a := range lv.Agents {
		twins[a.ID] = [2][]string{a.SameSkills, a.SameMCP}
	}
	if g := twins["twin-cli"]; !slices.Equal(g[0], []string{"twin-app"}) || !slices.Equal(g[1], []string{"twin-app"}) {
		t.Errorf("the remote twin-cli's twins: %v", g)
	}
	if g := twins["twin-app"]; !slices.Equal(g[0], []string{"twin-cli"}) || !slices.Equal(g[1], []string{"twin-cli"}) {
		t.Errorf("this computer's twin-app's twins: %v", g)
	}
	if g := twins["shared-a"]; len(g[0]) != 0 || len(g[1]) != 0 {
		t.Errorf("shared-a's twins: %v", g)
	}

	v, err := ReadInstructions()
	if err != nil {
		t.Fatal(err)
	}
	var rows []AgentInstructions
	for _, a := range v.Agents {
		if a.Agent == "twin-cli" || a.Agent == "twin-app" || slices.Contains(a.Same, "twin-cli") {
			rows = append(rows, a)
		}
	}
	if len(rows) != 1 || rows[0].Agent != "twin-app" || !slices.Equal(rows[0].Same, []string{"twin-cli"}) ||
		rows[0].Name != "Twin · Twin CLI" || rows[0].Path != filepath.Join(localCfg, "AGENTS.md") {
		t.Fatalf("twin instructions rows: %+v", rows)
	}
}

// When the remote agent reads a distinct folder of its own there, it is not
// folded into a twin of the agent here.
func TestNoTwinOnAnotherComputerReadingItsOwn(t *testing.T) {
	h := sandbox(t)
	plugTwinAppOnly(t, h)
	if err := SetElsewhere(nil, []Computer{{ID: "mac", Name: "Mo's Mac", At: time.Now(), Agents: []HereAgent{
		{ID: "twin-cli", Name: "Twin CLI", Shape: &shape{Instructions: "/Users/mo/.twin-cli/AGENTS.md", MCP: "/Users/mo/.twin-cli/mcp.json", Skills: "/Users/mo/.twin-cli/skills"}},
		{ID: "twin-app", Name: "Twin", Shape: &shape{Instructions: "/Users/mo/.twin-shared/AGENTS.md", MCP: "/Users/mo/.twin-shared/mcp.json", Skills: "/Users/mo/.twin-shared/skills"}},
	}}}); err != nil {
		t.Fatal(err)
	}
	lv, err := Read(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range lv.Agents {
		if (a.ID == "twin-cli" || a.ID == "twin-app") && (len(a.SameSkills) > 0 || len(a.SameMCP) > 0) {
			t.Errorf("%s's twins: %v %v", a.ID, a.SameSkills, a.SameMCP)
		}
	}
	v, err := ReadInstructions()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, a := range v.Agents {
		if a.Agent == "twin-cli" || a.Agent == "twin-app" {
			n++
		}
	}
	if n != 2 {
		t.Errorf("%d instructions rows, want 2", n)
	}
}

// 孙笑川 on Discord: the shared instructions were switched on for some
// agents, and the AGENTS.md they read was empty. Agents' files linked to
// one file (~/.claude/CLAUDE.md, ~/.codex/AGENTS.md and the rest linked to
// ~/.agents/AGENTS.md, as many keep them) are one file: the agent switched
// on writes its part there, and one switched off after it in the same sync
// took it out again. Through a link, a link to a file not made yet, a link
// to another agent's file and a hard link, the part stays, the links stay
// links, and the agents are one row.
func TestInstrLinkedFilesKeepThePartOn(t *testing.T) {
	type layout struct {
		name   string
		shared string   // the one file, under HOME
		links  []string // agents' files made links to it, under HOME
		hard   bool     // hard links instead
		made   bool     // the shared file is there before the first write
	}
	for _, c := range []layout{
		{name: "linked to ~/.agents/AGENTS.md", shared: ".agents/AGENTS.md", links: []string{".claude/CLAUDE.md", ".codex/AGENTS.md", ".gemini/GEMINI.md", ".config/opencode/AGENTS.md"}, made: true},
		{name: "linked to a file not made yet", shared: ".agents/AGENTS.md", links: []string{".claude/CLAUDE.md", ".codex/AGENTS.md", ".gemini/GEMINI.md", ".config/opencode/AGENTS.md"}},
		{name: "Codex's linked to Claude Code's", shared: ".claude/CLAUDE.md", links: []string{".codex/AGENTS.md", ".gemini/GEMINI.md"}, made: true},
		{name: "hard links", shared: ".agents/AGENTS.md", links: []string{".claude/CLAUDE.md", ".codex/AGENTS.md", ".gemini/GEMINI.md"}, hard: true, made: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := sandbox(t)
			for _, d := range []string{".claude", ".codex", ".gemini", ".config/opencode"} {
				if err := os.MkdirAll(filepath.Join(h, d), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			shared := filepath.Join(h, c.shared)
			if c.made {
				write(t, shared, "")
			} else if err := os.MkdirAll(filepath.Dir(shared), 0o755); err != nil {
				t.Fatal(err)
			}
			for _, rel := range c.links {
				link := filepath.Join(h, rel)
				var err error
				if c.hard {
					err = os.Link(shared, link)
				} else {
					err = os.Symlink(shared, link)
				}
				if err != nil {
					t.Skipf("no link here: %v", err)
				}
			}
			isLinked := func() {
				t.Helper()
				if c.hard {
					return
				}
				for _, rel := range c.links {
					if st, err := os.Lstat(filepath.Join(h, rel)); err != nil || st.Mode()&os.ModeSymlink == 0 {
						t.Fatalf("%s is no longer a link: %v %v", rel, st, err)
					}
				}
			}
			text := "- 用简体中文回答\n- 先写测试"
			want := mpart(text)
			ok(t)(SaveInstructions(InstructionsChange{Texts: map[string]*string{defaultSet: &text}}))
			// Codex alone switched on, as the page does
			ok(t)(SaveInstructions(InstructionsChange{Agents: []string{"codex"}}))
			if s := read(t, shared); s != want {
				t.Fatalf("Codex switched on, its file holds %q", s)
			}
			isLinked()
			if res := ok(t)(Sync()); len(res.Problems) > 0 {
				t.Fatalf("sync: %+v", res.Problems)
			}
			if s := read(t, shared); s != want {
				t.Fatalf("after a sync, Codex's file holds %q", s)
			}
			// the page shows one row for the one file, on and not edited
			v, err := ReadInstructions()
			if err != nil {
				t.Fatal(err)
			}
			var row *AgentInstructions
			for i, a := range v.Agents {
				if a.Agent == "codex" || slices.Contains(a.Same, "codex") {
					row = &v.Agents[i]
				}
				if a.Agent == "claude" && !slices.Contains(a.Same, "codex") {
					t.Errorf("Claude Code is a row of its own: %+v", a)
				}
			}
			if row == nil || !row.On || row.Edited || row.Agent != "codex" {
				t.Fatalf("Codex's row: %+v", row)
			}
			// another switched on beside it: still the one part
			ok(t)(SaveInstructions(InstructionsChange{Agents: []string{"claude", "codex"}}))
			if s := read(t, shared); s != want {
				t.Fatalf("both on, the file holds %q", s)
			}
			// all switched off: the part goes, the links stay
			ok(t)(SaveInstructions(InstructionsChange{Agents: []string{}}))
			if s := read(t, shared); strings.Contains(s, blockBegin) {
				t.Fatalf("switched off, the file holds %q", s)
			}
			isLinked()
		})
	}
}
