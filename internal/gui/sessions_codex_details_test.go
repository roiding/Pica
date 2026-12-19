package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/usage"
)

func codexDetailsAPILine(t *testing.T, at time.Time, typ string, payload any) string {
	t.Helper()
	b, err := json.Marshal(struct {
		Timestamp string `json:"timestamp"`
		Type      string `json:"type"`
		Payload   any    `json:"payload"`
	}{at.Format(time.RFC3339Nano), typ, payload})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func writeCodexDetailsAPIRollout(t *testing.T, codex, id string, at time.Time, lines ...string) {
	t.Helper()
	path := filepath.Join(codex, "sessions", at.Format("2006/01/02"), "rollout-"+at.Format("2006-01-02T15-04-05")+"-"+id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLocalCodexSessionDetailsStayOutOfSessionAPIs(t *testing.T) {
	home := sandboxHome(t)
	codex := filepath.Join(home, ".codex")
	t.Setenv("CODEX_HOME", codex)
	// Sessions counts the last days up to the real today, so keep the
	// fixture near now rather than on a fixed date outside the window.
	now := holdUsageClock(t, time.Now().Truncate(time.Second))
	sessions.Reset()
	forgetStats()
	t.Cleanup(func() { sessions.Reset(); forgetStats() })

	// Pica no longer reads Codex's client history. Keep a realistic rollout
	// on disk as an adversarial fixture: its title, nickname, parent chain
	// and usage must not appear in the Session APIs.
	mainMeta := codexDetailsAPILine(t, now.Add(-time.Minute), "session_meta", map[string]any{
		"id": "main-a", "session_id": "shared", "source": "cli",
	})
	spawn := codexDetailsAPILine(t, now, "response_item", struct {
		Type      string `json:"type"`
		Name      string `json:"name"`
		CallID    string `json:"call_id"`
		Arguments string `json:"arguments"`
	}{"function_call", "spawn_agent", "call-child", `{"task_name":"Inspect the fixture"}`})
	activity := codexDetailsAPILine(t, now, "event_msg", struct {
		Type string `json:"type"`
		Item struct {
			Type          string `json:"type"`
			Kind          string `json:"kind"`
			ID            string `json:"id"`
			AgentThreadID string `json:"agent_thread_id"`
		} `json:"item"`
	}{Type: "item_completed", Item: struct {
		Type          string `json:"type"`
		Kind          string `json:"kind"`
		ID            string `json:"id"`
		AgentThreadID string `json:"agent_thread_id"`
	}{Type: "SubAgentActivity", Kind: "started", ID: "call-child", AgentThreadID: "child-a"}})
	writeCodexDetailsAPIRollout(t, codex, "main-a", now, mainMeta, spawn, activity)
	childMeta := codexDetailsAPILine(t, now.Add(-time.Minute), "session_meta", map[string]any{
		"id": "child-a", "session_id": "shared", "source": map[string]any{"subagent": map[string]any{"thread_spawn": map[string]any{"parent_thread_id": "main-a"}}},
		"agent_nickname": "Scout",
	})
	turn := codexDetailsAPILine(t, now.Add(-time.Second), "turn_context", map[string]any{"turn_id": "turn-child", "model": "fixture-model"})
	childUsage := codexDetailsAPILine(t, now, "token_usage_record", map[string]any{
		"response_id": "child-response", "session_id": "shared", "thread_id": "child-a", "turn_id": "turn-child",
		"usage": map[string]int{"input_tokens": 12, "output_tokens": 3, "total_tokens": 15},
	})
	writeCodexDetailsAPIRollout(t, codex, "child-a", now, childMeta, turn, childUsage)

	// The only session data Pica has is the gateway record.
	usage.Append(usage.Record{
		Time:          now.Add(-3 * time.Minute),
		Agent:         "codex",
		Provider:      "openai",
		Model:         "gateway-model",
		Requested:     "gateway-model",
		Effort:        "high",
		Input:         100,
		Output:        20,
		CacheRead:     5,
		CacheWrite:    2,
		Status:        200,
		Session:       "main-a",
		NativeSession: "shared",
		Kind:          "collab_spawn",
		RequestID:     "gateway-main",
		ResponseID:    "gateway-response",
	})

	mux := http.NewServeMux()
	sessionRoutes(mux, folderOnly{})
	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	getOK := func(path string, out any) {
		t.Helper()
		w := get(path)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatalf("%s: %v (%s)", path, err, w.Body)
		}
	}

	var listed struct {
		Sessions []sessions.Session `json:"sessions"`
	}
	getOK("/api/sessions", &listed)
	if len(listed.Sessions) != 1 {
		t.Fatalf("listed %d sessions, want only gateway main-a: %+v", len(listed.Sessions), listed.Sessions)
	}
	main := listed.Sessions[0]
	assertGatewayMain := func(s sessions.Session, where string) {
		t.Helper()
		if s.Agent != "codex" || s.ID != "main-a" || !s.Gateway || !s.ReadOnly {
			t.Errorf("%s: session identity/flags = %+v", where, s)
		}
		if s.Title != "main-a" || s.Nickname != "" {
			t.Errorf("%s: local rollout title/nickname leaked: %q/%q", where, s.Title, s.Nickname)
		}
		if s.ParentSession != "" || s.RootSession != "" {
			t.Errorf("%s: local parent chain leaked: parent=%q root=%q", where, s.ParentSession, s.RootSession)
		}
		if s.Input != 100 || s.Output != 20 || s.CacheRead != 5 || s.CacheWrite != 2 {
			t.Errorf("%s: totals = in %d, out %d, cache read %d, cache write %d; want gateway totals", where, s.Input, s.Output, s.CacheRead, s.CacheWrite)
		}
		for _, m := range s.Models {
			if m.Model == "fixture-model" {
				t.Errorf("%s: local model leaked: %+v", where, s.Models)
			}
		}
	}
	assertGatewayMain(main, "list")

	if w := get("/api/sessions/one?key=codex:child-a"); w.Code != http.StatusNotFound {
		t.Fatalf("/api/sessions/one?key=codex:child-a: %d %s, want 404", w.Code, w.Body)
	}
	var one sessions.Session
	getOK("/api/sessions/one?key=codex:main-a", &one)
	assertGatewayMain(one, "one")

	var overview sessions.Overview
	getOK("/api/sessions/overview?days=7&agent=codex", &overview)
	if overview.Count != 1 {
		t.Fatalf("overview has %d sessions, want only gateway main-a: %+v", overview.Count, overview)
	}
	found := false
	for by, top := range overview.Top {
		for _, summary := range top {
			if summary.ID == "child-a" || summary.Title == "Inspect the fixture" || summary.Nickname == "Scout" {
				t.Errorf("overview %s leaked local Codex details: %+v", by, summary)
			}
			if summary.Agent == "codex" && summary.ID == "main-a" {
				found = true
				if !summary.Gateway || summary.Title == "Inspect the fixture" || summary.Nickname != "" ||
					summary.ParentSession != "" || summary.RootSession != "" ||
					summary.Input != 100 || summary.Output != 20 {
					t.Errorf("overview %s main summary = %+v", by, summary)
				}
				for _, model := range summary.Models {
					if model == "fixture-model" {
						t.Errorf("overview %s leaked local model: %v", by, summary.Models)
					}
				}
			}
		}
	}
	if !found {
		t.Fatalf("overview top omitted gateway main-a: %+v", overview.Top)
	}
}
