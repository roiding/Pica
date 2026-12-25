package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// A magpie bridged to another that has a provider serving service tiers
// is offered Fast and Ultrafast on the models the other's provider serves
// so, as that magpie is (an X report: "桥接到下游的 magpie, 下游 magpie 的
// 路由组也无法开启 fast 模式"). The other's list says the tiers its
// provider has, and nothing the vendor's doesn't: here the plugin says
// fake-1 is served at priority and ultrafast (FAKE_TIERS). The gateway is
// both computers', as in TestRemoteMagpieOffersUltrafast.
func TestRemoteMagpieOffersCodexTiers(t *testing.T) {
	t.Setenv("FAKE_TIERS", "1")
	pid := besideFake(t, "tiered", http.NotFoundHandler())
	h := New().Handler()
	remote := httptest.NewServer(h)
	t.Cleanup(remote.Close)

	p, err := provider.Find(pid)
	if err != nil {
		t.Fatal(err)
	}
	if !provider.CanFast(*p, "fake-1") || !provider.CanUltra(*p, "fake-1") {
		t.Fatal("the remote's own provider should offer fake-1 Fast and Ultrafast")
	}

	id, err := provider.Add(provider.Provider{ID: "office", Name: "Office", Preset: provider.RemoteMagpiePreset,
		Chat: strings.TrimPrefix(remote.URL, "http://")})
	if err != nil {
		t.Fatal(err)
	}
	office, err := provider.Find(id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := office.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	m := pid + "/fake-1"
	if got := provider.RemoteTiers(*office, m); !slices.Equal(got, []string{"priority", "ultrafast"}) {
		t.Errorf("the remote's list should say %s's tiers, priority and ultrafast; got %v", m, got)
	}
	if !provider.CanFast(*office, m) {
		t.Errorf("%s should be offered Fast through the remote magpie", m)
	}
	if !provider.CanUltra(*office, m) {
		t.Errorf("%s should be offered Ultrafast through the remote magpie", m)
	}
}
