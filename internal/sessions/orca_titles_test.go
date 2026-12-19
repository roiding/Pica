package sessions

import (
	"database/sql"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

const orcaSchema = `CREATE TABLE agent_session_records (
  session_id TEXT PRIMARY KEY,
  record_json TEXT NOT NULL,
  adopted_native_id TEXT GENERATED ALWAYS AS (
    CASE WHEN json_valid(record_json) THEN COALESCE(
      json_extract(record_json,'$.providerHandleChain[#-1].handle.nativeId'),
      json_extract(record_json,'$.providerHandleChain[#-1].handle.sessionId'),
      json_extract(record_json,'$.providerHandleChain[#-1].handle.threadId')) END
  ) VIRTUAL
);
CREATE INDEX agent_session_records_adopted_native ON agent_session_records(adopted_native_id);
CREATE TABLE agent_session_store_meta (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE journal_items (session_id TEXT NOT NULL, sequence INTEGER NOT NULL, body TEXT NOT NULL)`

type orcaChat struct {
	id     string
	record string
}

func orcaChatOf(t *testing.T, id, agent, native, name, source string, updated int64) orcaChat {
	t.Helper()
	transport := "claude-sdk"
	if agent == "codex" {
		transport = "codex-app-server"
	}
	return orcaChatWith(t, id, agent, map[string]any{"transport": transport, "agent": agent, "nativeId": native}, name, source, updated)
}

func orcaChatWith(t *testing.T, id, agent string, handle map[string]any, name, source string, updated int64) orcaChat {
	t.Helper()
	rec := map[string]any{
		"schemaVersion":       2,
		"sessionId":           id,
		"provider":            agent,
		"providerHandleChain": []any{map[string]any{"linkId": agent + "-2-" + id, "handle": handle, "origin": "created"}},
		"conversationName":    name,
		"createdAt":           updated - 1000,
		"updatedAt":           updated,
	}
	if source != "" {
		rec["conversationNameSource"] = source
	}
	b, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	return orcaChat{id: id, record: string(b)}
}

func newOrcaStore(t *testing.T, path string, chats []orcaChat) *sql.DB {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	for _, q := range []string{"PRAGMA journal_mode=WAL", "PRAGMA wal_autocheckpoint=0", orcaSchema} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, c := range chats {
		if _, err := db.Exec(`INSERT INTO agent_session_records (session_id, record_json) VALUES (?, ?)`, c.id, c.record); err != nil {
			t.Fatalf("%s: %v", c.id, err)
		}
	}
	return db
}

func freshOrcaTitles(t *testing.T) {
	t.Helper()
	forget := func() {
		orcaTitles.Lock()
		orcaTitles.names, orcaTitles.stamp, orcaTitles.path, orcaTitles.mask, orcaTitles.asked, orcaTitles.scans = nil, "", "", 0, 0, 0
		orcaTitles.Unlock()
	}
	held := orcaTitlesHeld
	orcaTitlesHeld = 0
	t.Cleanup(func() {
		orcaTitlesHeld = held
		forget()
	})
	forget()
}

func orcaNamesAt(path string, keys []string) map[string]string {
	out := map[string]string{}
	names := orcaTitlesAt(path, keys, orcaClaude|orcaCodex)
	for k, n := range names {
		if n.name != "" {
			out[k] = n.name
		}
	}
	return out
}

func orcaStoreHere(t *testing.T, chats []orcaChat) (string, *sql.DB) {
	t.Helper()
	path := OrcaTitleDBPath()
	if path == "" {
		t.Fatal("no Orca title database path")
	}
	return path, newOrcaStore(t, path, chats)
}

func renameOrcaChat(t *testing.T, db *sql.DB, c orcaChat) {
	t.Helper()
	if _, err := db.Exec(`UPDATE agent_session_records SET record_json = ? WHERE session_id = ?`, c.record, c.id); err != nil {
		t.Fatal(err)
	}
}

func TestOrcaTitlesNameItsChats(t *testing.T) {
	freshOrcaTitles(t)
	path := filepath.Join(t.TempDir(), "orca", "agent-session-domain.db")
	db := newOrcaStore(t, path, []orcaChat{
		orcaChatOf(t, "a1000000-0000-0000-0000-000000000001", "claude", "11111111-2222-3333-4444-555555555555", "飞书 CLI 会议日历与员工邀请", "", 200),
		orcaChatOf(t, "a1000000-0000-0000-0000-000000000002", "codex", "01a0bdc9-b5fd-7e63-9658-68bc8dce5ecd", "Codex 的名字", "", 200),
		orcaChatOf(t, "a1000000-0000-0000-0000-000000000003", "claude", "dup-0001", "自动起的名字", "", 300),
		orcaChatOf(t, "a1000000-0000-0000-0000-000000000004", "claude", "dup-0001", "用户改的名字", "user", 100),
		orcaChatOf(t, "a1000000-0000-0000-0000-000000000005", "claude", "dup-0002", "旧名字", "", 100),
		orcaChatOf(t, "a1000000-0000-0000-0000-000000000006", "claude", "dup-0002", "新名字", "", 400),
		orcaChatOf(t, "a1000000-0000-0000-0000-000000000007", "claude", "blank-0001", "   ", "", 200),
		orcaChatOf(t, "a1000000-0000-0000-0000-000000000008", "opencode", "other-0001", "别的代理的名字", "", 200),
		{id: "a1000000-0000-0000-0000-000000000009", record: `{"sessionId":"a1`},
		orcaChatWith(t, "a1000000-0000-0000-0000-000000000010", "claude", map[string]any{"provider": "claude", "sessionId": "legacy-0001"}, "旧版本的名字", "", 200),
		orcaChatOf(t, "a1000000-0000-0000-0000-000000000011", "claude", "forgotten-0001", "忘掉的聊天", "", 200),
	})
	if _, err := db.Exec(`INSERT INTO agent_session_store_meta (key, value) VALUES ('journal.forgotten-chat:a1000000-0000-0000-0000-000000000011', '1')`); err != nil {
		t.Fatal(err)
	}
	keys := []string{
		"claude:11111111-2222-3333-4444-555555555555",
		"codex:01a0bdc9-b5fd-7e63-9658-68bc8dce5ecd",
		"claude:dup-0001", "claude:dup-0002", "claude:blank-0001",
		"claude:other-0001", "codex:other-0001", "claude:unknown-0001",
		"claude:legacy-0001", "claude:forgotten-0001",
	}
	got := orcaTitlesAt(path, keys, orcaClaude|orcaCodex)
	want := map[string]orcaName{
		"claude:11111111-2222-3333-4444-555555555555": {name: "飞书 CLI 会议日历与员工邀请"},
		"codex:01a0bdc9-b5fd-7e63-9658-68bc8dce5ecd":  {name: "Codex 的名字"},
		"claude:dup-0001":    {name: "用户改的名字", user: true},
		"claude:dup-0002":    {name: "新名字"},
		"claude:legacy-0001": {name: "旧版本的名字"},
	}
	if !maps.Equal(got, want) {
		t.Fatalf("names %v, want %v", got, want)
	}
}

func TestOrcaNameOver(t *testing.T) {
	for _, c := range []struct {
		n            orcaName
		custom, want string
	}{
		{orcaName{name: "Orca 用户起的", user: true}, "CLI 里用户起的", "Orca 用户起的"},
		{orcaName{name: "Orca 自动起的"}, "CLI 里用户起的", "CLI 里用户起的"},
		{orcaName{name: "Orca 自动起的"}, "", "Orca 自动起的"},
		{orcaName{}, "CLI 里用户起的", "CLI 里用户起的"},
		{orcaName{}, "", ""},
	} {
		if got := c.n.over(c.custom); got != c.want {
			t.Errorf("%+v over %q = %q, want %q", c.n, c.custom, got, c.want)
		}
	}
}

func TestOrcaTitlesReadARunningStore(t *testing.T) {
	freshOrcaTitles(t)
	path := filepath.Join(t.TempDir(), "orca", "agent-session-domain.db")
	const key = "claude:11111111-2222-3333-4444-555555555555"
	chat := func(name string, updated int64) orcaChat {
		return orcaChatOf(t, "a1000000-0000-0000-0000-000000000001", "claude", "11111111-2222-3333-4444-555555555555", name, "", updated)
	}
	db := newOrcaStore(t, path, []orcaChat{chat("日志里的名字", 200)})
	if fi, err := os.Stat(path + "-wal"); err != nil || fi.Size() == 0 {
		t.Fatalf("the chat should be in the log, as a running Orca has it: %v", err)
	}
	if got := orcaNamesAt(path, []string{key})[key]; got != "日志里的名字" {
		t.Fatalf("the name in the log: %q", got)
	}
	orcaTitles.Lock()
	scans, gen := orcaTitles.scans, orcaTitles.gen
	orcaTitles.Unlock()
	for range 3 {
		orcaNamesAt(path, []string{key})
	}
	if orcaTitles.scans != scans {
		t.Errorf("an unchanged store was read %d times, want %d", orcaTitles.scans, scans)
	}
	if _, err := db.Exec(`INSERT INTO journal_items VALUES ('a1', 1, 'hello')`); err != nil {
		t.Fatal(err)
	}
	orcaNamesAt(path, []string{key})
	renameOrcaChat(t, db, chat("改过的名字", 300))
	if got := orcaNamesAt(path, []string{key})[key]; got != "改过的名字" {
		t.Errorf("a rename in Orca: %q", got)
	}
	if orcaTitles.gen == gen {
		t.Error("a rename did not move the Orca names' generation")
	}
}

func TestOrcaTitlesWithoutAStore(t *testing.T) {
	freshOrcaTitles(t)
	path := filepath.Join(t.TempDir(), "orca", "agent-session-domain.db")
	const key = "claude:11111111-2222-3333-4444-555555555555"
	if got := orcaNamesAt(path, []string{key}); len(got) != 0 {
		t.Fatalf("an absent store named %v", got)
	}
	db := newOrcaStore(t, path, []orcaChat{orcaChatOf(t, "a1", "claude", "11111111-2222-3333-4444-555555555555", "日志里的名字", "", 200)})
	if got := orcaNamesAt(path, []string{key})[key]; got != "日志里的名字" {
		t.Fatalf("the store's name: %q", got)
	}
	db.Close()
	if err := os.WriteFile(path, []byte("not a database"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := orcaNamesAt(path, []string{key})[key]; got != "日志里的名字" {
		t.Errorf("an unreadable store lost its last good name: %q", got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got := orcaNamesAt(path, []string{key}); len(got) != 0 {
		t.Errorf("a store gone kept its name: %v", got)
	}
}

func TestOrcaTitleName(t *testing.T) {
	long := strings.Repeat("字", 300)
	emoji := strings.Repeat("😀", 120)
	for _, c := range []struct{ in, want string }{
		{"名字", "名字"},
		{"  名字  ", "名字"},
		{"名字\n\t中间的空白", "名字 中间的空白"},
		{"名字\x00中间", "名字 中间"},
		{"名字\u200B中间", "名字 中间"},
		{"名字\u200C中间", "名字\u200C中间"},
		{"   ", ""},
		{"\u200C\u200D", ""},
		{long, strings.Repeat("字", 200)},
		{emoji, strings.Repeat("😀", 100)},
	} {
		if got := orcaTitleName(c.in); got != c.want {
			t.Errorf("orcaTitleName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestOrcaTitleStoreAndGatewayProjection(t *testing.T) {
	freshOrcaTitles(t)
	path, _ := orcaStoreHere(t, []orcaChat{
		orcaChatOf(t, "a1", "claude", "99999999-2222-3333-4444-555555555555", "没有会话文件的 Claude 聊天", "", 200),
		orcaChatOf(t, "a2", "codex", "88888888-2222-3333-4444-555555555555", "没有会话文件的 Codex 聊天", "", 200),
	})
	if got := orcaNamesAt(path, []string{"claude:99999999-2222-3333-4444-555555555555"})["claude:99999999-2222-3333-4444-555555555555"]; got != "没有会话文件的 Claude 聊天" {
		t.Errorf("Orca's store name = %q", got)
	}
	external := []ExternalSession{
		{Agent: "claude", ID: "99999999-2222-3333-4444-555555555555", Title: "Claude 的第一句话", Last: time.Unix(3, 0)},
		{Agent: "codex", ID: "88888888-2222-3333-4444-555555555555", Title: "Codex 的第一句话", Last: time.Unix(2, 0)},
		{Agent: "pi", ID: "77777777-2222-3333-4444-555555555555", Title: "Pi 的第一句话", Last: time.Unix(1, 0)},
	}
	want := map[string]string{
		"claude:99999999-2222-3333-4444-555555555555": "Claude 的第一句话",
		"codex:88888888-2222-3333-4444-555555555555":  "Codex 的第一句话",
		"pi:77777777-2222-3333-4444-555555555555":     "Pi 的第一句话",
	}
	for _, s := range MergeExternal(nil, external) {
		if got := want[s.Agent+":"+s.ID]; got != "" && s.Title != got {
			t.Errorf("MergeExternal: %s titled %q, want %q", s.Agent, s.Title, got)
		}
	}
	for _, s := range MergeExternalStats(Stats{}, nil, external).AllSessions() {
		if got := want[s.Agent+":"+s.ID]; got != "" && s.Title != got {
			t.Errorf("MergeExternalStats: %s titled %q, want %q", s.Agent, s.Title, got)
		}
	}
	if got := Titles([]string{"claude:99999999-2222-3333-4444-555555555555"}); len(got) != 0 {
		t.Errorf("native reads are off, but Titles projected Orca's name: %v", got)
	}
}
