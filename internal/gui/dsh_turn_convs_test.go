package gui

import (
	"slices"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/sessions"
)

// A request still answering has no reply id: the messages of its turn
// name its branch on the Routing page, as that branch's own file has
// them, and only where one session has the message and agrees with the
// opening. The runtime context dsh sends after the typed message is every
// session's of the folder, so it names no one; a message no session has,
// or another conversation's newest turn's, leaves the opening's session.
func TestDshLiveRequestIsNamedByItsTurn(t *testing.T) {
	list := []sessions.Session{
		{Agent: "dsh", ID: "source", Convs: []string{"magpie-open"}, TurnConvs: []string{"magpie-msg-source", "magpie-context"}},
		{Agent: "dsh", ID: "fork", SeedConvs: []string{"magpie-open"}, TurnConvs: []string{"magpie-msg-fork", "magpie-context"}},
		{Agent: "dsh", ID: "named-fork", ForkOf: "source", TurnConvs: []string{"magpie-msg-named"}},
		{Agent: "dsh", ID: "other", Convs: []string{"magpie-other"}, TurnConvs: []string{"magpie-continue"}},
	}
	of := routeOwners(list)
	for _, c := range []struct {
		last []string
		want string
	}{
		{[]string{"magpie-context", "magpie-msg-fork"}, "fork"},     // in flight in the fork
		{[]string{"magpie-context", "magpie-msg-source"}, "source"}, // in flight in the source
		{[]string{"magpie-msg-named"}, "named-fork"},                // a fork that names its parent
		{[]string{"magpie-context"}, "source"},                      // every session's message: the opening's
		{[]string{"magpie-msg-else"}, "source"},                     // a message no session has
		{[]string{"magpie-continue"}, "source"},                     // another conversation's newest turn
		{nil, "source"},
	} {
		r := gateway.Route{Agent: "dsh", Conv: "magpie-open", LastConvs: c.last}
		if got := ownerOfRoute(r, of); got != c.want {
			t.Errorf("turn %v: %q, want %q", c.last, got, c.want)
		}
	}
	// a reply id still comes first: once the fork's reply is read, it names
	// the fork whatever the turn says
	r := gateway.Route{Agent: "dsh", Conv: "magpie-open", ResponseID: "chatcmpl-fork", LastConvs: []string{"magpie-msg-source"}}
	list[1].ResponseIDs = []string{"chatcmpl-fork"}
	if got := ownerOfRoute(r, routeOwners(list)); got != "fork" {
		t.Errorf("reply and turn: %q, want the reply's, the fork", got)
	}
}

// A request's turn is a reason to read the sessions again only while it is
// answering, and no longer than a reply waits: a message no file keeps as
// sent would list every agent's sessions again each convsFresh for good.
func TestLooseKeysAskForATurnOnlyWhileItAnswers(t *testing.T) {
	now := time.Now()
	turn := ownerKey("dsh", ownerLast, "magpie-msg")
	for _, c := range []struct {
		name string
		r    gateway.Route
		want bool
	}{
		{"answering", gateway.Route{Agent: "dsh", Conv: "magpie-open", LastConvs: []string{"magpie-msg"}, Time: now.Add(-10 * time.Second)}, true},
		{"done", gateway.Route{Agent: "dsh", Conv: "magpie-open", LastConvs: []string{"magpie-msg"}, Time: now.Add(-10 * time.Second), Done: true}, false},
		{"answering past the window", gateway.Route{Agent: "dsh", Conv: "magpie-open", LastConvs: []string{"magpie-msg"}, Time: now.Add(-2 * convsKept)}, false},
	} {
		if got := slices.Contains(looseKeys(c.r, now), turn); got != c.want {
			t.Errorf("%s: asks for its turn %v, want %v", c.name, got, c.want)
		}
	}
}
