package sessions

import "testing"

func TestPiGateway(t *testing.T) {
	if piGateway("pi", "magpie-beedee1a") || !piGateway("pi", "magpie") || !piGateway("cindy", "magpie-beedee1a") {
		t.Fatal("piGateway's scope")
	}
	for _, s := range []string{"magpie-2", "magpie-BEEDEE1A", "magpie-beedee1", "magpie-beedee1a0", "magpie-beedee1g"} {
		if cindyGatewayProvider(s) {
			t.Errorf("%q taken for magpie's link", s)
		}
	}
}
