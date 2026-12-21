package update

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/settings"
)

// Pica publishes one release stream. Stable and Daily resolve GitHub's
// latest release rather than asking for a separate channel pick.
func TestChannelsResolveTheLatestGitHubRelease(t *testing.T) {
	for _, channel := range []string{"", settings.UpdateStable, settings.UpdateDaily} {
		name := channel
		if name == "" {
			name = "every version"
		}
		t.Run(name, func(t *testing.T) {
			w := newFallbackWorld(t, "0.1.4000")
			w.digestOnly = true
			stableFor(t, channel)
			rel, err := LatestIn(context.Background(), "zh")
			if err != nil {
				t.Fatal(err)
			}
			if rel.Version != "0.1.4000" || rel.Signed != nil {
				t.Fatalf("release %+v", rel)
			}
			if w.latestHits.Load() == 0 {
				t.Fatal("GitHub's latest release was not asked for")
			}
		})
	}
}

// LatestStable compares a fresh install with the same latest release as
// every channel.
func TestLatestStableUsesGitHubLatest(t *testing.T) {
	w := newFallbackWorld(t, "0.1.4000")
	w.digestOnly = true
	stableFor(t, settings.UpdateDaily)
	rel, err := LatestStable(context.Background())
	if err != nil || rel.Version != "0.1.4000" || w.latestHits.Load() == 0 {
		t.Fatalf("err %v, release %+v, latest asked %d", err, rel, w.latestHits.Load())
	}
}

// By default, What's new and the urgent check read GitHub's release list.
func TestGitHubNotesByDefault(t *testing.T) {
	w := newFallbackWorld(t, "0.1.4000")
	t.Setenv("MAGPIE_NOTES_FEED", "")
	oldNotesFeed := notesFeed
	notesFeed = ""
	t.Cleanup(func() { notesFeed = oldNotesFeed })

	// five pages of three releases, newest first: 0.1.4014 down to 0.1.4000
	v := 4014
	for p := 0; p < 5; p++ {
		var page []ghRelease
		for i := 0; i < 3; i++ {
			page = append(page, ghRelease{
				Tag:  fmt.Sprintf("v0.1.%d", v),
				Body: fmt.Sprintf("en %d\n\n<!-- lang:zh -->\nzh %d", v, v),
				Page: fmt.Sprintf("https://github.com/x/releases/tag/v0.1.%d", v),
			})
			v--
		}
		page = append(page, make([]ghRelease, 97)...) // a full page: a hundred
		w.notes = append(w.notes, page)
	}
	notes, err := NotesBetween(context.Background(), "0.1.4005", "0.1.4009", "zh")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, n := range notes {
		got = append(got, n.Version+"="+n.Notes)
	}
	if want := "0.1.4009=zh 4009 0.1.4008=zh 4008 0.1.4007=zh 4007 0.1.4006=zh 4006"; strings.Join(got, " ") != want {
		t.Fatalf("notes %v", got)
	}
	if w.listHits.Load() != 4 {
		t.Fatalf("pages asked %d, want 4 (it stops at after)", w.listHits.Load())
	}
	back, err := NotesBack(context.Background(), "0.1.4010", 2, "en")
	if err != nil || len(back) != 3 || back[0].Version != "0.1.4010" || back[2].Notes != "en 4008" {
		t.Fatalf("err %v, back %+v", err, back)
	}

	// past notesPages the list is cut, not read to its end
	old := notesPages
	notesPages = 2
	t.Cleanup(func() { notesPages = old })
	w.listHits.Store(0)
	if notes, err := NotesBetween(context.Background(), "0.1.3000", "0.1.4014", "en"); err != nil || len(notes) != 6 || w.listHits.Load() != 2 {
		t.Fatalf("err %v, %d notes, %d pages", err, len(notes), w.listHits.Load())
	}
	// a list GitHub refuses is an error
	w.limited = true
	if _, err := NotesBetween(context.Background(), "0.1.4002", "0.1.4009", "en"); err == nil {
		t.Fatal("a refused list read as no notes")
	}
}

// A configured custom notes feed is used in place of GitHub's release
// list, with no first-party notes service behind it.
func TestCustomNotesFeed(t *testing.T) {
	t.Setenv("MAGPIE_NOTES_FEED", "")

	for _, code := range []int{http.StatusOK, http.StatusNotFound} {
		var feedHits atomic.Int32
		feed := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			feedHits.Add(1)
			rw.WriteHeader(code)
			rw.Write([]byte(`{"releases":[{"version":"0.1.4003","notes":"custom 4003"}]}`))
		}))
		t.Setenv("MAGPIE_NOTES_FEED", feed.URL+"/api/notes")
		notes, err := NotesBetween(context.Background(), "0.1.4001", "0.1.4003", "en")
		feed.Close()
		if code == http.StatusOK {
			if err != nil || len(notes) != 1 || notes[0].Notes != "custom 4003" {
				t.Fatalf("custom feed up: err %v, notes %+v", err, notes)
			}
		} else if err == nil {
			t.Fatalf("custom feed down: err %v, notes %+v", err, notes)
		}
		if feedHits.Load() != 1 {
			t.Fatalf("custom feed asked %d times, want 1", feedHits.Load())
		}
	}
}
