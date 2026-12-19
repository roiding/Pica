package gateway

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/steady"
)

const slotVideo = "video"

// What magpie picks by itself for a slot Settings leaves on Automatic —
// Image generation (AutoDrawer) and Video generation (AutoVideomaker) — is
// held to the provider it first picked, in auto-picks.json, while that
// provider can still serve it. A provider added later never takes a slot
// over. A default fills only a slot nothing serves: the held provider
// removed, turned off or left with no model for it, or nothing held yet.
// Settings shows the pick as Automatic · <model>; picking a model there is
// the user's own choice, which no hold touches.
// autoPicksFile is auto-picks.json: each slot's held provider, and whether
// the ledger was read for the picks made before holds were kept (Seeded).
// Nothing is held until it is: until then each pick is made as before.
type autoPicksFile struct {
	Drawer string `json:"drawer,omitempty"`
	Video  string `json:"video,omitempty"`
	Seeded bool   `json:"seeded,omitempty"`
}

func (f *autoPicksFile) slot(s string) *string {
	switch s {
	case "drawer":
		return &f.Drawer
	case "video":
		return &f.Video
	}
	return nil
}

func autoPicksPath() string {
	return filepath.Join(filepath.Dir(provider.Path()), "auto-picks.json")
}

// heldPicks is auto-picks.json as last read, read again when the file
// changed: by another magpie, or a test's new HOME.
var heldPicks struct {
	sync.Mutex
	from string
	mod  time.Time
	f    autoPicksFile
}

// readAutoPicks is the file's picks. Called with heldPicks held. A file
// that can't be read or parsed holds nothing (a pick is made as before)
// and is not written over by a hold: what it held is unknown.
func readAutoPicks() (autoPicksFile, bool) {
	path := autoPicksPath()
	fi, err := os.Stat(path)
	if err != nil {
		heldPicks.from, heldPicks.mod, heldPicks.f = path, time.Time{}, autoPicksFile{}
		return autoPicksFile{}, os.IsNotExist(err)
	}
	if path == heldPicks.from && fi.ModTime().Equal(heldPicks.mod) {
		return heldPicks.f, true
	}
	b, err := os.ReadFile(path)
	var f autoPicksFile
	if err != nil || json.Unmarshal(b, &f) != nil {
		return autoPicksFile{}, false
	}
	heldPicks.from, heldPicks.mod, heldPicks.f = path, fi.ModTime(), f
	return f, true
}

// writeAutoPicks writes f through a temp file, only for this user to read.
// Called with heldPicks held.
func writeAutoPicks(f autoPicksFile) {
	b, err := json.Marshal(f)
	if err != nil {
		return
	}
	path := autoPicksPath()
	if os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}
	target, err := edit.Target(path) // a symlink stays, its target written
	if err != nil {
		return
	}
	tmp := target + ".magpie-tmp"
	if os.WriteFile(tmp, b, 0o600) != nil {
		return
	}
	if steady.Rename(tmp, target) != nil {
		os.Remove(tmp)
		return
	}
	if fi, err := os.Stat(path); err == nil {
		heldPicks.from, heldPicks.mod, heldPicks.f = path, fi.ModTime(), f
	}
}

// heldPick is the provider slot is held to, "" for none: nothing held
// yet, or holds not begun (the ledger not read yet, seedAutoPicks).
func heldPick(slot string) string {
	heldPicks.Lock()
	defer heldPicks.Unlock()
	f, _ := readAutoPicks()
	if !f.Seeded {
		return ""
	}
	return *f.slot(slot)
}

// settlePick holds slot to pid, magpie's pick, when the slot holds none or
// the one it holds can't serve it any more (held, as heldPick said, and
// heldServes whether it still can). A pick of "" holds nothing.
func settlePick(slot, held string, heldServes bool, pid string) {
	if pid == "" || held != "" && heldServes || pid == held {
		return
	}
	heldPicks.Lock()
	defer heldPicks.Unlock()
	f, ok := readAutoPicks()
	if !ok || !f.Seeded || *f.slot(slot) != held {
		// unreadable, not begun, or another pick held it since
		return
	}
	*f.slot(slot) = pid
	writeAutoPicks(f)
}

// providerOfRef is the provider of a "<provider>/<model>" ref.
func providerOfRef(ref string) string {
	id, _, _ := strings.Cut(ref, "/")
	return id
}

// pickedSince is how far back the ledger is read for a pick made before
// holds were kept.
const pickedSince = 30 * 24 * time.Hour

// seedAutoPicks begins the holds once: video and image generation are
// held to the provider that serves them now, since usage rows do not name
// an Automatic pick for either.
func seedAutoPicks() {
	heldPicks.Lock()
	f, ok := readAutoPicks()
	heldPicks.Unlock()
	if !ok || f.Seeded {
		return
	}
	seed := autoPicksFile{
		Seeded: true,
		Drawer: providerOfRef(AutoDrawer()),
		Video:  providerOfRef(AutoVideomaker()),
	}
	heldPicks.Lock()
	defer heldPicks.Unlock()
	if f, ok := readAutoPicks(); ok && !f.Seeded {
		writeAutoPicks(seed)
	}
}

// KeepAutoPicksHeld begins the holds once the gateway serves.
func KeepAutoPicksHeld(context.Context) { seedAutoPicks() }

func init() { WhileServing = append(WhileServing, KeepAutoPicksHeld) }

// A held pick follows its provider to the id it has now (#8934): left on
// the old one it named a provider gone, and the slot went to whichever
// provider ranks first, the very takeover holds are for.
func init() { provider.OnRename(moveAutoPicks) }

func moveAutoPicks(from, to string) error {
	heldPicks.Lock()
	defer heldPicks.Unlock()
	f, ok := readAutoPicks()
	if !ok {
		return nil // unknown: not written over
	}
	moved := false
	for _, slot := range []string{"drawer", "video"} {
		if p := f.slot(slot); *p != "" {
			if n := provider.MovedRef(*p, from, to, true); n != *p {
				*p, moved = n, true
			}
		}
	}
	if moved {
		writeAutoPicks(f)
	}
	return nil
}
