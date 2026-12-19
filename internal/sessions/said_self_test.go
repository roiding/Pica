package sessions

import (
	"reflect"
	"testing"
)

// Each agent's variable names its session as Session.ID has it, and only
// that agent's.
func TestCallersOf(t *testing.T) {
	env := map[string]string{
		"CLAUDE_CODE_SESSION_ID": "11111111-2222-3333-4444-555555555555",
		"PI_SESSION_ID":          "019a-pi",
		"HERMES_SESSION_ID":      "20261203_101010_abc123",
		"OPENCODE_SESSION_ID":    "  ",
	}
	callers := CallersOf(func(k string) string { return env[k] })
	want := []Caller{
		{"claude", "11111111-2222-3333-4444-555555555555"},
		{"pi", "019a-pi"}, {"omp", "019a-pi"},
		{"hermes", "20261203_101010_abc123"},
	}
	if !reflect.DeepEqual(callers, want) {
		t.Fatalf("callers %+v", callers)
	}
	hermes := hermesID("/home/u/.hermes/state.db", "20261203_101010_abc123")
	for _, c := range []struct {
		s    Session
		want bool
	}{
		{Session{Agent: "claude", ID: "11111111-2222-3333-4444-555555555555"}, true},
		{Session{Agent: "qoder", ID: "11111111-2222-3333-4444-555555555555"}, false},
		{Session{Agent: "omp", ID: "019a-pi"}, true},
		{Session{Agent: "pi", ID: "019a"}, false},
		{Session{Agent: "hermes", ID: hermes}, true},
		{Session{Agent: "hermes", ID: hermes + "x"}, false},
		{Session{Agent: "hermes", ID: "20261203_101010_abc123"}, false},
	} {
		if got := calledFrom(c.s, callers); got != c.want {
			t.Errorf("%s:%s called from: %v, want %v", c.s.Agent, c.s.ID, got, c.want)
		}
	}
	if CallersOf(func(string) string { return "" }) != nil {
		t.Error("no variable, no caller")
	}
}
