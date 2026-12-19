package sessions

import (
	"slices"
	"testing"
)

const (
	ompMain  = "019a0000-0000-7000-8000-00000000000a"
	ompFork  = "019a0000-0000-7000-8000-00000000000c"
	ompNamed = "019a0000-0000-7000-8000-00000000000d"
)

// Jumy (Discord, 10-30): omp's subagents and advisor each send their own
// session id to the gateway. Their files are counted in the main session,
// so the gateway's records under those ids are the same calls: they are
// the session's own to the gateway, not sessions counted again.
func TestOmpSubagentsAreTheSessionsToTheGateway(t *testing.T) {
	subs := []string{
		"019a0000-0000-7000-8000-00000000001a", // 0-Explore.jsonl
		"019a0000-0000-7000-8000-00000000002a", // 0-Explore/0-Find.jsonl
		"019a0000-0000-7000-8000-00000000003a", // __advisor.jsonl
	}
	main := Session{Agent: "omp", ID: ompMain, Subs: subs}
	keys := GatewayKeys(main)
	for _, id := range subs {
		if !slices.Contains(keys, "omp|"+id) {
			t.Errorf("GatewayKeys leave out the subagent %s: %v", id, keys)
		}
	}

	native := []Session{
		main,
		{Agent: "omp", ID: ompFork},
		{Agent: "omp", ID: ompNamed},
	}
	external := []ExternalSession{
		{Agent: "omp", ID: subs[0], Title: "fail"},
		{Agent: "omp", ID: subs[2], Title: "fail"},
		{Agent: "omp", ID: "01a18ae4-0000-7000-8000-000000000000", Title: "omp's own"},
	}
	merged := MergeExternal(native, external)
	if n, want := count(merged, "omp"), len(native)+1; n != want {
		t.Fatalf("the gateway's records of omp's subagents listed as sessions: %d omp sessions, want %d", n, want)
	}
	for _, id := range subs {
		if i := slices.IndexFunc(merged, func(s Session) bool { return s.Agent == "omp" && s.ID == id }); i >= 0 {
			t.Errorf("the gateway's record of %s became a native session: %+v", id, merged[i])
		}
	}
}
