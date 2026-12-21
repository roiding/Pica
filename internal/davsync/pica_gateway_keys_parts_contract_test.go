package davsync

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/backup"
	"github.com/yetone/magpie/internal/filememo"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// The gateway-key store rides the settings part: a legacy bundle without
// a key field keeps the old hash, but an explicit empty store doesn't; a
// keyed bundle's store is in the hash while this computer's own settings
// preferences are not.
func TestPicaGatewayKeysSettingsHashBoundaries(t *testing.T) {
	s := settings.Settings{Theme: "dark", Proxy: "direct", Window: []int{900, 700}}
	b := backup.Bundle{Keys: true, Settings: &s}
	legacy := s
	legacy.KeepOwn(settings.Settings{})
	j := legacyJSON(t, legacy)
	if hashes(b)["settings"] != sum(j) {
		t.Fatal("a bundle with no gateway-key field changed the legacy hash")
	}
	b.GatewayKeys = &[]access.Key{}
	empty := hashes(b)
	if empty["settings"] == sum(j) {
		t.Error("an explicit empty store is indistinguishable from an older bundle")
	}
	b.GatewayKeys = &[]access.Key{{ID: "client", Name: "Client", Secret: "fixture-secret"}}
	full := hashes(b)
	if empty["settings"] == full["settings"] {
		t.Error("gateway credentials are absent from the settings hash")
	}
	for _, part := range Parts {
		if part != "settings" && empty[part] != full[part] {
			t.Errorf("gateway keys changed the %s part", part)
		}
	}
	s.Proxy, s.Window = "http://localhost:7890", []int{1, 2}
	if full["settings"] != hashes(b)["settings"] {
		t.Error("this computer's own preferences changed the sync hash")
	}
}

// A settings take keeps the old gateway store when the source is legacy,
// replaces it with an explicit one, and clears it with an explicit empty
// store. A keyless settings upload has no say in the store.
func TestPicaGatewayKeysTakeSettingsBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name string
		keys *[]access.Key
	}{
		{"replace", &[]access.Key{{ID: "new", Secret: "fixture-new"}}},
		{"clear", &[]access.Key{}},
		{"legacy", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := &[]access.Key{{ID: "old", Secret: "fixture-old"}}
			to := backup.Bundle{Settings: &settings.Settings{Theme: "dark"}, GatewayKeys: old}
			from := backup.Bundle{Keys: true, Settings: &settings.Settings{Theme: "light"}, GatewayKeys: tc.keys}
			take(&to, from, "settings")
			want := tc.keys
			if want == nil {
				want = old
			}
			if to.Settings != from.Settings || !reflect.DeepEqual(to.GatewayKeys, want) || to.Keys || to.SettingsKeys == nil || !*to.SettingsKeys {
				t.Error("settings did not retain the gateway store and key flag")
			}
		})
	}
}

// A keyless settings upload can change the theme but keeps the server's
// gateway key and credentials, and does not modify the source bundle.
func TestPicaGatewayKeysKeylessSettingsBoundary(t *testing.T) {
	cur := settings.Settings{Theme: "dark", LANKey: "fixture-lan", LANKeyID: "default", GitHubToken: "fixture-github"}
	from := settings.Settings{Theme: "light"}
	keys := &[]access.Key{{ID: "client", Secret: "fixture-client"}}
	to := backup.Bundle{Keys: true, Settings: &cur, GatewayKeys: keys}
	take(&to, backup.Bundle{Settings: &from}, "settings")
	got := to.Settings
	if got.Theme != "light" || got.LANKey != cur.LANKey || got.LANKeyID != cur.LANKeyID || got.GitHubToken != cur.GitHubToken || !reflect.DeepEqual(to.GatewayKeys, keys) || !to.Keys {
		t.Errorf("a keyless settings upload erased credentials: %+v", got)
	}
	if from.GitHubToken != "" || from.LANKey != "" {
		t.Error("merging modified the keyless source bundle")
	}
}

// The gateway-key store rides the settings part, so the newer of the
// settings file and the key store decides both sides of a conflict.
func TestPicaGatewayKeysConflictBoundary(t *testing.T) {
	for _, localNewer := range []bool{false, true} {
		name := "remote newer"
		if localNewer {
			name = "key newer"
		}
		t.Run(name, func(t *testing.T) {
			t.Cleanup(provider.ForgetAccounts)
			fake := &fakeDAV{files: map[string][]byte{}, etags: map[string]string{}, dirs: map[string]bool{"/dav": true}, cond: true, putETag: true}
			srv := httptest.NewServer(fake)
			t.Cleanup(srv.Close)
			useNutstoreServer(t, srv)

			cfg := Config{URL: nutstoreURL, User: "me", Password: "pw", Passphrase: "gateway conflict fixture", Keys: true}
			newComputer(t).use(t)
			appdir.UseExecutable("")
			if err := settings.Save(settings.Settings{Theme: "dark"}); err != nil {
				t.Fatal(err)
			}
			old, err := access.Update("add-key", access.Change{Name: "Client"})
			if err != nil {
				t.Fatal(err)
			}
			who, ok := access.Authenticate(old)
			if !ok {
				t.Fatal("invalid fixture key")
			}
			if err := Configure(cfg); err != nil {
				t.Fatal(err)
			}
			if err := Now(context.Background()); err != nil {
				t.Fatal(err)
			}
			remotePath := "/dav/magpie/magpie.magpie-backup"
			fake.mu.Lock()
			data := append([]byte(nil), fake.files[remotePath]...)
			fake.mu.Unlock()
			remote, err := backup.Open(data, cfg.Passphrase)
			if err != nil {
				t.Fatal(err)
			}
			next, err := access.Update("rotate-key", access.Change{Key: who.KeyID})
			if err != nil {
				t.Fatal(err)
			}
			if err := settings.Save(settings.Settings{Theme: "system"}); err != nil {
				t.Fatal(err)
			}
			base := time.Now().Add(-3 * time.Hour)
			keyTime := base.Add(time.Hour)
			remote.Created = base.Add(2 * time.Hour)
			if localNewer {
				keyTime, remote.Created = remote.Created, keyTime
			}
			for file, changedAt := range map[string]time.Time{settings.Path(): base, access.Path(): keyTime} {
				if err := os.Chtimes(file, changedAt, changedAt); err != nil {
					t.Fatal(err)
				}
			}
			remote.Settings.Theme = "light"
			data, err = backup.Seal(remote, cfg.Passphrase)
			if err != nil {
				t.Fatal(err)
			}
			fake.mu.Lock()
			fake.files[remotePath], fake.etags[remotePath] = data, `"remote-change"`
			fake.mu.Unlock()
			if err := Now(context.Background()); err != nil {
				t.Fatal(err)
			}
			wantTheme, accepted, rejected := "light", old, next
			if localNewer {
				wantTheme, accepted, rejected = "system", next, old
			}
			if settings.Load().Theme != wantTheme {
				t.Error("key-store timestamp did not follow the settings conflict policy")
			}
			if _, ok := access.Authenticate(accepted); !ok {
				t.Error("the winning key is not active")
			}
			if _, ok := access.Authenticate(rejected); ok {
				t.Error("the losing key remains active")
			}
		})
	}
}

// A setup saved before gateway keys and sign-ins always travelled still
// loads as carrying them, and Configure cannot turn either off.
func TestPicaGatewayKeysLegacySetupForcedOn(t *testing.T) {
	newComputer(t).use(t)
	appdir.UseExecutable("")
	t.Cleanup(filememo.Forget)
	t.Cleanup(provider.ForgetAccounts)
	if err := access.ConfigureLAN(true, false); err != nil {
		t.Fatal(err)
	}
	if err := settings.Save(settings.Settings{Theme: "dark"}); err != nil {
		t.Fatal(err)
	}
	legacy := `{"url":"https://dav.jianguoyun.com/dav/","user":"me","password":"pw","passphrase":"forced keys fixture","keys":false,"signIns":false}`
	if err := os.WriteFile(path("sync.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	filememo.Forget()
	c, ok := Load()
	if !ok {
		t.Fatal("legacy setup did not load")
	}
	if !c.Keys || !c.SignIns {
		t.Fatalf("an older setup loaded without keys/sign-ins: %+v", c)
	}
	b, err := collect(c)
	if err != nil {
		t.Fatal(err)
	}
	if !b.Keys || b.GatewayKeys == nil || len(*b.GatewayKeys) == 0 {
		t.Fatalf("sync collection left gateway keys out: %+v", b)
	}
	if err := Configure(Config{URL: nutstoreURL, User: "me", Password: "pw", Passphrase: "forced keys fixture", Keys: false, SignIns: false}); err != nil {
		t.Fatal(err)
	}
	filememo.Forget()
	c, ok = Load()
	if !ok {
		t.Fatal("configured setup did not load")
	}
	if !c.Keys || !c.SignIns {
		t.Fatalf("Configure turned keys/sign-ins off: %+v", c)
	}
	raw, err := os.ReadFile(path("sync.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Keys    bool `json:"keys"`
		SignIns bool `json:"signIns"`
	}
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if !saved.Keys || !saved.SignIns {
		t.Fatalf("Configure saved keys/sign-ins off: %+v", saved)
	}
}

func legacyJSON(t *testing.T, s settings.Settings) []byte {
	t.Helper()
	j, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return j
}
