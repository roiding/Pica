package sessions

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/agentenv"
	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/settings"
)

const (
	mgCX      = "01a0bdc9-b5fd-7e63-9658-68bc8dce5ecd"
	codexDay  = "2026/09/20"
	codexOwn  = "rollout-2026-09-20T15-48-28-" + mgCX + ".jsonl"
)

// copyTree copies fixtures somewhere a test may change them. The reader is
// closed in the shipped build, so this only sets up pure metadata/parser
// fixtures, never a user's native history.
func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func setup(t *testing.T) (claude, codex string) {
	dir := t.TempDir()
	claude, codex = filepath.Join(dir, "claude"), filepath.Join(dir, "codex")
	copyTree(t, "testdata/claude", claude)
	copyTree(t, "testdata/codex", codex)
	for _, env := range agentenv.Vars {
		t.Setenv(env, "")
	}
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	t.Setenv("CODEX_HOME", codex)
	t.Setenv("HERMES_HOME", filepath.Join(dir, "hermes"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(dir, "pi"))
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", filepath.Join(dir, "home"))
	t.Setenv("USERPROFILE", filepath.Join(dir, "home"))
	t.Setenv("APPDATA", filepath.Join(dir, "appdata"))
	PriceOf = func(_ settings.Settings, m string) (catalog.Price, bool) {
		switch m {
		case "claude-opus-5-5":
			return catalog.Price{Input: 4, Output: 20, CacheRead: 0.2, CacheWrite: 5}, true
		case "gpt-6-astra":
			return catalog.Price{Input: 10, Output: 50, CacheRead: 1}, true
		}
		return catalog.Price{}, false
	}
	t.Cleanup(func() { PriceOf = priceOf; Reset() })
	Reset()
	return
}

// manageSetup is setup with magpie's own folder in the temp dir too, and
// every fixture file a day old, so none counts as running.
func manageSetup(t *testing.T) (claude, codex string) {
	t.Helper()
	claude, codex = setup(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	old := time.Now().Add(-24 * time.Hour)
	for _, root := range []string{claude, codex} {
		filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err == nil {
				os.Chtimes(p, old, old)
			}
			return nil
		})
	}
	return
}

func model(s Session, name string) Model {
	for _, m := range s.Models {
		if m.Model == name {
			return m
		}
	}
	return Model{}
}

func near(a, b float64) bool { return a-b < 1e-9 && b-a < 1e-9 }

func TestNativeListingIsOff(t *testing.T) {
	setup(t)
	if got := List(0); len(got) != 0 {
		t.Fatalf("List exposed native sessions: %+v", got)
	}
	if got, ok := Get("codex:01a0bdc9-b5fd-7e63-9658-68bc8dce5ecd"); ok {
		t.Fatalf("Get exposed a native session: %+v", got)
	}
	if _, ok := Find("claude", "11111111-2222-3333-4444-555555555555"); ok {
		t.Fatal("Find exposed a native session")
	}
}
