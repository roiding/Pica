package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func claudeDistroHome(t *testing.T, settings string) (root, home string) {
	t.Helper()
	syncHome(t)
	root = t.TempDir()
	home = filepath.Join(root, "home", "me")
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if settings != "" {
		if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(settings), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root, home
}

func noOwnClaude(t *testing.T) {
	t.Helper()
	own, _ := os.UserHomeDir()
	for _, name := range []string{".claude", ".claude.json"} {
		if _, err := os.Stat(filepath.Join(own, name)); !os.IsNotExist(err) {
			t.Fatalf("this machine's ~/%s was touched: %v", name, err)
		}
	}
}

func fakeAgyRelay(t *testing.T, fails string) *[]string {
	t.Helper()
	var runs []string
	was, again := wslRelayRun, antigravityRelayAgain
	wslRelayRun = func(name string, args ...string) ([]byte, error) {
		runs = append(runs, name+" "+strings.Join(args, " "))
		if fails != "" {
			return []byte(fails + "\n"), &os.PathError{Op: "wsl", Path: name, Err: os.ErrInvalid}
		}
		return nil, nil
	}
	antigravityRelays.Lock()
	antigravityRelays.m = map[string]relayRun{}
	antigravityRelays.Unlock()
	antigravityHooks.Lock()
	antigravityHooks.m = map[string]string{}
	antigravityHooks.Unlock()
	t.Cleanup(func() {
		wslRelayRun, antigravityRelayAgain = was, again
		antigravityRelays.Lock()
		antigravityRelays.m = map[string]relayRun{}
		antigravityRelays.Unlock()
		antigravityHooks.Lock()
		antigravityHooks.m = map[string]string{}
		antigravityHooks.Unlock()
	})
	return &runs
}
