package usage

import (
	"path/filepath"
	"testing"

	"github.com/yetone/magpie/internal/testenv"
)

func sessionHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, ".config"), "XDG_CACHE_HOME": filepath.Join(home, ".cache"), "CLAUDE_CONFIG_DIR": filepath.Join(home, ".claude"), "CODEX_HOME": filepath.Join(home, ".codex"), "OPENAI_BASE_URL": ""} {
		t.Setenv(k, v)
	}
	return home
}

// TestMain gives the package a home of its own (testenv): a test that
// doesn't set one reads and writes there, never in the runner's agents or,
// on Windows, its APPDATA and LOCALAPPDATA. The package's ledger reads what
// sessions finds, which asks each agent's own variable before its folder in
// the home: one left in the shell would point a test at the runner's real
// agent (#522), so testenv clears those too. A test's answers are built
// again as soon as the history changes, unless it holds them (effortFresh).
func TestMain(m *testing.M) {
	effortFresh, effortBehind = 0, false
	testenv.Main(m)
}
