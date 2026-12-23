package davsync

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/backup"
	"github.com/yetone/magpie/internal/library"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// A providers-only upload carries providers and their keys without changing
// the remote's settings or library credentials. A computer that leaves the
// library out keeps its local library and never exports it.
func TestProviderKeysPreserveOtherSecretsSync(t *testing.T) {
	for _, libraryOff := range []bool{false, true} {
		t.Run(fmt.Sprintf("libraryOff=%v", libraryOff), func(t *testing.T) {
			f, _, cfg := newFakeWebDAV(t)
			cfg.Keys, cfg.Agents = false, false
			a, b, c := newComputer(t), newComputer(t), newComputer(t)
			use := func(c computer) {
				t.Helper()
				c.use(t)
				appdir.UseExecutable("")
				provider.ForgetAccounts()
			}
			t.Cleanup(provider.ForgetAccounts)
			now := func() {
				t.Helper()
				if err := Now(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			remote := func() backup.Bundle {
				t.Helper()
				f.mu.Lock()
				data := slices.Clone(f.files[backupFile])
				f.mu.Unlock()
				got, err := backup.Open(data, cfg.Passphrase)
				if err != nil {
					t.Fatal(err)
				}
				return got
			}
			private := func(name string) {
				t.Helper()
				s := settings.Load()
				s.Theme, s.GitHubToken = "dark", "fixture-"+name+"-github"
				if err := settings.Save(s); err != nil {
					t.Fatal(err)
				}
				if _, err := library.SaveServer("", library.Server{Name: "github", Transport: "stdio", Command: "fixture-mcp",
					Env: map[string]string{"GITHUB_TOKEN": "fixture-" + name + "-mcp"}, Agents: []string{}}); err != nil {
					t.Fatal(err)
				}
			}
			say := func(text string) {
				t.Helper()
				if _, err := library.SaveInstructions(library.InstructionsChange{Shared: &text}); err != nil {
					t.Fatal(err)
				}
			}

			use(a)
			private("a")
			say("Initial shared instructions.")
			if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Chat: "https://relay.example.com/v1", Key: "fixture-a-provider"}); err != nil {
				t.Fatal(err)
			}
			if err := Configure(cfg); err != nil {
				t.Fatal(err)
			}
			now()
			initial := remote()
			if !initial.Keys || initial.Library == nil || len(initial.Library.MCP) != 1 || initial.Library.MCP[0].Env["GITHUB_TOKEN"] != "fixture-a-mcp" || initial.Settings.GitHubToken != "fixture-a-github" || initial.Providers[0].Key != "fixture-a-provider" {
				t.Fatalf("the initial remote did not carry the sealed credentials: %+v", initial)
			}
			if raw := string(onServer(f, backupFile)); strings.Contains(raw, "fixture-a-provider") {
				t.Fatal("the provider key reached the server in the clear")
			}

			use(b)
			private("b")
			say("Private instructions.")
			keyed := cfg
			if libraryOff {
				off := false
				keyed.Library = &off
			}
			if err := Configure(keyed); err != nil {
				t.Fatal(err)
			}
			now()
			if settings.Load().GitHubToken != "fixture-a-github" {
				t.Fatalf("joining did not bring the synced settings token: %q", settings.Load().GitHubToken)
			}
			lib, err := library.Collect()
			if err != nil {
				t.Fatal(err)
			}
			wantText, wantToken := "Initial shared instructions.", "fixture-a-mcp"
			if libraryOff {
				wantText, wantToken = "Private instructions.", "fixture-b-mcp"
			}
			if lib.Texts["default"] != wantText || lib.MCP[0].Env["GITHUB_TOKEN"] != wantToken {
				t.Fatalf("b after joining: text=%q token=%q, want %q %q", lib.Texts["default"], lib.MCP[0].Env["GITHUB_TOKEN"], wantText, wantToken)
			}
			p, err := provider.Find("relay")
			if err != nil {
				t.Fatal(err)
			}
			p.Name = "Renamed by B"
			if err := provider.Save(*p); err != nil {
				t.Fatal(err)
			}
			now()
			got := remote()
			if got.Providers[0].Name != p.Name || got.Providers[0].Key != "fixture-a-provider" {
				t.Fatal("the providers-only change did not keep the synced provider key")
			}
			if got.Settings.GitHubToken != "fixture-a-github" || got.Library.MCP[0].Env["GITHUB_TOKEN"] != "fixture-a-mcp" {
				t.Fatal("the providers-only upload changed the remote settings or library credentials")
			}
			plain, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(plain), "fixture-b-mcp") {
				t.Fatal("a computer with the library left out exported its local library")
			}

			use(a)
			now()
			say("Updated shared instructions.")
			s := settings.Load()
			s.Theme = "light"
			if err := settings.Save(s); err != nil {
				t.Fatal(err)
			}
			now()
			if remote().Providers[0].Key != "fixture-a-provider" {
				t.Fatal("a later settings/library upload lost the synced provider key")
			}
			use(b)
			now()
			if got := settings.Load(); got.Theme != "light" || got.GitHubToken != "fixture-a-github" {
				t.Errorf("a later settings download lost the synced GitHub token: %+v", got)
			}
			lib, err = library.Collect()
			if err != nil {
				t.Fatal(err)
			}
			if libraryOff {
				if lib.Texts["default"] != "Private instructions." || lib.MCP[0].Env["GITHUB_TOKEN"] != "fixture-b-mcp" {
					t.Error("a later sync changed B's library while B left it out", err)
				}
			} else if lib.Texts["default"] != "Updated shared instructions." || lib.MCP[0].Env["GITHUB_TOKEN"] != "fixture-a-mcp" {
				t.Error("a later library download lost the synced MCP token", err)
			}

			use(c)
			private("c")
			if err := Configure(cfg); err != nil {
				t.Fatal(err)
			}
			now()
			lib, err = library.Collect()
			if err != nil || lib.Texts["default"] != "Updated shared instructions." || lib.MCP[0].Env["GITHUB_TOKEN"] != "fixture-a-mcp" {
				t.Error("joining did not bring the shared library credentials", err)
			}
			if got := settings.Load(); got.Theme != "light" || got.GitHubToken != "fixture-a-github" {
				t.Error("joining did not bring the shared settings credentials")
			}
			if ps, _ := provider.Stored(); len(ps) != 1 || ps[0].Key != "fixture-a-provider" {
				t.Error("joining did not bring the shared provider key")
			}
			got = remote()
			plain, err = json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(plain), "fixture-c-mcp") || strings.Contains(string(plain), "fixture-c-github") {
				t.Error("the joining computer uploaded its local credentials")
			}
		})
	}
}

func TestTakeScopedPartCredentials(t *testing.T) {
	for _, part := range []string{"providers", "library"} {
		for _, server := range []string{"keyless", "full", "scoped"} {
			for _, source := range []string{"keyless", "full", "scoped", "clear"} {
				t.Run(part+"/"+server+"/"+source, func(t *testing.T) {
					makeBundle := func(policy, value string) backup.Bundle {
						b := backup.Bundle{Version: backup.BundleVersion, Keys: policy == "full", SettingsKeys: backup.Flag(true),
							Settings:  &settings.Settings{GitHubToken: value},
							Providers: []provider.Provider{{ID: "relay", Name: value, Key: value, BalanceToken: value}},
							Library: &library.Bundle{MCP: []*library.Server{{Name: "github", Transport: "stdio", Command: "fixture-mcp",
								Env: map[string]string{"GITHUB_TOKEN": value}, Headers: map[string]string{"Authorization": value}}}}}
						if policy == "scoped" || policy == "clear" {
							// Use the wire field so these tests also run on an older reader.
							if err := json.Unmarshal(fmt.Appendf(nil, `{"%sKeys":true}`, part), &b); err != nil {
								t.Fatal(err)
							}
						}
						return b
					}
					old, next := "fixture-server", "fixture-source"
					if server == "keyless" {
						old = ""
					}
					if source == "keyless" || source == "clear" {
						next = ""
					}
					to, from := makeBundle(server, old), makeBundle(source, next)
					beforeTo, _ := json.Marshal(to)
					beforeFrom, _ := json.Marshal(from)
					merged := to
					take(&merged, from, part)
					if merged.SettingsKeys != to.SettingsKeys || merged.Settings != to.Settings {
						t.Error("taking one part changed another part's credential policy or settings")
					}
					if part == "providers" {
						// the whole-bundle bit follows the providers' own when
						// this upload carried them, so a magpie that reads no
						// per-part ones still keeps the server's keys when it
						// uploads after a keyed one
						if (from.Keys || (from.ProvidersKeys != nil && *from.ProvidersKeys)) && (merged.ProvidersKeys != nil && *merged.ProvidersKeys) && !merged.Keys {
							t.Error("the providers carry their scope without the whole-bundle bit, which an older reader would lose the keys to")
						}
					} else if merged.Keys != to.Keys {
						t.Error("taking the library changed the providers' or the whole bundle's credential policy")
					}
					want := next
					if source == "keyless" && server != "keyless" {
						want = old
					}
					if part == "library" && source == "clear" {
						// an empty secret is not a clear: it is mostly a
						// redaction the uploader downloaded and never held
						want = old
					}
					if part == "providers" {
						p := merged.Providers[0]
						if p.Key != want || p.BalanceToken != want || merged.Library != to.Library {
							t.Error("provider credentials were lost, an explicit clear was ignored, or the library changed")
						}
					} else if merged.Library.MCP[0].Env["GITHUB_TOKEN"] != want || merged.Library.MCP[0].Headers["Authorization"] != want || !reflect.DeepEqual(merged.Providers, to.Providers) {
						t.Error("library credentials were lost, an explicit clear was ignored, or providers changed")
					}
					plain, _ := json.Marshal(merged)
					var fields map[string]json.RawMessage
					if err := json.Unmarshal(plain, &fields); err != nil {
						t.Fatal(err)
					}
					if (merged.Keys || string(fields[part+"Keys"]) == "true") != (server != "keyless" || source != "keyless") {
						t.Error("the selected part did not retain its own credential scope")
					}
					afterTo, _ := json.Marshal(to)
					afterFrom, _ := json.Marshal(from)
					if !slices.Equal(beforeTo, afterTo) || !slices.Equal(beforeFrom, afterFrom) {
						t.Error("taking a part mutated an input bundle")
					}
				})
			}
		}
	}
}

// A providers upload carries the saved proxies they name, and a keyless one
// keeps the passwords the server already has.
func TestTakeSavedProxies(t *testing.T) {
	to := backup.Bundle{Version: backup.BundleVersion, Keys: true, ProvidersKeys: backup.Flag(true),
		Proxies: &[]settings.NamedProxy{{ID: "px1", Name: "Office", URL: "http://o:1", Pass: "server"}}}
	from := backup.Bundle{Version: backup.BundleVersion, ProvidersKeys: backup.Flag(false),
		Proxies: &[]settings.NamedProxy{{ID: "px1", Name: "Office", URL: "http://o:2"}, {ID: "px2", Name: "Home", URL: "http://h:1"}}}
	take(&to, from, "providers")
	if to.Proxies == nil || len(*to.Proxies) != 2 || (*to.Proxies)[0].URL != "http://o:2" || (*to.Proxies)[0].Pass != "server" {
		t.Fatalf("%+v", to.Proxies)
	}
	if backup.Bundle(to).Proxies == nil || hashes(to)["providers"] == hashes(backup.Bundle{Version: backup.BundleVersion})["providers"] {
		t.Fatal("a change in the saved proxies doesn't change the providers' hash")
	}
}
