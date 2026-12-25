package gateway

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// Another vendor saying a Claude sign-in's words (an OpenCode plugin on
// Anthropic's OAuth: "OAuth access token has been revoked") isn't a Claude
// account Anthropic refused: it rests as any failure does, and isn't told
// as needing a sign-in that magpie would never try again (#716 review).
// Claude Code's own words (gakiclin1 on X) are a Claude account's alone too.
func TestSignInWordsFromAnotherVendorRest(t *testing.T) {
	for _, words := range []string{"OAuth access token has been revoked", "Not logged in · Please run /login"} {
		t.Run(words, func(t *testing.T) {
			fresh(t)
			revoked := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				io.WriteString(w, `{"error":{"message":"`+words+`"}}`)
			})
			serveOn(t, "a", "ka", []string{"m"}, revoked)
			serveOn(t, "b", "kb", []string{"m"}, &keyed{})
			if err := provider.SaveGroup(provider.Group{Name: "Two", Members: []string{"a/m", "b/m"}, Routing: provider.Ordered}); err != nil {
				t.Fatal(err)
			}
			s := New()
			if code, body := postAs(t, s, "", `{"model":"group/two","messages":[{"role":"user","content":"hi"}]}`); code != 200 || !strings.Contains(body, "from kb") {
				t.Fatalf("%d %s", code, body)
			}
			if r := lastRoute(s); len(r.Tries) != 2 || r.Tries[0].Fail == failAuth || r.Tries[0].Rest == nil {
				t.Fatalf("not rested as before: %+v", r.Tries)
			}
		})
	}
}
