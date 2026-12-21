package backup

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/agentenv"
	"github.com/yetone/magpie/internal/library"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/profile"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

func TestRestoreKeepsCorruptSettings(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"truncated", `{"theme":"dark","proxy":"direct","githubToken":"SYNTHETIC_PRIVATE_TOKEN"`},
		{"theme type", `{"theme":7,"proxy":"direct","githubToken":"SYNTHETIC_PRIVATE_TOKEN"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home(t)
			if err := os.MkdirAll(settings.Dir(), 0o755); err != nil {
				t.Fatal(err)
			}
			original := []byte(tc.body)
			if err := os.WriteFile(settings.Path(), original, 0o600); err != nil {
				t.Fatal(err)
			}
			b := Bundle{Version: 1, Settings: &settings.Settings{Theme: "light"}}
			result, err := Restore(b, Parts{Settings: true})
			if err == nil || result.Settings {
				t.Errorf("restore accepted corrupt local settings: %+v, %v", result, err)
			}
			if after, err := os.ReadFile(settings.Path()); err != nil || !bytes.Equal(after, original) {
				t.Errorf("restore overwrote the corrupt settings: %v", err)
			}
		})
	}
}

// home gives the test a machine of its own: no agents, no magpie files.
func home(t *testing.T) {
	t.Helper()
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	t.Setenv("PATH", h)
	for _, v := range agentenv.Vars {
		t.Setenv(v, "")
	}
	t.Setenv("APPDATA", "")
	t.Setenv("LOCALAPPDATA", "")
}

func setUp(t *testing.T) {
	t.Helper()
	icon, err := provider.StoreIcon([]byte("\x89PNG\r\n\x1a\n0000000000000000"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []provider.Provider{
		{ID: "acme", Name: "Acme", Chat: "https://acme.example.com/v1", Key: "sk-acme", Icon: icon,
			BalanceToken: "balance-acme", AccessKeyID: "AK-acme", SecretAccessKey: "SK-acme", SessionToken: "ST-acme",
			Keys: []provider.KeyAccount{{Name: "second", Key: "sk-acme-2"}},
			// the second key's own account's access key (KeyAccessKeys)
			KeyAccessKeys: map[string]provider.KeyAccessKey{provider.KeyID("sk-acme-2"): {ID: "AK-acme-2", Secret: "SK-acme-2"}},
			Headers:       map[string]string{"X-Team": "a", "X-Api-Key": "hdr-secret"}},
		// one of the user's whose certificate isn't checked (#2383)
		{ID: "beta", Name: "Beta", Chat: "https://beta.example.com/v1", Key: "sk-beta", BalanceToken: "balance-beta", InsecureTLS: true},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := settings.Save(settings.Settings{Theme: "dark", Lang: "zh"}); err != nil {
		t.Fatal(err)
	}
	if err := profile.Save("work", profile.Profile{Fields: map[string]string{"claude.model": "acme/m1"}}); err != nil {
		t.Fatal(err)
	}
}

func TestRoundTrip(t *testing.T) {
	home(t)
	setUp(t)
	b, err := Collect(true, "test")
	if err != nil {
		t.Fatal(err)
	}
	data, err := Seal(b, "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"sk-acme", "balance-acme", "SK-acme", "SK-acme-2", "hdr-secret", "acme.example.com", "work"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("%q readable in the file", secret)
		}
	}
	if _, err := Open(data, "wrong"); !errors.Is(err, ErrPassphrase) {
		t.Fatalf("wrong passphrase: %v", err)
	}

	home(t) // another machine
	got, err := Open(data, "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	r, err := Restore(got, All)
	if err != nil {
		t.Fatal(err)
	}
	if r.Added != 2 || !r.Settings || r.Profiles != 1 || len(r.NeedKey) != 0 {
		t.Fatalf("result: %+v", r)
	}
	p, err := provider.Find("acme")
	if err != nil || p.Key != "sk-acme" || len(p.Keys) != 1 || p.BalanceToken != "balance-acme" || p.Headers["X-Api-Key"] != "hdr-secret" ||
		p.AccessKeyID != "AK-acme" || p.SecretAccessKey != "SK-acme" || p.SessionToken != "ST-acme" ||
		p.KeyAccessKeys[provider.KeyID("sk-acme-2")] != (provider.KeyAccessKey{ID: "AK-acme-2", Secret: "SK-acme-2"}) {
		t.Fatalf("acme: %+v %v", p, err)
	}
	if b, err := provider.Find("beta"); err != nil || !b.InsecureTLS {
		t.Fatalf("beta's unchecked certificate not restored: %+v %v", b, err)
	}
	name, _ := strings.CutPrefix(p.Icon, "file:")
	if _, err := os.Stat(provider.IconFile(name)); err != nil {
		t.Fatalf("icon: %v", err)
	}
	if s := settings.Load(); s.Theme != "dark" || s.Lang != "zh" {
		t.Fatalf("settings: %+v", s)
	}
	if ps, _ := profile.Load(); ps["work"].Fields["claude.model"] != "acme/m1" {
		t.Fatalf("profiles: %+v", ps)
	}
}

// A legacy keyless bundle (from before every backup was whole) still
// restores safely: a provider that came without keys keeps this machine's
// keys, and a new one without a key is named as needing one.
func TestLegacyKeylessRestoreKeepsLocalKeys(t *testing.T) {
	home(t)
	setUp(t)
	b := Bundle{Version: 1, Keys: false, Providers: []provider.Provider{
		{ID: "acme", Name: "Acme", Chat: "https://acme.example.com/v1", Headers: map[string]string{"X-Team": "a"}},
		{ID: "beta", Name: "Beta", Chat: "https://beta.example.com/v1"},
	}}
	data, err := Seal(b, "pw")
	if err != nil {
		t.Fatal(err)
	}

	home(t)
	if err := provider.Save(provider.Provider{ID: "acme", Name: "Acme old", Chat: "https://old.example.com/v1", Key: "sk-here", BalanceToken: "balance-here",
		AccessKeyID: "AK-here", SecretAccessKey: "SK-here", SessionToken: "ST-here"}); err != nil {
		t.Fatal(err)
	}
	got, err := Open(data, "pw")
	if err != nil {
		t.Fatal(err)
	}
	r, err := Restore(got, Parts{Providers: true})
	if err != nil {
		t.Fatal(err)
	}
	if r.Added != 1 || r.Replaced != 1 || !slices.Equal(r.NeedKey, []string{"Beta"}) || r.Settings || r.Profiles != 0 {
		t.Fatalf("result: %+v", r)
	}
	if p, _ := provider.Find("acme"); p.Key != "sk-here" || p.BalanceToken != "balance-here" || p.AccessKeyID != "AK-here" || p.SecretAccessKey != "SK-here" || p.SessionToken != "ST-here" || p.Chat != "https://acme.example.com/v1" || p.Headers["X-Team"] != "a" {
		t.Fatalf("acme: %+v", p)
	}
	if p, _ := provider.Find("beta"); p.BalanceToken != "" {
		t.Fatalf("balance token reached a new machine: %+v", p)
	}
}

// The GitHub token the library asks GitHub with is a key: a whole backup
// carries it, while restoring a legacy keyless bundle keeps the token this
// machine has.
func TestGitHubTokenBackup(t *testing.T) {
	home(t)
	if err := settings.Save(settings.Settings{GitHubToken: "ghp_local", Theme: "dark"}); err != nil {
		t.Fatal(err)
	}
	for _, keys := range []bool{false, true} {
		b, err := Collect(keys, "test")
		if err != nil {
			t.Fatal(err)
		}
		data, _ := Seal(b, "pw")
		if b.Settings == nil || b.Settings.GitHubToken != "ghp_local" || !strings.Contains(string(mustOpen(t, data)), "ghp_local") {
			t.Fatalf("a whole backup (legacy bool %v) lost the GitHub token", keys)
		}
	}
	for _, keys := range []bool{false, true} {
		incoming := settings.Settings{Theme: "light"}
		if keys {
			incoming.GitHubToken = "ghp_incoming"
		}
		if err := settings.Save(settings.Settings{GitHubToken: "ghp_local"}); err != nil {
			t.Fatal(err)
		}
		if _, err := Restore(Bundle{Version: 1, Keys: keys, Settings: &incoming}, Parts{Settings: true}); err != nil {
			t.Fatal(err)
		}
		want := map[bool]string{false: "ghp_local", true: "ghp_incoming"}[keys]
		if got := settings.Load(); got.GitHubToken != want || got.Theme != "light" {
			t.Errorf("keys %v: restored token %q theme %q, want %q", keys, got.GitHubToken, got.Theme, want)
		}
	}
}

func mustOpen(t *testing.T, data []byte) []byte {
	t.Helper()
	b, err := Open(data, "pw")
	if err != nil {
		t.Fatal(err)
	}
	j, _ := json.Marshal(b)
	return j
}

// The library goes too: its sets, servers and skills' files, including a
// server's secret values. A backup from before the library leaves it.
func TestLibrary(t *testing.T) {
	home(t)
	text := "Be brief."
	if _, err := library.SaveInstructions(library.InstructionsChange{Shared: &text}); err != nil {
		t.Fatal(err)
	}
	srv := library.Server{Name: "gh", Transport: "http", URL: "https://mcp.example.com",
		Headers: map[string]string{"Authorization": "Bearer lib-secret", "X-Org": "acme"}, Agents: []string{}}
	if _, err := library.SaveServer("", srv); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(os.Getenv("HOME"), "skills", "notes")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: notes\ndescription: Notes\n---\n"), 0o644)
	if _, err := library.InstallSkills(dir, []string{""}, nil); err != nil {
		t.Fatal(err)
	}
	for _, keys := range []bool{false, true} {
		b, err := Collect(keys, "test")
		if err != nil || b.Library == nil || b.Library.MCP[0].Headers["Authorization"] != "Bearer lib-secret" || b.Library.MCP[0].Headers["X-Org"] != "acme" {
			t.Fatalf("Collect(%v) left the library or its credentials out: %+v", keys, b.Library)
		}
	}
	b, _ := Collect(false, "test")
	data, _ := Seal(b, "pw")
	older, _ := Seal(Bundle{Version: 1, Providers: []provider.Provider{}}, "pw")

	home(t) // another machine, with the server and its key already
	srv.Headers = map[string]string{"Authorization": "Bearer here", "X-Org": "old"}
	if _, err := library.SaveServer("", srv); err != nil {
		t.Fatal(err)
	}
	got, _ := Open(older, "pw")
	if r, err := Restore(got, All); err != nil || r.Library {
		t.Fatalf("an older backup: %+v %v", r, err)
	}
	got, err := Open(data, "pw")
	if err != nil {
		t.Fatal(err)
	}
	if r, err := Restore(got, Parts{Library: false, Settings: true}); err != nil || r.Library {
		t.Fatalf("library not picked: %+v %v", r, err)
	}
	if l, _ := library.Collect(); l.Texts["default"] != "" {
		t.Fatal("the library came in unpicked")
	}
	r, err := Restore(got, All)
	if err != nil || !r.Library {
		t.Fatalf("restore: %+v %v", r, err)
	}
	l, _ := library.Collect()
	if l.Texts["default"] != "Be brief." || len(l.Skills) != 1 || l.Skills[0].Name != "notes" || len(l.Skills[0].Files) != 1 {
		t.Fatalf("library: %+v", l)
	}
	if h := l.MCP[0].Headers; h["Authorization"] != "Bearer lib-secret" || h["X-Org"] != "acme" {
		t.Fatalf("server: %v", h)
	}
}

func TestNotABackup(t *testing.T) {
	for _, data := range []string{"", "{}", `{"format":"magpie-backup","version":9,"kdf":"x"}`} {
		if _, err := Open([]byte(data), "pw"); err == nil || errors.Is(err, ErrPassphrase) {
			t.Fatalf("%q: %v", data, err)
		}
	}
	if _, err := Seal(Bundle{}, ""); err == nil {
		t.Fatal("sealed with no passphrase")
	}
}

func TestTampered(t *testing.T) {
	data, err := Seal(Bundle{Version: 1}, "pw")
	if err != nil {
		t.Fatal(err)
	}
	// lowering the work of the key derivation is noticed
	bad := strings.Replace(string(data), `"iterations": 600000`, `"iterations": 100000`, 1)
	if _, err := Open([]byte(bad), "pw"); !errors.Is(err, ErrPassphrase) {
		t.Fatalf("tampered header: %v", err)
	}
}

func TestProfileKeys(t *testing.T) {
	got := profileKeys(map[string]string{"codex.effort": "", "claude.model": "", "codex.provider": "", "codex.model": ""})
	want := []string{"codex.provider", "claude.model", "codex.model", "codex.effort"}
	if !slices.Equal(got, want) {
		t.Fatalf("%v", got)
	}
}

// A sync seals a backup every round and opens the one on the server: the
// key is derived once a run, not once a backup, PBKDF2 being slow on
// purpose (davsync's tests ran past go test's 10 minutes under -race).
func TestSealDerivesOnce(t *testing.T) {
	pass := rand.Text() // one no earlier run derived a key for
	keysMu.Lock()
	before := len(keys)
	keysMu.Unlock()
	var sealed [][]byte
	for range 2 {
		data, err := Seal(Bundle{Version: 1}, pass)
		if err != nil {
			t.Fatal(err)
		}
		sealed = append(sealed, data)
	}
	for _, data := range sealed {
		if _, err := Open(data, pass); err != nil {
			t.Fatal(err)
		}
	}
	keysMu.Lock()
	derivedNow := len(keys) - before
	keysMu.Unlock()
	if derivedNow != 1 {
		t.Fatalf("derived %d keys for two backups under one passphrase, want 1", derivedNow)
	}
}

// A backup carries the whole plugins.json, which the other machine installs:
// the entries, the source a path names, its config and provider bindings. A
// path with no source is reported for relinking, never silently skipped. The
// subscriptions whose settings came with no account there are named
// (yapechan on Discord: the import said providers were added, and none
// showed).
func TestRestorePluginsAndSignIn(t *testing.T) {
	home(t)
	if err := os.MkdirAll(settings.Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(settings.Dir(), "plugins.json"), []byte(`{"plugins":[
		{"spec":"@magpie-community/opencode-cursor-auth"},{"spec":"/Users/me/mine"}],
		"config":{"provider":{"google":{"options":{"projectId":"team"}}}},
		"prefer":{"google":"@magpie-community/opencode-cursor-auth"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(provider.Path(), []byte(`{"providers":[
		{"id":"claude","models":["claude-opus-4-8"]},
		{"id":"acme","name":"Acme","chat":"https://acme.example.invalid/v1","key":"sk-acme"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := Collect(false, "test")
	if err != nil {
		t.Fatal(err)
	}
	data, err := Seal(b, "correct horse")
	if err != nil {
		t.Fatal(err)
	}

	home(t) // another machine
	old := addPluginState
	t.Cleanup(func() { addPluginState = old })
	var asked []string
	var state plugin.State
	addPluginState = func(_ context.Context, s plugin.State) ([]string, map[string]error) {
		state = s
		for _, e := range s.Plugins {
			asked = append(asked, e.Spec)
		}
		return asked[:1], map[string]error{"/Users/me/mine": errors.New("its package or Git repository can't be found, so relink it by hand")}
	}
	got, err := Open(data, "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	r, err := Restore(got, All)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(asked, []string{"@magpie-community/opencode-cursor-auth", "/Users/me/mine"}) {
		t.Fatalf("asked to install %v, want the npm plugin and the path", asked)
	}
	if state.Config["provider"].(map[string]any)["google"].(map[string]any)["options"].(map[string]any)["projectId"] != "team" ||
		state.Prefer["google"] != "@magpie-community/opencode-cursor-auth" {
		t.Fatalf("state restored: %+v, want the config and the binding", state)
	}
	if !slices.Equal(r.SignIn, []string{"claude"}) || !slices.Equal(r.Plugins, asked[:1]) ||
		r.PluginErrors["/Users/me/mine"] != "its package or Git repository can't be found, so relink it by hand" || len(r.NeedKey) != 0 {
		t.Fatalf("result: %+v, want claude to sign in to, the plugin added, the failure said, no key needed", r)
	}
	if p, err := provider.Find("acme"); err != nil || p.Key != "sk-acme" {
		t.Fatalf("acme's key: %+v %v", p, err)
	}

	// a backup from a magpie before plugins installs nothing
	asked = nil
	got.PluginState, got.Plugins = nil, nil
	if _, err := Restore(got, All); err != nil || asked != nil {
		t.Fatalf("an older backup asked to install %v (%v)", asked, err)
	}
}
