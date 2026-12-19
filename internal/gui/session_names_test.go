package gui

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/sessions"
)

// Pica removed client history reads. The Routing page's session-titles
// endpoint stays available for compatibility, but it must not name
// sessions from Claude Code transcripts, Codex rollouts or indexes, or
// Orca's store.
func TestSessionTitlesReadNoNativeHistory(t *testing.T) {
	sandboxHome(t)
	claude := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	codex := t.TempDir()
	t.Setenv("CODEX_HOME", codex)
	t.Cleanup(sessions.Reset)
	sessions.Reset()

	const claudeID = "578bd3d1-834b-43fb-b40c-ed9d17ad7731"
	claudeDir := filepath.Join(claude, "projects", "-work-app")
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	claudeLines := []string{
		`{"parentUuid":null,"isSidechain":false,"type":"user","message":{"role":"user","content":"把路由页的会话名显示出来"},"uuid":"u1","timestamp":"2026-10-08T10:00:01.000Z","cwd":"/work/app","sessionId":"` + claudeID + `"}`,
		`{"type":"ai-title","aiTitle":"路由会话名","sessionId":"` + claudeID + `"}`,
	}
	if err := os.WriteFile(filepath.Join(claudeDir, claudeID+".jsonl"), []byte(strings.Join(claudeLines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	const codexID = "019b0001-aaaa-7bbb-8ccc-000000000001"
	codexDay := filepath.Join(codex, "sessions", "2026", "11", "04")
	if err := os.MkdirAll(codexDay, 0o700); err != nil {
		t.Fatal(err)
	}
	rollout := []string{
		`{"timestamp":"2026-11-04T10:00:00.000Z","type":"session_meta","payload":{"id":"` + codexID + `","timestamp":"2026-11-04T10:00:00.000Z","cwd":"/work/app","originator":"codex_cli_rs","cli_version":"0.99.0","source":"cli","model_provider":"openai"}}`,
		`{"timestamp":"2026-11-04T10:00:01.000Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"把路由页的会话名显示出来"}]}}`,
	}
	if err := os.WriteFile(filepath.Join(codexDay, "rollout-2026-11-04T10-00-00-"+codexID+".jsonl"), []byte(strings.Join(rollout, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codex, "session_index.jsonl"), []byte(`{"id":"`+codexID+`","thread_name":"路由会话名","updated_at":"2026-11-04T10:01:00Z"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	path := sessions.OrcaTitleDBPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE agent_session_records (
			session_id TEXT PRIMARY KEY,
			record_json TEXT NOT NULL,
			adopted_native_id TEXT GENERATED ALWAYS AS (
				CASE WHEN json_valid(record_json) THEN COALESCE(
					json_extract(record_json,'$.providerHandleChain[#-1].handle.nativeId'),
					json_extract(record_json,'$.providerHandleChain[#-1].handle.sessionId'),
					json_extract(record_json,'$.providerHandleChain[#-1].handle.threadId')) END
			) VIRTUAL
		)`,
		`INSERT INTO agent_session_records (session_id, record_json) VALUES ('orca-1', '{"provider":"codex","providerHandleChain":[{"handle":{"transport":"codex-app-server","agent":"codex","nativeId":"` + codexID + `"}}],"conversationName":"Orca 起的名字","updatedAt":200}')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}

	mux := http.NewServeMux()
	traceRoutes(mux)
	ask := func(body string, out any) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/gateway/session-titles", strings.NewReader(body)))
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}

	var others struct {
		Titles map[string]string `json:"titles"`
	}
	ask(`{"ids":[],"routeIds":[],"sessions":["claude:`+claudeID+`","claude:00000000-0000-0000-0000-000000000000","pi:`+claudeID+`"]}`, &others)
	if len(others.Titles) != 0 {
		t.Fatalf("titles = %v, want none without native history reads", others.Titles)
	}

	var legacy map[string]string
	ask(`{"ids":["`+codexID+`"]}`, &legacy)
	if len(legacy) != 0 {
		t.Fatalf("name-only API = %v, want none without native history reads", legacy)
	}

	var grouped struct {
		Names map[string]string `json:"names"`
	}
	ask(`{"ids":["`+codexID+`"],"groups":true,"routeIds":[]}`, &grouped)
	if len(grouped.Names) != 0 {
		t.Fatalf("grouped API = %v, want none without native history reads", grouped.Names)
	}
}
