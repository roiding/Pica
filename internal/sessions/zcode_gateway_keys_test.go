package sessions

import (
	"slices"
	"testing"
	"time"
)

// A ZCode request names its session by the bare id a database gives with a
// prefix (sess_…, a subagent's sess_subagent_agent_…). GatewayKeys must pair
// the request's row with the session itself, its forks and its subagents;
// this is metadata construction and reads no local history.
func TestZCodeGatewayRowIsTheSessionItself(t *testing.T) {
	main := Session{
		Agent:  "zcode",
		ID:     "sess_main",
		Subs:   []string{"sess_subagent_agent_abc"},
		Copies: []string{"sess_fork_of_main", "fork_of_main"},
	}
	keys := GatewayKeys(main)
	for _, want := range []string{"zcode|sess_main", "zcode|main", "zcode|fork_of_main", "zcode|abc"} {
		if !slices.Contains(keys, want) {
			t.Errorf("keys %v lack %q", keys, want)
		}
	}
	if got := requestIDs("zcode", "sess_subagent_agent_abc"); !slices.Equal(got, []string{"sess_subagent_agent_abc", "abc"}) {
		t.Fatalf("subagent request ids: %v", got)
	}
	if got := requestIDs("claude", "sess_main"); !slices.Equal(got, []string{"sess_main"}) {
		t.Fatalf("other agents' request ids: %v", got)
	}
	if got := zcodeBareID("plain"); got != "plain" {
		t.Fatalf("bare id of an unprefixed id: %q", got)
	}

	// A gateway row for a bare id is not a second session. One whose files
	// are not here remains a gateway-only row.
	external := []ExternalSession{
		{Agent: "zcode", ID: "main", Last: time.Unix(3, 0)},
		{Agent: "zcode", ID: "abc", Last: time.Unix(2, 0)},
		{Agent: "zcode", ID: "gone", Last: time.Unix(1, 0)},
	}
	merged := MergeExternal([]Session{main}, external)
	if len(merged) != 2 {
		t.Fatalf("merged %d rows, want the session and one gateway-only row: %+v", len(merged), merged)
	}
	var gone bool
	for _, s := range merged {
		if s.Agent == "zcode" && s.ID == "gone" {
			gone = true
			if !s.Gateway || !s.ReadOnly {
				t.Fatalf("gateway-only row is not read-only: %+v", s)
			}
		}
	}
	if !gone {
		t.Fatal("a session with no local file was left out")
	}
}
