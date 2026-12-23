package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/update"
)

// Pica publishes one release stream, so a fresh install stays on every
// version: its first check must not invent a separate Stable pick. A
// feed that can't be read leaves the fresh-install check for the next
// check; an install that ran before doesn't ask for an extra release.
func TestFreshStableInstallStaysOnStable(t *testing.T) {
	const newest = "0.1.12"
	var down atomic.Bool
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if down.Load() {
			http.Error(w, "down", 502)
			return
		}
		json.NewEncoder(w).Encode(update.Release{Version: newest, Assets: map[string]update.Asset{
			update.BinaryAsset(): {URL: "https://example.invalid/asset", SHA256: strings.Repeat("0", 64)},
		}})
	}))
	defer srv.Close()
	t.Setenv("MAGPIE_UPDATE_FEED", srv.URL)
	oldV := Version
	defer func() { Version = oldV }()
	o := updates
	defer func() { updates = o }()
	defer freshInstall.Store(false)

	// start is a first run of version in a new pica folder, or (used)
	// one that held settings before this run; then the first check
	run := func(t *testing.T, version string, used bool) updateJSON {
		t.Helper()
		sandboxHome(t)
		Version = version
		if used {
			s := settings.Load()
			s.Theme = "dark"
			if err := settings.Save(s); err != nil {
				t.Fatal(err)
			}
			old := started.Add(-time.Hour)
			if err := os.Chtimes(filepath.Join(settings.Dir(), "settings.json"), old, old); err != nil {
				t.Fatal(err)
			}
		}
		(&whatsNew{}).start()
		updates = &updater{}
		updates.check()
		return updates.json()
	}

	t.Run("a fresh install stays on every version", func(t *testing.T) {
		j := run(t, newest, false)
		if got := settings.Load().UpdateChannel; got != "" {
			t.Fatalf("channel %q", got)
		}
		if j.State != "latest" || j.Latest != newest {
			t.Fatalf("the one stream: %+v", j)
		}
		if freshInstall.Load() {
			t.Fatal("still asks at the next check")
		}
	})
	t.Run("an older fresh install isn't relabelled Stable", func(t *testing.T) {
		j := run(t, "0.1.11", false)
		if got := settings.Load().UpdateChannel; got != "" {
			t.Fatalf("channel %q", got)
		}
		if j.State != "available" || j.Latest != newest {
			t.Fatalf("the one stream: %+v", j)
		}
	})
	t.Run("pica ran here before", func(t *testing.T) {
		before := asked.Load()
		run(t, "0.1.11", true)
		if got := settings.Load().UpdateChannel; got != "" {
			t.Fatalf("channel %q", got)
		}
		if n := asked.Load() - before; n != 1 {
			t.Fatalf("the feed was asked %d times, not once for the check itself", n)
		}
	})
	t.Run("the feed down is unknown, asked again", func(t *testing.T) {
		down.Store(true)
		run(t, "0.1.11", false)
		if got := settings.Load().UpdateChannel; got != "" {
			t.Fatalf("channel %q on a failed read", got)
		}
		if !freshInstall.Load() {
			t.Fatal("a failed read settled it")
		}
		down.Store(false)
		updates.check()
		if got := settings.Load().UpdateChannel; got != "" {
			t.Fatalf("the next check: channel %q", got)
		}
		if freshInstall.Load() {
			t.Fatal("the next successful check didn't settle it")
		}
	})
}
