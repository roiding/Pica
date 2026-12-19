package sessions

import (
	"path/filepath"
	"slices"
	"testing"
)

// Each system's folder, as Electron's userData is there.
func TestKimiWorkShares(t *testing.T) {
	roaming := filepath.Join(t.TempDir(), "Roaming")
	t.Setenv("APPDATA", roaming)
	t.Setenv("XDG_CONFIG_HOME", "")
	home := filepath.Join("h", "u")
	for goos, want := range map[string]string{
		"darwin":  filepath.Join(home, "Library", "Application Support", "kimi-desktop", "daimon-share"),
		"windows": filepath.Join(roaming, "kimi-desktop", "daimon-share"),
		"linux":   filepath.Join(home, ".config", "kimi-desktop", "daimon-share"),
	} {
		got := kimiWorkSharesIn(home, goos)
		if !slices.Equal(got, []string{want, filepath.Join(home, ".kimi")}) {
			t.Errorf("%s: %v, want %s then ~/.kimi", goos, got, want)
		}
	}
}

func TestLoopbackURL(t *testing.T) {
	for s, want := range map[string]bool{
		"http://127.0.0.1:47213/v1":      true,
		"http://localhost:3425/v1":       true,
		"http://[::1]:3425":              true,
		"https://api.kimi.com/coding/v1": false,
		"":                               false,
	} {
		if loopbackURL(s) != want {
			t.Errorf("loopbackURL(%q) = %v", s, !want)
		}
	}
}
