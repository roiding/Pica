package davsync

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/backup"
	"github.com/yetone/magpie/internal/filememo"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// The only sync destination is the official 坚果云 WebDAV folder. Every
// removed channel and every other WebDAV address is refused before a
// request is made, and the old setup stays on disk for manual recovery.
func TestPicaConfigureRejectsRemovedChannels(t *testing.T) {
	newComputer(t).use(t)
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()
	for _, address := range []string{
		"s3://bucket/team",
		"github://me/repo/magpie",
		"azure://acct/backups",
		"gdrive://ada@example.com/Backups",
		other.URL + "/dav/",
		"http://dav.jianguoyun.com/dav/",
	} {
		err := Configure(Config{URL: address, User: "me", Password: "pw", Passphrase: "correct horse"})
		if err == nil || !strings.Contains(err.Error(), "no longer supported") || !strings.Contains(err.Error(), nutstoreURL) {
			t.Errorf("Configure(%q): %v, want a reconfiguration error naming %s", address, err, nutstoreURL)
		}
		if err := Check(Config{URL: address}); err == nil {
			t.Errorf("Check(%q) accepted a removed or unsupported address", address)
		}
		if _, ok := Load(); ok {
			t.Errorf("Configure(%q) saved a setup", address)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("a rejected address was contacted %d times", hits.Load())
	}
}

// A legacy sync.json still parses and is shown as what it was, but never
// contacted; configuring 坚果云 keeps it under Other and Servers for manual
// recovery and clears the active backend's old fields.
func TestPicaConfigureKeepsLegacySetup(t *testing.T) {
	newComputer(t).use(t)
	legacy := Config{
		URL: "s3://bucket/team", User: "AKID", Password: "secret",
		Passphrase: "correct horse", Endpoint: "https://acc.r2.cloudflarestorage.com",
		Region: "auto", PathStyle: true, Keys: true, Agents: true,
	}
	writeSetup(t, legacy)
	filememo.Forget()
	old, ok := Load()
	if !ok || !old.Legacy() || !old.S3() || old.Kind() != "S3" {
		t.Fatalf("legacy setup loaded as %+v, ok=%v", old, ok)
	}
	if v := Status(); v.Kind != "s3" || v.URL != legacy.URL || v.Other != nil {
		t.Fatalf("legacy status: %+v", v)
	}
	if err := Configure(Config{URL: nutstoreURL, User: "me", Password: "pw", Passphrase: "correct horse"}); err != nil {
		t.Fatal(err)
	}
	filememo.Forget()
	got, ok := Load()
	if !ok || got.URL != nutstoreURL || got.Kind() != "WebDAV" {
		t.Fatalf("configured setup: %+v, ok=%v", got, ok)
	}
	if got.Endpoint != "" || got.Region != "" || got.PathStyle {
		t.Fatalf("active setup kept the old backend's fields: %+v", got)
	}
	if got.Other == nil || got.Other.URL != legacy.URL || got.Other.Password != legacy.Password || got.Other.Endpoint != legacy.Endpoint || got.Other.Region != legacy.Region || !got.Other.PathStyle {
		t.Fatalf("Other lost the legacy server: %+v", got.Other)
	}
	if s, ok := got.Servers["s3"]; !ok || s.URL != legacy.URL || s.Password != legacy.Password || s.Endpoint != legacy.Endpoint {
		t.Fatalf("Servers lost the legacy server: %+v", got.Servers)
	}
	if v := Status(); v.Kind != "webdav" || v.Other == nil || v.Other.Kind != "s3" || v.Servers["s3"].URL != legacy.URL {
		t.Fatalf("status after configuring Nutstore: %+v", v)
	}
}

// Config.Nutstore accepts only the official 坚果云 WebDAV folder: HTTPS,
// that host, /dav, and no userinfo, query or fragment.
func TestPicaNutstoreURLContract(t *testing.T) {
	for _, address := range []string{
		"https://dav.jianguoyun.com/dav/",
		"https://dav.jianguoyun.com/dav",
		" https://DAV.JIANGUOYUN.COM/dav/ ",
	} {
		c := Config{URL: address}
		if !c.Nutstore() || c.Legacy() || c.Kind() != "WebDAV" {
			t.Errorf("%q: Nutstore=%v Legacy=%v Kind=%q", address, c.Nutstore(), c.Legacy(), c.Kind())
		}
		if err := Check(c); err != nil {
			t.Errorf("Check(%q): %v", address, err)
		}
	}
	for _, address := range []string{
		"http://dav.jianguoyun.com/dav/",
		"https://dav.jianguoyun.com/",
		"https://dav.jianguoyun.com/dav/other",
		"https://user@dav.jianguoyun.com/dav/",
		"https://dav.jianguoyun.com/dav/?x=1",
		"https://dav.jianguoyun.com/dav/#frag",
		"https://dav.jianguoyun.com:8443/dav/",
	} {
		c := Config{URL: address}
		if c.Nutstore() || !c.Legacy() {
			t.Errorf("%q: Nutstore=%v Legacy=%v, want rejected", address, c.Nutstore(), c.Legacy())
		}
		if err := Check(c); err == nil {
			t.Errorf("Check(%q) accepted an unsupported address", address)
		}
	}
}

// A WebDAV MOVE cannot carry If-Match: when another computer's write lands
// between the version check and the move, the write is blind. The next
// sync must merge from before it, so this computer's change goes back up
// beside the other's instead of being lost (#1776).
func TestWebDAVBlindWriteGoneOverIsMergedAgain(t *testing.T) {
	fake := &fakeDAV{
		files: map[string][]byte{}, etags: map[string]string{}, dirs: map[string]bool{"/dav": true},
		cond: true, putETag: true, move: true,
	}
	var armed, injected atomic.Bool
	var newer []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "MOVE" && armed.Load() && injected.CompareAndSwap(false, true) {
			fake.mu.Lock()
			fake.n++
			fake.files[backupFile], fake.etags[backupFile] = newer, fmt.Sprintf(`"%d"`, fake.n)
			fake.mu.Unlock()
		}
		fake.ServeHTTP(w, r)
	}))
	defer srv.Close()
	useNutstoreServer(t, srv)
	cfg := Config{URL: nutstoreURL, User: "me", Password: "pw", Passphrase: "correct horse", Keys: true, Agents: true}
	ctx := context.Background()
	sync := func(t *testing.T) {
		t.Helper()
		if err := Now(ctx); err != nil {
			t.Fatal(err)
		}
	}
	remoteBundle := func(t *testing.T) backup.Bundle {
		t.Helper()
		b, err := backup.Open(onServer(fake, backupFile), cfg.Passphrase)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	name := func(ps []provider.Provider) string {
		for _, p := range ps {
			if p.ID == "deepseek" {
				return p.Name
			}
		}
		return ""
	}

	a, b := newComputer(t), newComputer(t)
	a.use(t)
	provider.Save(provider.Provider{ID: "deepseek", Name: "DeepSeek", Chat: "https://api.deepseek.com/v1", Key: "k1"})
	settings.Save(settings.Settings{Theme: "light"})
	if err := Configure(cfg); err != nil {
		t.Fatal(err)
	}
	sync(t)
	b.use(t)
	if err := Configure(cfg); err != nil {
		t.Fatal(err)
	}
	sync(t)
	if got := name(must(provider.Stored())); got != "DeepSeek" {
		t.Fatalf("B's first sync: %q", got)
	}

	fake.mu.Lock()
	was, wasTag := fake.files[backupFile], fake.etags[backupFile]
	fake.mu.Unlock()

	a.use(t)
	provider.Save(provider.Provider{ID: "deepseek", Name: "DeepSeek A", Chat: "https://api.deepseek.com/v1", Key: "k1"})
	sync(t)
	if got := name(remoteBundle(t).Providers); got != "DeepSeek A" {
		t.Fatalf("A's write: %q", got)
	}
	fake.mu.Lock()
	newer = append([]byte(nil), fake.files[backupFile]...)
	fake.files[backupFile], fake.etags[backupFile] = was, wasTag
	fake.mu.Unlock()

	// B read the version both had; A's write lands just before B's MOVE.
	armed.Store(true)
	b.use(t)
	s := settings.Load()
	s.Theme = "dark"
	settings.Save(s)
	sync(t)
	if got := remoteBundle(t); name(got.Providers) != "DeepSeek" || got.Settings.Theme != "dark" {
		t.Fatalf("B's blind write over A's: %q %q", name(got.Providers), got.Settings.Theme)
	}

	// A's next sync finds B's file and merges from before its blind write.
	a.use(t)
	sync(t)
	if got := name(must(provider.Stored())); got != "DeepSeek A" {
		t.Fatalf("A's rename after its next sync: %q", got)
	}
	if got := settings.Load().Theme; got != "dark" {
		t.Fatalf("B's theme on A: %q", got)
	}
	if got := remoteBundle(t); name(got.Providers) != "DeepSeek A" || got.Settings.Theme != "dark" {
		t.Fatalf("server after A's next sync: %q %q", name(got.Providers), got.Settings.Theme)
	}

	b.use(t)
	sync(t)
	if got := name(must(provider.Stored())); got != "DeepSeek A" {
		t.Fatalf("A's rename on B: %q", got)
	}
	if got := settings.Load().Theme; got != "dark" {
		t.Fatalf("B's theme on B: %q", got)
	}
	fake.mu.Lock()
	puts := fake.puts
	fake.mu.Unlock()
	a.use(t)
	sync(t)
	b.use(t)
	sync(t)
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.puts != puts {
		t.Fatalf("written again once both have it: %d writes", fake.puts-puts)
	}
}
