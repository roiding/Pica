package gui

import (
	"testing"
	"time"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/sessions"
)

// The Routing page keeps the session id a request carried. An id from a
// dsh reply or conversation can be resolved through a native session file
// in older builds; with native reads off, no file is consulted and such a
// route stays unnamed.
func TestDshForkNamedByTheReplyTheGatewayGave(t *testing.T) {
	sandboxHome(t)
	t.Setenv("DSH_HOME", t.TempDir())
	sessions.Reset()
	t.Cleanup(sessions.Reset)
	const source, fork = "source", "fork"
	for _, r := range pricedRoutes([]gateway.Route{
		{ID: 1, Agent: "dsh", Session: source, Conv: "magpie-open", ResponseID: "chatcmpl-source"},
		{ID: 2, Agent: "dsh", Session: fork, Conv: "magpie-open", ResponseID: "chatcmpl-fork"},
		{ID: 3, Agent: "dsh", Conv: "magpie-open", ResponseID: "chatcmpl-fork"},
	}) {
		switch r.ID {
		case 1, 2:
			if r.Session != map[int64]string{1: source, 2: fork}[r.ID] {
				t.Fatalf("route %d lost its own session id: %q", r.ID, r.Session)
			}
		case 3:
			if r.Session != "" {
				t.Fatalf("a reply id without a native file named session %q", r.Session)
			}
		}
	}
}

// A reply id is the vendor's, and some vendors give one out again (Ollama's
// chatcmpl-<0-998>): a route that opens another session's conversation
// stays that session's though its reply's id is one a fork kept.
func TestDshReplyIDOfAnotherConversationNamesNoOne(t *testing.T) {
	sandboxHome(t)
	of := routeOwners([]sessions.Session{
		{Agent: "dsh", ID: "source", Convs: []string{"magpie-open"}, ResponseIDs: []string{"chatcmpl-1"}},
		{Agent: "dsh", ID: "fork", ForkOf: "source", ResponseIDs: []string{"chatcmpl-217"}},
		{Agent: "dsh", ID: "fork2", ForkOf: "fork", ResponseIDs: []string{"chatcmpl-5"}},
		{Agent: "dsh", ID: "other", Convs: []string{"magpie-other"}, ResponseIDs: []string{"chatcmpl-9"}},
	})
	for _, c := range []struct{ reply, conv, want string }{
		{"chatcmpl-217", "magpie-open", "fork"},   // the fork's own turn
		{"chatcmpl-5", "magpie-open", "fork2"},    // a fork of the fork
		{"chatcmpl-217", "magpie-other", "other"}, // another conversation's, the same id
		{"chatcmpl-9", "magpie-open", "source"},   // another's id on the source's opening
		{"chatcmpl-217", "magpie-unknown", "fork"},
		{"chatcmpl-unknown", "magpie-open", "source"},
		{"", "magpie-open", "source"},
	} {
		if got := ownerOf("dsh", c.reply, c.conv, of); got != c.want {
			t.Errorf("reply %s, conv %s: %q, want %q", c.reply, c.conv, got, c.want)
		}
	}
}

// The Routing page polls every second or two. A dsh reply whose id dsh never
// writes down (a title call's, one that failed) is listed nowhere, and the
// sessions were listed again every convsFresh for as long as such a route
// was on the page; a route's reply is waited for only convsKept after it
// ended.
func TestRoutingWaitsForAReplyIDOnlyAWhile(t *testing.T) {
	sandboxHome(t)
	t.Setenv("DSH_HOME", t.TempDir())
	sessions.Reset()
	t.Cleanup(sessions.Reset)
	resetRouteConvs(t)
	now := time.Now()
	conv := ownerKey("dsh", ownerConv, "magpie-open")
	built := now.Add(-3 * convsFresh)
	routeConvs.Lock()
	routeConvs.of, routeConvs.at = map[string]string{conv: "source"}, built
	routeConvs.Unlock()
	listed := func(r gateway.Route) bool {
		routeSessions(true, looseKeys(r, now))
		routeConvs.Lock()
		defer routeConvs.Unlock()
		again := !routeConvs.at.Equal(built)
		routeConvs.of, routeConvs.at = map[string]string{conv: "source"}, built
		return again
	}
	old := gateway.Route{Agent: "dsh", Conv: "magpie-open", ResponseID: "chatcmpl-title", Done: true, Time: now.Add(-2 * convsKept), Millis: 900}
	if listed(old) {
		t.Fatal("a route ended long ago, whose reply id no session has, listed the sessions again")
	}
	recent := old
	recent.Time = now.Add(-5 * time.Second)
	if !listed(recent) {
		t.Fatal("a route just ended, its reply not yet listed, did not list the sessions again")
	}
}

func resetRouteConvs(t *testing.T) {
	reset := func() {
		routeConvs.Lock()
		listed := routeConvs.listed
		routeConvs.Unlock()
		if listed != nil {
			<-listed
		}
		routeConvs.Lock()
		routeConvs.of, routeConvs.at, routeConvs.gen, routeConvs.listed = nil, time.Time{}, 0, nil
		routeConvs.Unlock()
	}
	reset()
	t.Cleanup(reset)
}
