package cli

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// pica provider account-weight gives a subscription account its share
// of the requests under routing=weight (rubbzha on X: a Max account 5, a
// Pro one 1), default takes it back to 1; a weight out of 1–1000, an
// account the subscription hasn't, or a provider with keys is an error.
func TestAccountWeightCmd(t *testing.T) {
	id := pluginAccountSettingsFixture(t, "me@example.com").ID
	weight := func() int {
		p, err := provider.Find(id)
		if err != nil {
			t.Fatal(err)
		}
		return p.AccountWeight("me@example.com")
	}

	if err := providerCmd([]string{"provider", "account-weight", id, "Me@Example.com", "5"}); err != nil {
		t.Fatal(err)
	}
	if w := weight(); w != 5 {
		t.Fatalf("weight %d", w)
	}
	for _, args := range [][]string{{"provider", "account-weight", id}, {"provider", "account-weight", id, "me@example.com"}} {
		if err := providerCmd(args); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{"1.5", "1001", "-2", "lots"} {
		if err := providerCmd([]string{"provider", "account-weight", id, "me@example.com", bad}); err == nil {
			t.Fatalf("%s taken", bad)
		}
	}
	if w := weight(); w != 5 {
		t.Fatalf("a refused weight changed it to %d", w)
	}
	if err := providerCmd([]string{"provider", "account-weight", id, "nobody@example.com", "2"}); err == nil {
		t.Fatal("an account it hasn't was weighed")
	}
	if err := providerCmd([]string{"provider", "account-weight", id, "me@example.com", "default"}); err != nil {
		t.Fatal(err)
	}
	if w := weight(); w != 1 {
		t.Fatalf("default left %d", w)
	}
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k1", Chat: "http://127.0.0.1:1/v1"}); err != nil {
		t.Fatal(err)
	}
	if err := providerCmd([]string{"provider", "account-weight", "relay", "k1", "3"}); err == nil {
		t.Fatal("a key provider's account was weighed")
	}
}
