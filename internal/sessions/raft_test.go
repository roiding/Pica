package sessions

import "testing"

// Raft's Pi says it is Pi to the gateway under the same id. The identity
// projection stays even though Pica no longer reads Raft's native stores.
func TestRaftGatewayKeysPairWithPi(t *testing.T) {
	const id = "01a1343b-2288-73d4-b1b4-6fb13abf0069"
	s := Session{Agent: "raft", ID: id}
	keys := GatewayKeys(s)
	for _, want := range []string{"raft|" + id, "pi|" + id} {
		found := false
		for _, key := range keys {
			found = found || key == want
		}
		if !found {
			t.Errorf("gateway keys %v lack %q", keys, want)
		}
	}
}
