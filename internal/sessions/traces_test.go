package sessions

import (
	"testing"
	"time"
)

func traceTestCursor(agent string) *traceCursor {
	return &traceCursor{agent: agent, turns: map[string]*traceTurn{}, tools: map[string]TraceSpan{}, parents: map[string]string{}}
}

// TraceAgent is the production gate OTel asks before it starts a reader.
func TestTraceAgentGate(t *testing.T) {
	for _, agent := range []string{"codex", "pi", "omp", "claude", "claude-desktop", "opencode", "gemini"} {
		if !TraceAgent(agent) {
			t.Errorf("TraceAgent(%q) = false", agent)
		}
	}
	for _, agent := range []string{"", "zcode", "kimi", "workbuddy", "claude-code"} {
		if TraceAgent(agent) {
			t.Errorf("TraceAgent(%q) = true", agent)
		}
	}
}

// TraceID is metadata for an OTel span: stable, agent-scoped, and different
// when a turn differs. It needs no native history.
func TestTraceID(t *testing.T) {
	if got, want := TraceID("codex", "s", "turn"), TraceID("codex", "s", "turn"); got != want || len(got) != 32 {
		t.Fatalf("trace id %q", got)
	}
	if TraceID("codex", "s", "turn") == TraceID("pi", "s", "turn") {
		t.Fatal("another agent's trace id collided")
	}
	if TraceID("codex", "s", "turn") == TraceID("codex", "s", "other") {
		t.Fatal("another turn's trace id collided")
	}
}

// A reader starts empty on a machine whose native readers are shut: it
// exports no history and sees no local sessions.
func TestTraceReaderOffWithNativeReads(t *testing.T) {
	r := NewTraceReader(time.Now().Add(-time.Hour))
	if spans := r.Poll(false); len(spans) != 0 {
		t.Fatalf("poll exported native history: %+v", spans)
	}
	if visible := r.VisibleSessions(); len(visible) != 0 {
		t.Fatalf("reader discovered native sessions: %+v", visible)
	}
	var index TraceSessionIndex
	for _, agent := range []string{"codex", "pi"} {
		if index.Visible(agent, "s") || index.VisibleFresh(agent, "s") {
			t.Fatalf("%s session visible with native reads off", agent)
		}
	}
	if TraceSessionVisible("codex", "s") || TraceSessionVisible("pi", "s") {
		t.Fatal("a native session was found with reads off")
	}
}
