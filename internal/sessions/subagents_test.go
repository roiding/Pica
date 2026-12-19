package sessions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func transcriptText(t *testing.T, tr Transcript) string {
	t.Helper()
	var b strings.Builder
	for _, p := range tr.Parts {
		b.WriteString(p.Text + "\n")
	}
	return b.String()
}

// A subagent association is metadata beside a Claude Code session: the file
// name says which agent ran, and its meta file says which subagent started
// it. The shipped build does not read the conversation.
func TestSubagentAssociationFromMetadata(t *testing.T) {
	sessionID := "3ac5fc87-6335-4971-9609-0fbdc17742ce"
	dir := filepath.Join(t.TempDir(), ".claude", "projects", "-Users-me-app", sessionID, "subagents")
	nested := filepath.Join(dir, "agent-a143287ac46b82a96.jsonl")
	writeFile(t, nested, "{}\n")
	writeFile(t, strings.TrimSuffix(nested, ".jsonl")+".meta.json", `{"agentType":"general-purpose","description":"check","toolUseId":"toolu_01","parentAgentId":"a99ca20c03d1813d8","spawnDepth":2,"requestShape":"background","requestNonInteractive":true}`)
	if got := SubagentOf(nested); got != "a143287ac46b82a96" {
		t.Fatalf("subagent id: %q", got)
	}
	if got := SubagentParent(nested); got != "a99ca20c03d1813d8" {
		t.Fatalf("parent: %q", got)
	}
	if got := SubagentParent(filepath.Join(filepath.Dir(dir), "x.jsonl")); got != "" {
		t.Fatalf("a session's own file: %q", got)
	}

	parent := Subagent{
		ID:    "a99ca20c03d1813d8",
		Title: "check",
		Kind:  "general-purpose",
		Path:  filepath.Join(dir, "agent-a99ca20c03d1813d8.jsonl"),
	}
	session := Session{Agent: "claude", ID: sessionID, Subagents: []Subagent{parent}}
	child, ok := subagentSession(session, parent.ID)
	if !ok || child.ID != parent.ID || child.Path != parent.Path {
		t.Fatalf("associated subagent: %+v %v", child, ok)
	}
	if _, err := SubagentTranscript(session, parent.ID); err == nil {
		t.Fatal("a subagent transcript was read with native history off")
	}
}
