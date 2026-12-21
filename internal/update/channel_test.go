package update

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/settings"
)

// stableFor saves Settings' Update channel for one test and puts the one
// before back after it.
func stableFor(t *testing.T, channel string) {
	t.Helper()
	before := settings.Load()
	s := before
	s.UpdateChannel = channel
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { settings.Save(before) })
}

// A configured custom feed still receives channel and lang in the query,
// but Pica has one release stream: the response is not a channel pick.
func TestLatestCustomFeedKeepsChannelAndLangQuery(t *testing.T) {
	var (
		mu    sync.Mutex
		asked []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.RawQuery)
		mu.Unlock()
		json.NewEncoder(w).Encode(Release{
			Version: "0.1.4000",
			Assets: map[string]Asset{BinaryAsset(): {
				URL:    "https://example.invalid/" + BinaryAsset(),
				Size:   1,
				SHA256: strings.Repeat("ab", 32),
			}},
		})
	}))
	defer srv.Close()
	t.Setenv("MAGPIE_UPDATE_FEED", srv.URL+"/api/latest")
	ctx := context.Background()

	for _, c := range []struct{ channel, lang, query string }{
		{"", "zh", "lang=zh"},
		{"", "", ""},
		{settings.UpdateStable, "zh", "channel=stable&lang=zh"},
		{settings.UpdateStable, "", "channel=stable"},
		{settings.UpdateDaily, "ja", "channel=daily&lang=ja"},
		{settings.UpdateDaily, "", "channel=daily"},
	} {
		t.Run(fmt.Sprintf("%q %q", c.channel, c.lang), func(t *testing.T) {
			stableFor(t, c.channel)
			mu.Lock()
			asked = nil
			mu.Unlock()
			rel, err := LatestIn(ctx, c.lang)
			if err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(asked) != 1 || asked[0] != c.query {
				t.Fatalf("asked %q, want %q", asked, c.query)
			}
			if rel.Version != "0.1.4000" {
				t.Fatalf("got %s, want the single Pica release", rel.Version)
			}
		})
	}
}

// What's new after a Stable update is every release since the one
// installed, read as one list: the cap of 40 is every version's only.
func TestStableNotesAreAll(t *testing.T) {
	var notes []Note
	for i := 1; i <= 120; i++ {
		notes = append(notes, Note{Version: fmt.Sprintf("0.1.%d", 1000+i), Notes: fmt.Sprintf("- change %d", i)})
	}
	stableFor(t, "")
	if got := Between(notes, "0.1.1000", "0.1.1120"); len(got) != MaxNotes || got[0].Version != "0.1.1120" {
		t.Fatalf("every version: %d notes, first %s", len(got), got[0].Version)
	}
	stableFor(t, settings.UpdateStable)
	got := Between(notes, "0.1.1000", "0.1.1120")
	if len(got) != 120 || got[0].Version != "0.1.1120" || got[119].Version != "0.1.1001" {
		t.Fatalf("stable: %d notes", len(got))
	}
	if MostNotes() != StableMaxNotes {
		t.Fatalf("MostNotes on stable: %d", MostNotes())
	}
	// Daily's update is a day of releases, read as one list too
	stableFor(t, settings.UpdateDaily)
	if got := Between(notes, "0.1.1000", "0.1.1120"); len(got) != 120 || MostNotes() != StableMaxNotes {
		t.Fatalf("daily: %d notes, MostNotes %d", len(got), MostNotes())
	}
}

// Every channel reads Pica's GitHub release by default. The test feed
// override is used only when configured and falls back to GitHub on error.
func TestEveryChannelUsesPicaGitHubByDefault(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		channel string
		picked  bool
	}{{"", false}, {settings.UpdateDaily, true}, {settings.UpdateStable, true}} {
		name := c.channel
		if name == "" {
			name = "every version"
		}
		t.Run(name, func(t *testing.T) {
			stableFor(t, c.channel)
			if Picked() != c.picked || Channel() != c.channel {
				t.Fatalf("%q: Picked %v, Channel %q", c.channel, Picked(), Channel())
			}

			// With no test feed configured, Pica reads GitHub directly.
			t.Setenv("MAGPIE_UPDATE_FEED", "")
			if fallsBack(ctx) || !githubOnly() {
				t.Errorf("%q without custom feed: fallsBack %v, githubOnly %v",
					c.channel, fallsBack(ctx), githubOnly())
			}

			// A failing test feed falls back to GitHub.
			t.Setenv("MAGPIE_UPDATE_FEED", "http://127.0.0.1:1/api/latest")
			if !fallsBack(ctx) || githubOnly() {
				t.Errorf("%q custom feed: fallsBack %v, githubOnly %v",
					c.channel, fallsBack(ctx), githubOnly())
			}
		})
	}
}

// Settings take "stable", "daily" or nothing; anything else is refused, and the
// value is kept as saved.
func TestUpdateChannelSaved(t *testing.T) {
	stableFor(t, settings.UpdateStable)
	if got := settings.Load().UpdateChannel; got != "stable" || !Stable() {
		t.Fatalf("saved stable, read %q", got)
	}
	stableFor(t, settings.UpdateDaily)
	if got := settings.Load().UpdateChannel; got != "daily" || Stable() || Channel() != "daily" {
		t.Fatalf("saved daily, read %q", got)
	}
	stableFor(t, settings.UpdateStable)
	for _, bad := range []string{"Stable", "beta", "every", " stable", "Daily", "weekly"} {
		s := settings.Load()
		s.UpdateChannel = bad
		if err := settings.Save(s); err == nil {
			t.Errorf("%q was saved", bad)
		}
	}
	if got := settings.Load().UpdateChannel; got != "stable" {
		t.Fatalf("a refused save changed it: %q", got)
	}
}
