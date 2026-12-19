package sessions

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

const (
	// grokSub is the subagent the fixture's main session ran: a session of
	// its own, in a folder of its own, which grokFiles folds into its
	// parent's. grokFork is a fork of the same session, a session of its own.
	grokSub = "0190aaaa-0000-7000-8000-00000000000b"
	// grokWord names each session's text in the index, so a search for it
	// tells whose text is still there.
	grokWordMain = "narwhal"
	grokWordSub  = "pangolin"
	grokWordFork = "axolotl"
)

// grokSearchMake makes Grok Build's search index at path, with the schema a
// real one has (session_search.sqlite, session_search_schema_version 4):
// session_docs, a row a session, over session_docs_fts, an FTS5 index of it
// that the table's own triggers keep in step. Each doc's text carries its
// own word, so a search can tell whose text is still in the index.
func grokSearchMake(t *testing.T, path string, docs [][2]string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", sqliteURL(path, "_pragma=journal_mode(WAL)"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`CREATE TABLE session_docs (
			session_id TEXT PRIMARY KEY,
			cwd TEXT NOT NULL,
			updated_at INTEGER NOT NULL,
			title TEXT NOT NULL,
			content TEXT NOT NULL,
			content_hash TEXT NOT NULL
		, last_indexed_offset INTEGER NOT NULL DEFAULT 0)`,
		`CREATE VIRTUAL TABLE session_docs_fts USING fts5(
			title,
			content,
			content='session_docs',
			content_rowid='rowid'
		)`,
		`CREATE TRIGGER session_docs_ai AFTER INSERT ON session_docs BEGIN
			INSERT INTO session_docs_fts(rowid, title, content)
			VALUES (new.rowid, new.title, new.content);
		END`,
		`CREATE TRIGGER session_docs_ad AFTER DELETE ON session_docs BEGIN
			INSERT INTO session_docs_fts(session_docs_fts, rowid, title, content)
			VALUES ('delete', old.rowid, old.title, old.content);
		END`,
		`INSERT INTO meta (key, value) VALUES ('session_search_schema_version', '4'), ('last_bootstrap_at', '1795097116')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, d := range docs {
		if _, err := db.Exec(`INSERT INTO session_docs (session_id, cwd, updated_at, title, content, content_hash)
			VALUES (?, '/work', 1793938408, 'a talk', ?, 'hash')`, d[0], "we talked of the "+d[1]); err != nil {
			t.Fatal(err)
		}
	}
}

// grokSearchCount is what the index at path holds of a session: its rows in
// session_docs, and how many rows its own FTS index finds for word.
func grokSearchCount(t *testing.T, path, id, word string) (rows, found int) {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteURL(path, "mode=ro&_pragma=busy_timeout(2000)"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.QueryRow(`SELECT count(*) FROM session_docs WHERE session_id = ?`, id).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM session_docs_fts WHERE session_docs_fts MATCH ?`, word).Scan(&found); err != nil {
		t.Fatal(err)
	}
	return rows, found
}

// grokSearchRowsDrop takes a session's row out of the index, its FTS entry
// with it, and does nothing at all to a Grok Build that keeps no index.
func TestGrokSearchRowsDrop(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GROK_HOME", filepath.Join(home, ".grok"))
	if err := os.MkdirAll(filepath.Join(home, ".grok", "sessions"), 0o755); err != nil {
		t.Fatal(err)
	}

	// no index: a Grok Build that never searched deletes as before
	if _, err := grokSearchRowsDrop([]string{grokMain}); err != nil {
		t.Fatalf("no index: %v", err)
	}

	index := grokSearchDB()
	grokSearchMake(t, index, [][2]string{{grokMain, grokWordMain}, {grokFork, grokWordFork}})
	if _, err := grokSearchRowsDrop([]string{grokMain}); err != nil {
		t.Fatal(err)
	}
	if rows, found := grokSearchCount(t, index, grokMain, grokWordMain); rows != 0 || found != 0 {
		t.Fatalf("after the drop: %d rows of it, %d found", rows, found)
	}
	if rows, found := grokSearchCount(t, index, grokFork, grokWordFork); rows != 1 || found != 1 {
		t.Fatalf("the other session: %d rows, %d found", rows, found)
	}
	// nothing of it left to take out is not an error
	if _, err := grokSearchRowsDrop([]string{grokMain}); err != nil {
		t.Fatalf("already gone: %v", err)
	}

	// a database without Grok Build's tables is left alone
	bare := filepath.Join(home, "bare.sqlite")
	db, err := sql.Open("sqlite", bare)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err := os.Rename(bare, index); err != nil {
		t.Fatal(err)
	}
	if _, err := grokSearchRowsDrop([]string{grokMain}); err != nil {
		t.Fatalf("no tables: %v", err)
	}
}

// A session's index rows come back whole with it: every column, the offset
// Grok Build keeps too, and a row Grok Build wrote again meanwhile is not
// written over.
func TestGrokSearchRowsComeBackWhole(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GROK_HOME", filepath.Join(home, ".grok"))
	index := grokSearchDB()
	grokSearchMake(t, index, [][2]string{{grokMain, grokWordMain}, {grokFork, grokWordFork}})
	db, err := sql.Open("sqlite", sqliteURL(index, "_pragma=busy_timeout(2000)"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE session_docs SET last_indexed_offset = 4242, content_hash = 'h1' WHERE session_id = ?`, grokMain); err != nil {
		t.Fatal(err)
	}
	rows, err := grokSearchRowsDrop([]string{grokMain})
	if err != nil || len(rows) != 1 {
		t.Fatalf("dropped %v, %v", rows, err)
	}
	dir := t.TempDir()
	if err := grokSearchKeep(dir, rows); err != nil {
		t.Fatal(err)
	}
	if err := grokSearchPut(grokSearchKept(dir)); err != nil {
		t.Fatal(err)
	}
	var off int
	var hash string
	if err := db.QueryRow(`SELECT last_indexed_offset, content_hash FROM session_docs WHERE session_id = ?`, grokMain).Scan(&off, &hash); err != nil || off != 4242 || hash != "h1" {
		t.Fatalf("row back as %d %q, %v", off, hash, err)
	}
	if r, f := grokSearchCount(t, index, grokMain, grokWordMain); r != 1 || f != 1 {
		t.Fatalf("%d rows, %d found", r, f)
	}
	// Grok Build indexed it again first: its row stays
	if _, err := db.Exec(`UPDATE session_docs SET content_hash = 'newer' WHERE session_id = ?`, grokMain); err != nil {
		t.Fatal(err)
	}
	if err := grokSearchPut(grokSearchKept(dir)); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT content_hash FROM session_docs WHERE session_id = ?`, grokMain).Scan(&hash); err != nil || hash != "newer" {
		t.Fatalf("restore wrote over %q, %v", hash, err)
	}
}
