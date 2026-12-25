package library

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/agent"
)

// An agent in a WSL distro takes the skill names its kind does: Gemini CLI
// there leaves out a skill whose SKILL.md has no name as it does on
// Windows (#9119), and DeepSeek Harness one by a name the spec doesn't
// take, so each is given a copy naming it, not a link to the library's.
func TestWSLTwinsGetSkillNames(t *testing.T) {
	sandbox(t)
	root := t.TempDir()
	h := filepath.Join(root, "home", "me")
	t.Cleanup(agent.FakeWSL(map[string]string{
		"Ubuntu": "home:/home/me\nbin:gemini /usr/bin/gemini\ndir:.dsh\nbin:dsh /usr/bin/dsh\n",
	}, map[string]string{"Ubuntu": root}))
	src := filepath.Join(home(), "src")
	const name, odd = "Tidy-Notes", "PDF_Tools"
	write(t, filepath.Join(src, name, "SKILL.md"), "---\ndescription: Tidy notes\n---\n\n# Notes\n")
	skill(t, filepath.Join(src, odd), odd, "Read PDFs")
	named := []string{"gemini@wsl:Ubuntu"}
	spec := []string{"dsh@wsl:Ubuntu"}
	ok(t)(InstallSkills(src, []string{name}, named))
	ok(t)(InstallSkills(src, []string{odd}, spec))
	for _, id := range append(named, spec...) {
		tg := targetByID(id)
		if tg == nil || tg.Skills == "" {
			t.Fatalf("%s has no skills: %v", id, ids(Targets()))
		}
		s, want := name, func(n string) bool { return n == name }
		if !slices.Contains(named, id) {
			s, want = odd, specOK
		}
		p := filepath.Join(tg.Skills, s)
		if m, _ := readMeta(p); linked(p) || !ours(p, s) || !want(m.Name) {
			t.Errorf("%s's %s: linked %v, name %q", id, s, linked(p), m.Name)
		}
	}
}
