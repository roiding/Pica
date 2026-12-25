package provider

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/yetone/magpie/internal/plugin"
)

// Restoring and syncing a keyless provider keep this machine's balance
// token. A token supplied explicitly, or keys supplied with none, replaces it.
// A Volcengine access key (#1427) is kept the same way, the ID and Secret
// together.
func TestBackupBalanceToken(t *testing.T) {
	for _, op := range []struct {
		name string
		put  func([]Provider) error
	}{
		{"restore", func(ps []Provider) error { _, _, err := Restore(ps); return err }},
		{"mirror", func(ps []Provider) error { return Mirror(ps, nil) }},
	} {
		t.Run(op.name, func(t *testing.T) {
			for _, c := range []struct {
				name     string
				incoming Provider
				want     string
			}{
				{"without keys", Provider{}, "balance-here"},
				{"explicit token without keys", Provider{BalanceToken: "balance-new"}, "balance-new"},
				{"primary key with token", Provider{Key: "sk-new", BalanceToken: "balance-new"}, "balance-new"},
				{"primary key without token", Provider{Key: "sk-new"}, ""},
				{"spare key with token", Provider{Keys: []KeyAccount{{Key: "sk-new"}}, BalanceToken: "balance-new"}, "balance-new"},
				{"spare key without token", Provider{Keys: []KeyAccount{{Key: "sk-new"}}}, ""},
			} {
				t.Run(c.name, func(t *testing.T) {
					isolate(t)
					h := t.TempDir()
					t.Setenv("HOME", h)
					t.Setenv("USERPROFILE", h)
					t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
					t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
					t.Setenv("PATH", h)
					here := Provider{ID: "relay", Name: "Relay old", Chat: "https://old.example.com/v1",
						Key: "sk-here", KeyName: "main", KeyProtocol: Chat,
						Keys: []KeyAccount{{Name: "spare", Key: "sk-spare", Protocol: Anthropic}}, BalanceToken: "balance-here",
						AccessKeyID: "AK-here", SecretAccessKey: "SK-here"}
					if err := Save(here); err != nil {
						t.Fatal(err)
					}
					p := c.incoming
					p.ID, p.Name, p.Chat = "relay", "Relay new", "https://new.example.com/v1"
					if err := op.put([]Provider{p}); err != nil {
						t.Fatal(err)
					}
					ps, _ := Stored()
					if len(ps) != 1 {
						t.Fatalf("providers: %+v", ps)
					}
					got := ps[0]
					if got.BalanceToken != c.want || got.Name != p.Name || got.Chat != p.Chat {
						t.Fatalf("restored: %+v, want balance token %q and the incoming name and URL", got, c.want)
					}
					wantKeys := p
					if p.Key == "" && len(p.Keys) == 0 {
						wantKeys = here
					}
					if got.AccessKeyID != wantKeys.AccessKeyID || got.SecretAccessKey != wantKeys.SecretAccessKey {
						t.Fatalf("access key: %q %q, want %q %q", got.AccessKeyID, got.SecretAccessKey, wantKeys.AccessKeyID, wantKeys.SecretAccessKey)
					}
					if got.Key != wantKeys.Key || got.KeyName != wantKeys.KeyName || got.KeyProtocol != wantKeys.KeyProtocol || !slices.Equal(got.Keys, wantKeys.Keys) {
						t.Fatalf("keys: %+v, want %+v", got, wantKeys)
					}
				})
			}
		})
	}
}

// A backup or a sync carries the whole plugins.json: the plugins from npm,
// Git or a folder, the source a folder's package.json names, the config the
// plugins are handed and the provider bindings the user picked. The computer
// it comes to installs what it hasn't, from the package or repository a path
// names, and leaves nothing silently out. A key in an option goes only with
// the keys.
func TestPluginsCarried(t *testing.T) {
	isolate(t)
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	t.Setenv("PATH", h)
	list := filepath.Join(filepath.Dir(plugin.Dir()), "plugins.json")
	write := func(body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(list), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(list, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	local := filepath.Join(h, "my-plugin")
	if err := os.MkdirAll(local, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(local, "package.json"), []byte(`{"name":"@me/my-plugin","version":"2.3.4","repository":"https://github.com/me/my-plugin"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	write(`{"plugins":[
		{"spec":"@magpie-community/opencode-cursor-auth@0.3.0"},
		{"spec":` + strconv.Quote(local) + `, "options":{"token":"local-token"}},
		{"spec":"@magpie-community/middleware-model-map","off":true,"autoUpdate":"off",
		 "options":{"map":{"a":"b"},"apiKey":"sk-option","nested":{"authToken":"t","keep":1}}}],
		"config":{"provider":{"google":{"options":{"projectId":"p","apiKey":"config-key"}}}},
		"prefer":{"google":"` + local + `"}}`)

	keyless, err := Carried(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(keyless.Plugins) != 3 || keyless.Plugins[0].Spec != "@magpie-community/opencode-cursor-auth@0.3.0" {
		t.Fatalf("carried: %+v, want every plugin", keyless)
	}
	path := keyless.Plugins[1]
	if path.Package != "@me/my-plugin" || path.Repository != "https://github.com/me/my-plugin" || path.Version != "2.3.4" || path.Options["token"] != nil {
		t.Fatalf("carried path: %+v, want its package, repository and version but no key", path)
	}
	opts := keyless.Plugins[2].Options
	if !keyless.Plugins[2].Off || opts["apiKey"] != nil || opts["nested"].(map[string]any)["authToken"] != nil ||
		opts["map"] == nil || opts["nested"].(map[string]any)["keep"] == nil {
		t.Fatalf("carried without keys: %+v, want it off, its options with no key in them", keyless.Plugins[2])
	}
	if keyless.Config["provider"].(map[string]any)["google"].(map[string]any)["options"].(map[string]any)["apiKey"] != nil {
		t.Fatalf("carried config: %+v, want its key out", keyless.Config)
	}
	withKeys, err := Carried(true)
	if err != nil {
		t.Fatal(err)
	}
	if withKeys.Plugins[1].Options["token"] != "local-token" || withKeys.Plugins[2].Options["apiKey"] != "sk-option" {
		t.Fatalf("carried with keys: %+v, want the option's key too", withKeys)
	}

	// the other computer: the model-map middleware is here already, as the
	// user set it; the cursor plugin is not
	write(`{"plugins":[{"spec":"@magpie-community/middleware-model-map@1.0.0","options":{"map":{"x":"y"}}}]}`)
	oldAdd, oldHand := addPluginExact, handOver
	t.Cleanup(func() { addPluginExact, handOver = oldAdd, oldHand })
	var asked []string
	// the spec as the other computer has it, never resolved as a name
	addPluginExact = func(_ context.Context, spec string) (plugin.Entry, error) {
		asked = append(asked, spec)
		l := plugin.Load()
		l.Plugins = append(l.Plugins, plugin.Entry{Spec: spec})
		b, _ := json.Marshal(l)
		write(string(b))
		return plugin.Entry{Spec: spec}, nil
	}
	handed := 0
	handOver = func(context.Context, bool) map[string]error { handed++; return nil }
	added, failed := AddPluginState(context.Background(), withKeys)
	// A path is relinked from its npm package and version, not its folder.
	if len(failed) > 0 || !slices.Equal(added, []string{"@magpie-community/opencode-cursor-auth@0.3.0", "@me/my-plugin@2.3.4"}) ||
		!slices.Equal(asked, added) {
		t.Fatalf("added %v (asked %v, failed %v), want the cursor plugin and the path's npm package", added, asked, failed)
	}
	if handed != 1 {
		t.Fatalf("handed over %d times, want once: the plugin serves a built-in", handed)
	}
	got := plugin.Load().Plugins
	if len(got) != 3 || got[0].Spec != "@magpie-community/middleware-model-map@1.0.0" || got[0].Options["map"].(map[string]any)["a"] != "b" || got[0].AutoUpdate != plugin.AutoUpdateOff {
		t.Fatalf("plugins here: %+v, want its pinned version, middleware options and saved automatic-update choice", got)
	}

	// one turned off there comes off, with its options and its automatic
	// updates as the user set them there
	write(`{"plugins":[]}`)
	asked = nil
	if _, failed := AddPlugins(context.Background(), keyless.Plugins[2:]); len(failed) > 0 {
		t.Fatal(failed)
	}
	if got := plugin.Load().Plugins; len(got) != 1 || !got[0].Off || got[0].Options["map"] == nil || got[0].AutoUpdate != plugin.AutoUpdateOff {
		t.Fatalf("plugins here: %+v, want the middleware off with its options, its automatic updates off", got)
	}

	// nothing to add: nothing installed, nothing handed over
	asked, handed = nil, 0
	AddPlugins(context.Background(), keyless.Plugins[2:])
	if len(asked) != 0 || handed != 0 {
		t.Fatalf("asked %v, handed over %d times, for plugins already here", asked, handed)
	}
}

// A path plugin whose npm version can't be installed is put back from its
// Git repository, and a path that was mapped onto an npm install keeps its
// provider binding on that install.
func TestAddPluginStateFallsBackToGit(t *testing.T) {
	isolate(t)
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	t.Setenv("PATH", h)
	list := filepath.Join(filepath.Dir(plugin.Dir()), "plugins.json")
	write := func(body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(list), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(list, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"plugins":[]}`)
	oldAdd, oldHand := addPluginExact, handOver
	t.Cleanup(func() { addPluginExact, handOver = oldAdd, oldHand })
	var asked []string
	addPluginExact = func(_ context.Context, spec string) (plugin.Entry, error) {
		asked = append(asked, spec)
		if spec == "@me/plugin@2.3.4" {
			return plugin.Entry{}, errors.New("npm has no such version")
		}
		l := plugin.Load()
		l.Plugins = append(l.Plugins, plugin.Entry{Spec: spec})
		b, _ := json.Marshal(l)
		write(string(b))
		return plugin.Entry{Spec: spec}, nil
	}
	handOver = func(context.Context, bool) map[string]error { return nil }
	state := plugin.State{
		Plugins: []plugin.Entry{{Spec: "/Users/me/plugin", Package: "@me/plugin", Version: "2.3.4",
			Repository: "https://github.com/me/plugin"}},
		Prefer: map[string]string{"google": "/Users/me/plugin"},
	}
	added, failed := AddPluginState(context.Background(), state)
	if len(failed) > 0 || !slices.Equal(added, []string{"github:me/plugin"}) ||
		!slices.Equal(asked, []string{"@me/plugin@2.3.4", "github:me/plugin"}) {
		t.Fatalf("added %v (asked %v, failed %v), want npm tried before the Git repository", added, asked, failed)
	}
	if got := plugin.Load(); len(got.Plugins) != 1 || got.Plugins[0].Spec != "github:me/plugin" ||
		got.Prefer["google"] != "github:me/plugin" {
		t.Fatalf("plugins and bindings here: %+v, want the Git install and its binding", got)
	}
}

// A state with no config or binding clears the ones here: a restore puts
// the backup's whole plugins.json in, never a mixture.
func TestAddPluginStateMapsPreferAndClearsConfig(t *testing.T) {
	isolate(t)
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	t.Setenv("PATH", h)
	list := filepath.Join(filepath.Dir(plugin.Dir()), "plugins.json")
	if err := os.MkdirAll(filepath.Dir(list), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(list, []byte(`{"plugins":[{"spec":"@me/plugin@2.3.4"}],
		"config":{"old":true},"prefer":{"old":"@me/plugin@2.3.4"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	oldHand := handOver
	t.Cleanup(func() { handOver = oldHand })
	handOver = func(context.Context, bool) map[string]error { return nil }
	added, failed := AddPluginState(context.Background(), plugin.State{
		Plugins: []plugin.Entry{{Spec: "@me/plugin@2.3.4", Off: true}},
	})
	if len(failed) > 0 || len(added) != 0 {
		t.Fatalf("added %v, failed %v, want the plugin already here", added, failed)
	}
	got := plugin.Load()
	if !got.Plugins[0].Off || got.Config != nil || got.Prefer != nil {
		t.Fatalf("plugins here: %+v, want it off and the old config and binding gone", got)
	}
}

func TestAddPluginStatePinnedRestoreDoesNotApplyAutoUpdate(t *testing.T) {
	isolate(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("PATH", home)
	list := filepath.Join(filepath.Dir(plugin.Dir()), "plugins.json")
	write := func(body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(list), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(list, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"plugins":[]}`)
	oldAdd, oldHand := addPluginExact, handOver
	t.Cleanup(func() { addPluginExact, handOver = oldAdd, oldHand })
	addPluginExact = func(_ context.Context, spec string) (plugin.Entry, error) {
		state := plugin.Load()
		state.Plugins = append(state.Plugins, plugin.Entry{Spec: spec})
		b, _ := json.Marshal(state)
		write(string(b))
		return plugin.Entry{Spec: spec}, nil
	}
	handOver = func(context.Context, bool) map[string]error { return nil }
	state := plugin.State{Plugins: []plugin.Entry{{
		Spec: "/Users/me/plugin", Package: "@me/plugin", Version: "2.3.4", AutoUpdate: plugin.AutoUpdateOn,
	}}}
	added, failed := AddPluginState(context.Background(), state)
	if len(failed) > 0 || !slices.Equal(added, []string{"@me/plugin@2.3.4"}) {
		t.Fatalf("added %v, failed %v, want the recorded exact version without a restore error", added, failed)
	}
	got := plugin.Load().Plugins
	if len(got) != 1 || got[0].Spec != "@me/plugin@2.3.4" || got[0].AutoUpdate != "" {
		t.Fatalf("restored plugin = %+v, want its pinned exact version with no auto-update choice", got)
	}
}

func TestAddPluginsKeepsAutoUpdateChoice(t *testing.T) {
	isolate(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	list := filepath.Join(filepath.Dir(plugin.Dir()), "plugins.json")
	if err := os.MkdirAll(filepath.Dir(list), 0o700); err != nil {
		t.Fatal(err)
	}
	const spec = "@magpie-community/opencode-cursor-auth"
	body := "{\"plugins\":[{\"spec\":\"" + spec + "\"}]}"
	if err := os.WriteFile(list, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	added, failed := AddPlugins(context.Background(), []plugin.Entry{{Spec: spec, AutoUpdate: plugin.AutoUpdateOff}})
	if len(added) != 0 || len(failed) != 0 {
		t.Fatalf("added %v, failed %v", added, failed)
	}
	got := plugin.Load().Plugins
	if len(got) != 1 || got[0].Spec != spec || got[0].AutoUpdate != plugin.AutoUpdateOff {
		t.Fatalf("plugins after state import: %+v, want the existing unpinned plugin's update choice", got)
	}
}

// The subscriptions a backup or a sync brings the settings of, with no
// account here, are named: they show once signed in, and nothing else says
// so (yapechan on Discord).
func TestNotSignedIn(t *testing.T) {
	isolate(t)
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	t.Setenv("PATH", h)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(h, ".claude"))
	t.Setenv("CODEX_HOME", filepath.Join(h, ".codex"))
	ps := []Provider{
		{ID: "claude", Models: []string{"claude-opus-4-8"}},
		{ID: "cursor", Models: []string{"auto"}},
		{ID: "codex", Hidden: true},
		{ID: "relay", Name: "Relay", Chat: "https://relay.example.invalid/v1", Key: "sk"},
		{ID: "claude", Models: []string{"claude-opus-4-8"}},
	}
	if got := NotSignedIn(ps); !slices.Equal(got, []string{"claude", "cursor"}) {
		t.Fatalf("not signed in: %v, want claude and cursor", got)
	}
}
