package sessions

import (
	"path/filepath"
	"testing"
)

// What a Claude Code file is, by its path, at any depth: the session it
// belongs to, the subagent it is, and the Claude Code folder it is kept in.
func TestClaudePathsNested(t *testing.T) {
	root := filepath.Join(t.TempDir(), "claude")
	p := func(parts ...string) string {
		return filepath.Join(append([]string{root, "projects", "-work-app"}, parts...)...)
	}
	for _, c := range []struct {
		path, session, subagent string
	}{
		{p("s1.jsonl"), "s1", ""},
		{p("yyy", "zzz", "s2.jsonl"), "s2", ""},
		{p("s1", "subagents", "agent-a1.jsonl"), "s1", "a1"},
		{p("s1", "subagents", "workflows", "wf_1", "agent-w1.jsonl"), "s1", "w1"},
		{p("s1", "subagents", "review", "agent-r1.jsonl"), "s1", "r1"},
		{p("s1", "subagents", "workflows", "wf_1", "step", "agent-d1.jsonl"), "s1", "d1"},
		{p("yyy", "s3", "subagents", "agent-b1.jsonl"), "s3", "b1"},
		// a project's own subagents/ is no session's
		{p("subagents", "x.jsonl"), "x", ""},
	} {
		if got := sessionOfPath(c.path); got != c.session {
			t.Errorf("sessionOfPath(%s) = %q, want %q", c.path, got, c.session)
		}
		if got := SubagentOf(c.path); got != c.subagent {
			t.Errorf("SubagentOf(%s) = %q, want %q", c.path, got, c.subagent)
		}
		if got := claudeDirOf(c.path); got != root {
			t.Errorf("claudeDirOf(%s) = %q, want %q", c.path, got, root)
		}
	}
}
