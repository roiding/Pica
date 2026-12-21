package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

func tuneSandbox(t *testing.T) string {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	for _, k := range []string{"CLAUDE_CODE_AUTO_COMPACT_WINDOW", "FORCE_PROMPT_CACHING_5M", "CLAUDE_CODE_PROMPT_CACHE_TTL", "CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL"} {
		t.Setenv(k, "")
	}
	return home
}

func tuneWrite(t *testing.T, path, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func tuneFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestTuneCodexMigrate: a limit an older Pica wrote into Codex's
// config.toml goes into Long conversations and the file gets back what it
// had; a limit the user set in the sheet is kept unless Pica's was lower,
// and a limit the user changed since is theirs and stays.
func TestTuneCodexMigrate(t *testing.T) {
	old := func(t *testing.T, home, file, set string, had bool, raw string) string {
		path := filepath.Join(home, ".codex", "config.toml")
		tuneWrite(t, path, file)
		b, _ := json.Marshal(tuneStash{Had: had, Raw: raw, Set: set})
		stash(map[string]string{tuneKey("codex", TuneCompact, ""): string(b)})
		return path
	}
	t.Run("default takes the old limit", func(t *testing.T) {
		home := tuneSandbox(t)
		path := old(t, home, "model = \"gpt-5.5\"\nmodel_auto_compact_token_limit = 150000\n", "150000", false, "")
		tuneMigrateCodex(home)
		if got := settings.Load(); got.CompactAt != 150000 {
			t.Fatalf("Long conversations %d, want 150000", got.CompactAt)
		}
		if got := tuneFile(t, path); strings.Contains(got, codexCompactKey) || !strings.Contains(got, "gpt-5.5") {
			t.Fatalf("config.toml:\n%s", got)
		}
		if _, ok := tuneStashed("codex", TuneCompact, ""); ok {
			t.Fatal("the old stash stayed")
		}
	})
	t.Run("user's lower value kept", func(t *testing.T) {
		home := tuneSandbox(t)
		if err := provider.SetCompactAt(120000); err != nil {
			t.Fatal(err)
		}
		path := old(t, home, "model_auto_compact_token_limit = 150000\n", "150000", true, "200000")
		tuneMigrateCodex(home)
		if got := settings.Load(); got.CompactAt != 120000 {
			t.Fatalf("Long conversations %d, want the user's 120000", got.CompactAt)
		}
		if got := tuneFile(t, path); !strings.Contains(got, "= 200000") {
			t.Fatalf("config.toml didn't get the user's limit back:\n%s", got)
		}
	})
	t.Run("user's higher value gives way to where Codex compacted", func(t *testing.T) {
		home := tuneSandbox(t)
		if err := provider.SetCompactAt(400000); err != nil {
			t.Fatal(err)
		}
		old(t, home, "model_auto_compact_token_limit = 150000\n", "150000", false, "")
		tuneMigrateCodex(home)
		if got := settings.Load(); got.CompactAt != 150000 {
			t.Fatalf("Long conversations %d, want 150000", got.CompactAt)
		}
	})
	t.Run("limit the user changed stays", func(t *testing.T) {
		home := tuneSandbox(t)
		path := old(t, home, "model_auto_compact_token_limit = 170000\n", "150000", false, "")
		tuneMigrateCodex(home)
		if got := settings.Load(); got.CompactAt != 0 {
			t.Fatalf("Long conversations %d", got.CompactAt)
		}
		if got := tuneFile(t, path); !strings.Contains(got, "= 170000") {
			t.Fatalf("config.toml:\n%s", got)
		}
		if _, ok := tuneStashed("codex", TuneCompact, ""); ok {
			t.Fatal("the old stash stayed after the user changed the limit")
		}
	})
}

// TestTuneCodexMigrateOnSync: the move happens when Pica writes Codex's
// config, without any Usage page opened, so Codex runs at the one window.
func TestTuneCodexMigrateOnSync(t *testing.T) {
	home, read := codexHome(t, "", "model_auto_compact_token_limit = 150000\n")
	b, _ := json.Marshal(tuneStash{Set: "150000"})
	stash(map[string]string{tuneKey("codex", TuneCompact, ""): string(b)})
	if err := codex(home).Fields[0].Set("fake/m1"); err != nil {
		t.Fatal(err)
	}
	if cfg := read(); strings.Contains(cfg, codexCompactKey) || !strings.Contains(cfg, `model = "fake/m1"`) {
		t.Fatalf("config.toml after a sync:\n%s", cfg)
	}
	if got := settings.Load(); got.CompactAt != 150000 {
		t.Fatalf("Long conversations %d, want 150000", got.CompactAt)
	}
}

// TestTuneCodexMigrateKeepsStash: a limit an older Pica wrote that can't
// be moved out of config.toml yet stays stashed as Pica's and is moved at
// a later sync.
func TestTuneCodexMigrateKeepsStash(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a folder made read-only still takes writes here")
	}
	home := tuneSandbox(t)
	dir := filepath.Join(home, ".codex")
	path := filepath.Join(dir, "config.toml")
	tuneWrite(t, path, "model_auto_compact_token_limit = 150000\n")
	b, _ := json.Marshal(tuneStash{Set: "150000"})
	stash(map[string]string{tuneKey("codex", TuneCompact, ""): string(b)})
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	tuneMigrateCodex(home)
	if _, ok := tuneStashed("codex", TuneCompact, ""); !ok {
		t.Fatal("the old stash went with its limit still in config.toml")
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	tuneMigrateCodex(home)
	if got := tuneFile(t, path); strings.Contains(got, codexCompactKey) {
		t.Fatalf("config.toml:\n%s", got)
	}
	if got := settings.Load(); got.CompactAt != 150000 {
		t.Fatalf("Long conversations %d, want 150000", got.CompactAt)
	}
}
