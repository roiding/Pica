package library

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/agent"
)

// An agent in a WSL distro that keeps everything in its own folder —
// OpenCode (#1323) — is the library's to give to as on this machine:
// skills in its folder in the distro, MCP servers into its config there,
// and never a Windows program.
func TestWSLOwnFolderTargets(t *testing.T) {
	sandbox(t)
	root := t.TempDir()
	h := filepath.Join(root, "home", "me")
	write(t, filepath.Join(h, ".config", "opencode", "opencode.json"), "{}\n")
	write(t, filepath.Join(h, ".claude", "settings.json"), "{}\n")
	t.Cleanup(agent.FakeWSL(map[string]string{
		"Ubuntu": "home:/home/me\ndir:.config/opencode\nbin:opencode\ndir:.claude\n",
	}, map[string]string{"Ubuntu": root}))

	const oc = "opencode@wsl:Ubuntu"
	tg := targetByID(oc)
	if tg == nil {
		t.Fatalf("%s isn't a target: %v", oc, ids(Targets()))
	}
	mcpPath, skills := filepath.Join(h, ".config/opencode/opencode.json"), filepath.Join(h, ".config/opencode/skills")
	if tg.MCP == nil || tg.MCP.Path != mcpPath || !tg.MCP.WSL || tg.MCP.Distro != "Ubuntu" || tg.Skills != skills || tg.Copy || tg.Store != filepath.Join(h, ".local/share/magpie/skills") || tg.Agent.ID != oc {
		t.Errorf("%s: %+v (mcp %+v)", oc, tg, tg.MCP)
	}
	// OpenCode there reads the distro's Claude Code skills, not this machine's
	if len(tg.SkillsAlso) != 1 || tg.SkillsAlso[0] != "claude@wsl:Ubuntu" {
		t.Errorf("opencode@wsl reads skills of %v", tg.SkillsAlso)
	}

	src := filepath.Join(home(), "src", "skills")
	skill(t, filepath.Join(src, "pdf"), "pdf", "Read PDFs")
	ok(t)(InstallSkills(src, []string{"pdf"}, []string{oc}))
	p := filepath.Join(skills, "pdf")
	if to, err := os.Readlink(p); err != nil || to != filepath.Join(h, ".local/share/magpie/skills/pdf") || !ours(p, "pdf") {
		t.Fatalf("opencode@wsl has no link to the distro's copy of the skill: %q %v", to, err)
	}
	if _, err := os.Lstat(filepath.Join(home(), ".config", "opencode", "skills", "pdf")); !os.IsNotExist(err) {
		t.Errorf("this machine's OpenCode got it: %v", err)
	}

	ok(t)(SaveServer("", Server{Name: "fetch", Transport: "stdio", Command: "uvx", Args: []string{"mcp-server-fetch"}, Agents: []string{oc}}))
	if s := read(t, mcpPath); !strings.Contains(s, `"fetch"`) || !strings.Contains(s, "uvx") {
		t.Errorf("opencode@wsl opencode.json:\n%s", s)
	}
	res, err := SaveServer("", Server{Name: "win", Transport: "stdio", Command: `C:\Program Files\nodejs\npx.cmd`, Args: []string{"x"}, Agents: []string{oc}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Problems) != 1 || res.Problems[0].Agent != oc {
		t.Errorf("problems: %+v", res.Problems)
	}
	if strings.Contains(read(t, mcpPath), "npx") {
		t.Error("the Windows program was given to opencode@wsl")
	}
}
