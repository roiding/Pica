package gui

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// Orca was a hidden local adapter, so it has no Agents row and its
// relation to Codex is no longer a product link. Codex's API answers
// must not take Orca along or name it in the change's notice.
func TestOrcaAndCodexSwitchTogetherSaidAPI(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("PATH", t.TempDir())
	os.MkdirAll(filepath.Join(home, ".codex"), 0o755)
	os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte("model = \"m2\"\n"), 0o600)
	// Orca: its data folder, and on macOS and Windows its app, which the
	// folder is taken for only beside (on Windows an uninstall leaves the
	// folder behind, #9712)
	switch runtime.GOOS {
	case "darwin":
		os.MkdirAll(filepath.Join(home, "Library", "Application Support", "Orca"), 0o700)
		contents := filepath.Join(home, "Applications", "Orca.app", "Contents")
		os.MkdirAll(contents, 0o755)
		os.WriteFile(filepath.Join(contents, "Info.plist"), []byte("<plist><dict><key>CFBundleIdentifier</key><string>com.stablyai.orca</string><key>CFBundleShortVersionString</key><string>1.4.284</string></dict></plist>"), 0o644)
	case "windows":
		os.MkdirAll(filepath.Join(home, "AppData", "Roaming", "Orca"), 0o700)
		local := filepath.Join(home, "AppData", "Local")
		t.Setenv("LOCALAPPDATA", local)
		os.MkdirAll(filepath.Join(local, "Programs", "orca"), 0o755)
		os.WriteFile(filepath.Join(local, "Programs", "orca", "Orca.exe"), []byte("MZ"), 0o755)
	default:
		os.MkdirAll(filepath.Join(home, ".config", "Orca"), 0o700)
	}
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m1", "m2"}}); err != nil {
		t.Fatal(err)
	}
	h := Handler(nil, nil)
	call := func(path, body string) stateJSON {
		t.Helper()
		method := "POST"
		if body == "" {
			method = "GET"
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		if rec.Code != 200 {
			t.Fatalf("%s %d %s", path, rec.Code, rec.Body)
		}
		var s stateJSON
		json.Unmarshal(rec.Body.Bytes(), &s)
		return s
	}
	row := func(s stateJSON, id string) agentJSON {
		t.Helper()
		for _, a := range s.Agents {
			if a.ID == id {
				return a
			}
		}
		t.Fatalf("no %s in the agents", id)
		return agentJSON{}
	}
	s := call("/api/agents/connect/codex", "{}")
	if !row(s, "codex").Wired {
		t.Fatalf("after Codex's connect: Codex wired %v", row(s, "codex").Wired)
	}
	for _, a := range s.Agents {
		if a.ID == "orca" {
			t.Fatal("the hidden Orca adapter got an Agents row")
		}
	}
	// Orca is a hidden adapter now. Codex's switch must not look it up
	// as a linked product agent or name it in the answer.
	if got := row(s, "codex").Along; len(got) != 0 {
		t.Errorf("Codex's Disconnect takes along %v, want none", got)
	}
	s = call("/api/agents/disconnect/codex", "{}")
	if strings.Contains(s.Notice, "Orca runs Codex") {
		t.Errorf("Codex disconnected, hidden adapter said %q", s.Notice)
	}
	if got := row(s, "codex").Along; len(got) != 0 {
		t.Errorf("Codex off, along %v", got)
	}
}
