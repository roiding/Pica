package sessions

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

// Hermes store fingerprints decide whether a parse can be reused. An
// unreadable store has no fingerprints, so no parse is kept.
func TestHermesUnreadFingerprintsParseAgain(t *testing.T) {
	setup(t)
	root := filepath.Join(t.TempDir(), "hermes")
	path := hermesFixture(t, root, "", "s", true)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	h := newHermesDB(db)
	h.revision = hermesRevision(path)
	if p := hermesPrintsFor(path, h); p["s"] == "" {
		t.Fatalf("fingerprints of a readable store: %v", p)
	}
	db.Close()
	h.revision = "moved"
	if p := hermesPrintsFor(path, h); p != nil {
		t.Fatalf("a closed store's fingerprints read as %v", p)
	}
	// the same size and time as what was parsed: only the fingerprint can
	// tell it changed, and it is unknown
	f := file{agent: "hermes", path: path + "#s", more: &fileMore{hermes: h}, mod: modOf(time.Unix(1790000000, 0))}
	s := state{Mod: f.mod.UnixNano()}
	cache = map[string]*state{f.path: &s}
	t.Cleanup(func() { cache = nil })
	parsed := 0
	parseHook = func() { parsed++ }
	t.Cleanup(func() { parseHook = nil })
	mu.Lock()
	refresh([]file{f}, nil)
	mu.Unlock()
	if parsed != 1 {
		t.Fatalf("an unknown fingerprint reused a parse (%d parsed)", parsed)
	}
}
