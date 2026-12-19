package sessions

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

const (
	ocMain  = "ses_1a2b3c4d5e6fAAAAAAAAAAAAAA"
	ocChild = "ses_1a2b3c4d5e6fBBBBBBBBBBBBBB"
	piFirst = "0199aaaa-1111-7222-8333-444455556666"
	piFork  = "0199bbbb-1111-7222-8333-444455556666"
)

// setupMore is setup with OpenCode's JSON files and Pi's sessions put
// where the two keep them.
func setupMore(t *testing.T) (data, pi string) {
	claude, _ := setup(t)
	dir := filepath.Dir(claude)
	data, pi = filepath.Join(dir, "data"), filepath.Join(dir, "pi")
	copyTree(t, "testdata/opencode", filepath.Join(data, "opencode"))
	copyTree(t, "testdata/pi", pi)
	return
}

func find(t *testing.T, ss []Session, agent, id string) Session {
	t.Helper()
	for _, s := range ss {
		if s.Agent == agent && s.ID == id {
			return s
		}
	}
	t.Fatalf("no %s session %s in %+v", agent, id, ss)
	return Session{}
}

func at(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

// ocMakeDB builds an OpenCode database from the JSON fixtures, as OpenCode's
// own migration does.
func ocMakeDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db := ocMakeEmpty(t, path, "")
	root := "testdata/opencode/storage"
	infos, _ := filepath.Glob(filepath.Join(root, "session", "*", "*.json"))
	for _, p := range infos {
		var i ocInfo
		b, _ := os.ReadFile(p)
		if err := json.Unmarshal(b, &i); err != nil {
			t.Fatal(err)
		}
		var parent any
		if i.ParentID != "" {
			parent = i.ParentID
		}
		if _, err := db.Exec("INSERT INTO session (id, project_id, parent_id, slug, directory, title, version, time_created, time_updated) VALUES (?, '0f3a', ?, 's', ?, ?, '1.1.53', ?, ?)",
			i.ID, parent, i.Directory, i.Title, i.Time.Created, i.Time.Created); err != nil {
			t.Fatal(err)
		}
		msgs, _ := filepath.Glob(filepath.Join(root, "message", i.ID, "*.json"))
		for _, mp := range msgs {
			b, _ := os.ReadFile(mp)
			var m ocMessage
			json.Unmarshal(b, &m)
			ocInsert(t, db, i.ID, m.ID, m.Time.Created, max(m.Time.Created, m.Time.Completed), string(b))
			parts, _ := filepath.Glob(filepath.Join(root, "part", m.ID, "*.json"))
			for _, pp := range parts {
				b, _ := os.ReadFile(pp)
				if _, err := db.Exec("INSERT INTO part VALUES (?, ?, ?, 0, 0, ?)", filepath.Base(pp), m.ID, i.ID, string(b)); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	return db
}

// ocMakeEmpty makes OpenCode's tables, the session's with more columns.
func ocMakeEmpty(t *testing.T, path, more string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if more != "" {
		more = ", " + more
	}
	for _, q := range []string{
		"PRAGMA journal_mode=WAL",
		"CREATE TABLE session (id text PRIMARY KEY, project_id text NOT NULL, parent_id text, slug text NOT NULL, directory text NOT NULL, title text NOT NULL, version text NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL, time_archived integer, tokens_input integer DEFAULT 0 NOT NULL" + more + ")",
		"CREATE TABLE message (id text PRIMARY KEY, session_id text NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL)",
		"CREATE TABLE part (id text PRIMARY KEY, message_id text NOT NULL, session_id text NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL)",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func ocInsert(t *testing.T, db *sql.DB, sid, mid string, created, updated int64, data string) {
	t.Helper()
	if _, err := db.Exec("INSERT INTO message VALUES (?, ?, ?, ?, ?)", mid, sid, created, updated, data); err != nil {
		t.Fatal(err)
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// ocMakeV2 makes OpenCode 2's tables beside the old ones, with the
// fixtures' sessions as its migration copies them over.
func ocMakeV2(t *testing.T, path string) *sql.DB {
	t.Helper()
	db := ocMakeEmpty(t, path, "")
	for _, q := range []string{
		"CREATE TABLE session_v2 (id text PRIMARY KEY, project_id text NOT NULL, workspace_id text, parent_id text, slug text NOT NULL, directory text NOT NULL, path text, title text, version text NOT NULL, cost real DEFAULT 0 NOT NULL, tokens_input integer DEFAULT 0 NOT NULL, tokens_output integer DEFAULT 0 NOT NULL, tokens_reasoning integer DEFAULT 0 NOT NULL, tokens_cache_read integer DEFAULT 0 NOT NULL, tokens_cache_write integer DEFAULT 0 NOT NULL, agent text, model text, time_created integer NOT NULL, time_updated integer NOT NULL, time_archived integer)",
		"CREATE TABLE session_message (id text PRIMARY KEY, session_id text NOT NULL, type text NOT NULL, seq integer NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL)",
		"CREATE TABLE kv (key text PRIMARY KEY, value text NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL)",
		`INSERT INTO kv VALUES ('migration.v1-v2', '{"phase":"completed"}', 0, 0)`,
		`INSERT INTO session_v2 (id, project_id, slug, directory, title, version, model, time_created, time_updated) VALUES
			('` + ocMain + `', 'global', 'brave-otter', '/work/oc', 'Flaky test hunt', '2.0.18', '{"id":"codex/gpt-6-luna","providerID":"magpie","variant":"default"}', 1790416800000, 1790416800000),
			('ses_1a2b3c4d5e6fCCCCCCCCCCCCCC', 'global', 'idle-crow', '/work/oc', NULL, '2.0.18', NULL, 1790413200000, 1790413200000)`,
		`INSERT INTO session_v2 (id, project_id, parent_id, slug, directory, title, version, time_created, time_updated) VALUES
			('` + ocChild + `', 'global', '` + ocMain + `', 'calm-heron', '/work/oc', NULL, '2.0.18', 1790416860000, 1790416860000)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for i, m := range []struct{ sid, id, typ, data string }{
		{ocMain, "msg_0001", "user", `{"text":"Why does  the login test\nflake?","time":{"created":1790416805000}}`},
		{ocMain, "msg_0001s", "synthetic", `{"text":"Called the Read tool with the following input","time":{"created":1790416805000}}`},
		{ocMain, "msg_0002", "assistant", `{"agent":"build","model":{"id":"gpt-6-astra","providerID":"openai","variant":"high"},"content":[{"type":"reasoning","text":"…"},{"type":"text","text":"Let me look."}],"cost":0.01,"tokens":{"input":1000,"output":100,"reasoning":20,"cache":{"read":5000,"write":0}},"time":{"created":1790416806000,"completed":1790416830000}}`},
		{ocMain, "msg_0003", "assistant", `{"agent":"build","model":{"id":"codex/gpt-6-luna","providerID":"magpie","variant":"default"},"content":[{"type":"text","text":"It races the clock."}],"cost":0,"tokens":{"input":300,"output":50,"reasoning":10,"cache":{"read":2000,"write":0}},"time":{"created":1790416890000,"completed":1790416980000}}`},
		{ocMain, "msg_0003i", "idle", `{"outcome":"succeeded","time":{"created":1790416980000}}`},
		{ocChild, "msg_0004", "assistant", `{"agent":"general","model":{"id":"claude-opus-5-5","providerID":"anthropic"},"content":[],"cost":0,"tokens":{"input":40,"output":60,"reasoning":0,"cache":{"read":700,"write":300}},"time":{"created":1790416860000,"completed":1790416890000}}`},
	} {
		var d struct {
			Time struct{ Created, Completed int64 }
		}
		json.Unmarshal([]byte(m.data), &d)
		if _, err := db.Exec("INSERT INTO session_message VALUES (?, ?, ?, ?, ?, ?, ?)", m.id, m.sid, m.typ, i, d.Time.Created, max(d.Time.Created, d.Time.Completed), m.data); err != nil {
			t.Fatal(err)
		}
	}
	return db
}
