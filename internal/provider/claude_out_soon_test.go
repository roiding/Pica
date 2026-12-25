package provider

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScanClaudeLimits(t *testing.T) {
	claudeHome(t)
	reset := func() {
		claudeLimitHit.Store(0)
		forgetClaudeRefused()
		claudeTranscripts.Lock()
		claudeTranscripts.started, claudeTranscripts.off = false, nil
		claudeTranscripts.Unlock()
	}
	reset()
	t.Cleanup(reset)
	projects := filepath.Join(filepath.Dir(claudeCredentialsPath()), "projects")
	old := filepath.Join(projects, "-a", "old.jsonl")
	at := time.Now().Add(-time.Hour)
	writeSession(t, old, claudeRefusalLine(at))
	scanClaudeLimits()
	if claudeLimitHitAfter(time.Time{}) {
		t.Fatal("a refusal from before the first scan counted")
	}
	// a tool's output naming it, and a refusal half written
	writeSession(t, old, `{"type":"user","message":{"content":[{"type":"tool_result","content":"\"error\":\"rate_limit\""}]},"timestamp":"`+time.Now().UTC().Format(time.RFC3339Nano)+`"}`)
	now := time.Now().Add(-time.Second)
	line := claudeRefusalLine(now)
	appendRaw(t, old, line[:40])
	scanClaudeLimits()
	if claudeLimitHitAfter(time.Time{}) {
		t.Fatal("a tool's output or a half-written line counted")
	}
	appendRaw(t, old, line[40:]+"\n")
	scanClaudeLimits()
	if !claudeLimitHitAfter(now.Add(-time.Millisecond)) || claudeLimitHitAfter(now) {
		t.Fatalf("the refusal finished since: hit at %v, want %v", time.Unix(0, claudeLimitHit.Load()), now)
	}
	// a session begun since the last scan is read from its start
	claudeLimitHit.Store(0)
	writeSession(t, filepath.Join(projects, "-b", "new.jsonl"), claudeRefusalLine(time.Now()))
	scanClaudeLimits()
	if !claudeLimitHitAfter(now) {
		t.Fatal("a refusal in a new session not counted")
	}
}

// claudeRefusalLine is what Claude Code writes to its session when
// Anthropic refuses the account for its limit, as a real session has it.
func claudeRefusalLine(at time.Time) string {
	return fmt.Sprintf(`{"parentUuid":"p","isSidechain":false,"type":"assistant","uuid":"u","timestamp":%q,"message":{"id":"m","container":null,"model":"<synthetic>","role":"assistant","stop_reason":"stop_sequence","stop_sequence":"","type":"message","usage":{"input_tokens":0,"output_tokens":0},"content":[{"type":"text","text":"You've hit your 5-hour limit · resets 5pm (UTC)"}]},"error":"rate_limit","isApiErrorMessage":true,"apiErrorStatus":429}`,
		at.UTC().Format(time.RFC3339Nano))
}

// writeSession appends line, ended, to the session at path.
func writeSession(t *testing.T, path, line string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	appendRaw(t, path, line+"\n")
}

func appendRaw(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
}
