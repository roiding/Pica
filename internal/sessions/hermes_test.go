package sessions

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

const hermesSchema = `
CREATE TABLE sessions (
 id TEXT PRIMARY KEY, title TEXT, cwd TEXT, model TEXT,
 started_at REAL, ended_at REAL, last_activity_at REAL,
 input_tokens INTEGER, output_tokens INTEGER, cache_read_tokens INTEGER,
 cache_write_tokens INTEGER, reasoning_tokens INTEGER, api_call_count INTEGER
);
CREATE TABLE messages (
 id INTEGER PRIMARY KEY, session_id TEXT, role TEXT, content TEXT,
 tool_calls TEXT, timestamp REAL
);
CREATE TABLE session_model_usage (
 session_id TEXT, model TEXT, billing_provider TEXT,
 input_tokens INTEGER, output_tokens INTEGER, cache_read_tokens INTEGER,
 cache_write_tokens INTEGER, reasoning_tokens INTEGER, api_call_count INTEGER,
 last_seen REAL
);`

func hermesFixture(t *testing.T, root, profile, sid string, withUsage bool) string {
	t.Helper()
	dir := root
	if profile != "" {
		dir = filepath.Join(root, "profiles", profile)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "state.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(hermesSchema); err != nil {
		db.Close()
		t.Fatal(err)
	}
	base := time.Date(2026, 9, 28, 10, 0, 0, 0, time.UTC).Unix()
	_, err = db.Exec(`INSERT INTO sessions VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sid, "A Hermes task", "/work/hermes", "fallback-model", float64(base), nil, float64(base+12), 90, 30, 40, 10, 5, 2)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO messages VALUES
	 (1, ?, 'user', ?, '[]', ?),
	 (2, ?, 'assistant', ?, ?, ?),
	 (3, ?, 'tool', ?, '[]', ?),
	 (4, ?, 'assistant', ?, '[]', ?)`,
		sid, "\x00json:"+`[{"type":"text","text":"Please inspect this"}]`, float64(base+1),
		sid, `[{"type":"text","text":"I will inspect it"}]`, `[{"function":{"name":"read_file","arguments":{"path":"a.txt"}}}]`, float64(base+4),
		sid, `[{"type":"text","text":"file contents"}]`, float64(base+7),
		sid, `[{"type":"text","text":"Done"}]`, float64(base+12))
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	if withUsage {
		_, err = db.Exec(`INSERT INTO session_model_usage VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, sid, "actual-model", "router", 100, 50, 25, 15, 8, 3, float64(base+12))
		if err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}
