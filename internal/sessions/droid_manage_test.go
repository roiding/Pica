package sessions

import (
	"os"
	"path/filepath"
	"time"
)

func ageTree(root string) {
	old := time.Now().Add(-24 * time.Hour)
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil {
			os.Chtimes(p, old, old)
		}
		return nil
	})
}

// zachzhao1984 on Discord: some agents' sessions can't be deleted on the
// Sessions page. Droid's are files of its own (a transcript and its
// .settings.json, a subagent's beside them; the session index Droid keeps
// is a cache it rebuilds from them), so one goes to the trash whole: its
// transcript, its settings, its subagent's two, and nothing of another
// session's. Restore puts them back.
