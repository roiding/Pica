package gateway

import (
	"net/http"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// copilotRefusal is GitHub's answer to AlanOpsLab's Copilot account
// (plugins#2123), logged "Copilot: 402 Payment Required: payment
// required": a 402 and these words alone.
const copilotRefusal = "payment required"

// Grok account's read as before (out of credit, or Grok's own words).
func TestOther402sStayTheirOwn(t *testing.T) {
	for _, tc := range []struct {
		name string
		p    provider.Provider
		body string
		want string
	}{
		{"a key", provider.Provider{ID: "relay", Key: "k"}, copilotRefusal, failCredit},
		{"a ChatGPT account", provider.Provider{ID: "codex", Account: &provider.Account{Agent: "codex", User: "u"}}, copilotRefusal, failCredit},
		{"Copilot's own", provider.Provider{ID: "copilot", Account: &provider.Account{Agent: "copilot", User: "u"}}, copilotRefusal, failQuota},
		{"Copilot's in JSON", provider.Provider{ID: "copilot", Account: &provider.Account{Agent: "copilot", User: "u"}}, `{"error":{"message":"You have exceeded your monthly quota","code":"quota_exceeded"}}`, failQuota},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := failureOf(candidate{p: tc.p, model: "m"}, http.StatusPaymentRequired, []byte(tc.body)); got != tc.want {
				t.Fatalf("read as %s, want %s", got, tc.want)
			}
		})
	}
	// and a key out of credit is still asked again after its first
	// refusal, as before (quotaHeld's first)
	c := candidate{p: provider.Provider{ID: "relay", Key: "k"}, model: "m"}
	fresh(t)
	r := New().restAfter(c, http.StatusPaymentRequired, http.Header{}, []byte(copilotRefusal))
	if r.Why != failCredit || !r.first {
		t.Fatalf("a key's 402 rests %+v", r)
	}
}
