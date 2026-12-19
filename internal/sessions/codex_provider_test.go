package sessions

import (
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/filelock"
	"github.com/yetone/magpie/internal/settings"
)

// codexState makes a Codex state database with a thread's row, as Codex
// 0.159's state_5.sqlite has it (the columns that matter).
func codexStateDB(t *testing.T, home, id, provider string) string {
	t.Helper()
	p := filepath.Join(home, "state_5.sqlite")
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE threads (id TEXT PRIMARY KEY, rollout_path TEXT NOT NULL, model_provider TEXT NOT NULL, title TEXT NOT NULL, archived INTEGER NOT NULL DEFAULT 0);
		CREATE INDEX idx_threads_provider ON threads(model_provider);
		INSERT INTO threads VALUES (?, 'x', ?, 'the title', 1), ('other', 'y', ?, 'another', 0)`, id, provider, provider); err != nil {
		t.Fatal(err)
	}
	return p
}

func threadProvider(t *testing.T, db, id string) (provider, title string, archived int) {
	t.Helper()
	d, err := sql.Open("sqlite", db)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.QueryRow(`SELECT model_provider, title, archived FROM threads WHERE id = ?`, id).Scan(&provider, &title, &archived); err != nil {
		t.Fatal(err)
	}
	return
}

// Codex's provider is its profile's when config.toml chooses one.
func TestCodexProviderIn(t *testing.T) {
	d := t.TempDir()
	if p := CodexProviderIn(d); p != "openai" {
		t.Fatalf("no config: %q", p)
	}
	os.WriteFile(filepath.Join(d, "config.toml"), []byte("model_provider = \"custom\"\nprofile = \"m\"\n[profiles.m]\nmodel_provider = \"magpie\"\n"), 0o644)
	if p := CodexProviderIn(d); p != "magpie" {
		t.Fatalf("profile: %q", p)
	}
}

// holdThread holds a thread's writer lock in a Codex home as a Codex that
// has the thread open does (the app-server after thread/resume, a resumed
// TUI): thread-writer-locks/<id>.lock, locked on a descriptor of its own.
// It gives the lock file's path and the Codex letting go, which leaves
// the file, as a Codex that ended leaves it.
func holdThread(t *testing.T, home, id string) (path string, letGo func()) {
	t.Helper()
	locks := filepath.Join(home, "thread-writer-locks")
	if err := os.MkdirAll(locks, 0o755); err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(locks, id+".lock")
	lf, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := filelock.TryLock(lf); !got || err != nil {
		lf.Close()
		t.Fatalf("lock: %v %v", got, err)
	}
	var once sync.Once
	letGo = func() { once.Do(func() { filelock.Unlock(lf); lf.Close() }) }
	t.Cleanup(letGo)
	return path, letGo
}

// providerTrash is what magpie's trash keeps of Codex provider moves.
func providerTrash(t *testing.T) []string {
	t.Helper()
	kept, _ := filepath.Glob(filepath.Join(settings.Dir(), "trash", "codex-provider", "*"))
	return kept
}
