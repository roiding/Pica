package sessions

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGrokSlashSkill(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GROK_HOME", "")
	repo := filepath.Join(t.TempDir(), "repo")
	cwd := filepath.Join(repo, "app")
	for _, p := range []string{
		filepath.Join(repo, ".claude", "skills", "frontend", "SKILL.md"),
		filepath.Join(cwd, ".grok", "commands", "ship.md"),
		filepath.Join(home, ".grok", "bundled", "skills", "review", "SKILL.md"),
		filepath.Join(home, ".agents", "skills", "pdf", "SKILL.md"),
	} {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
	}
	for text, want := range map[string]string{
		"/frontend":             "frontend",
		"/ship now please":      "ship",
		"/review\nthe diff":     "review",
		"/pdf":                  "pdf",
		"/tmp is full":          "",
		"/../repo":              "",
		"please /review":        "",
		"/frontend/x":           "",
		"/nonexistentzz say ok": "",
	} {
		if got := grokSlashSkill(cwd, text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}
