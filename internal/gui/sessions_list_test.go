package gui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/usage"
)

// The Sessions page draws a session count beside its list, so a request
// with no limit gets the whole gateway projection, not the old native
// listing's 200-row cap. A caller that asks for a number still gets it.
func TestSessionsListIsAsLongAsTheCount(t *testing.T) {
	sandboxHome(t)
	sessions.Reset()
	forgetStats()
	t.Cleanup(func() { sessions.Reset(); forgetStats() })
	const n = sessions.Limit + 5
	base := time.Now().Add(-time.Hour).Truncate(time.Second)
	for i := range n {
		usage.Append(usage.Record{
			Time:     base.Add(time.Duration(i) * time.Second),
			Agent:    "opencode",
			Provider: "relay",
			Model:    "m",
			Session:  fmt.Sprintf("%08d-1111-2222-3333-444444444444", i),
			Input:    10,
			Output:   2,
			Status:   200,
		})
	}

	mux := http.NewServeMux()
	sessionRoutes(mux, folderOnly{})
	get := func(q string) []struct {
		ID   string    `json:"id"`
		When time.Time `json:"last"`
	} {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/sessions"+q, nil))
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", q, w.Code, w.Body)
		}
		var out struct {
			Sessions []struct {
				ID   string    `json:"id"`
				When time.Time `json:"last"`
			} `json:"sessions"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Sessions
	}

	all := get("")
	if len(all) != n {
		t.Fatalf("the list holds %d sessions, want %d (every gateway session)", len(all), n)
	}
	for i := 1; i < len(all); i++ {
		if all[i-1].When.Before(all[i].When) {
			t.Fatalf("not newest first at %d: %s before %s", i, all[i-1].When, all[i].When)
		}
	}
	if few := get("?limit=5"); len(few) != 5 {
		t.Fatalf("?limit=5 gave %d sessions, want 5", len(few))
	}
	if over := get("?limit=" + fmt.Sprint(sessions.Limit+1)); len(over) != sessions.Limit+1 {
		t.Fatalf("?limit=%d gave %d, want %d", sessions.Limit+1, len(over), sessions.Limit+1)
	}
}
