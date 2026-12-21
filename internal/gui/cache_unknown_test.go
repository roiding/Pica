package gui

import (
	"testing"

	"github.com/yetone/magpie/internal/gateway"
)

// The Routing page is sent a Kiro try kept before its plugin said Kiro
// counts no cache as one that doesn't, so it shows no hit rate rather than
// 0% (zeewell on X, #3464). A vendor that counts its cache keeps its 0%,
// and the route read is left as it was.
func TestRoutingKiroCacheKeptBefore(t *testing.T) {
	kept := []gateway.RouteUsage{{Provider: "kiro", Input: 148000, Output: 19}, {Provider: "anthropic", Input: 1200, Output: 1}}
	got := cacheCounted(kept)
	if !got[0].CacheUnknown || got[1].CacheUnknown {
		t.Fatalf("%+v", got)
	}
	if kept[0].CacheUnknown {
		t.Fatal("the route read was changed")
	}
	routes := pricedRoutes([]gateway.Route{{ID: 1, Agent: "claude", Provider: "kiro", Model: "claude-sonnet-4.5", Done: true, Status: 200, Usage: kept[:1]}})
	if len(routes) != 1 || !routes[0].Usage[0].CacheUnknown {
		t.Fatalf("%+v", routes)
	}
}
