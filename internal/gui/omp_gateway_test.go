package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/usage"
)

// omp's subagent sends its own session id in x-session-affinity. Pica
// counts gateway work by the id the request carried and reads no omp
// files, so those calls project as their own gateway session.
func TestOmpSubagentCountedOnceWithTheGateway(t *testing.T) {
	sandboxHome(t)
	sessions.Reset()
	forgetStats()
	t.Cleanup(func() { sessions.Reset(); forgetStats() })
	const mainID, kidID = "01a18ae4-555c-75c6-bf5d-5944c8844363", "01a18ae4-5671-77fb-9d9b-b943fc780e73"
	now := time.Now()
	for i, id := range []string{mainID, mainID, kidID, kidID} {
		usage.Append(usage.Record{
			Time:      now.Add(time.Duration(i) * time.Second),
			Agent:     "omp",
			Session:   id,
			Requested: "fake-model",
			Provider:  "fake",
			Model:     "fake-model",
			Input:     1000,
			Output:    50,
			CacheRead: 800,
			Status:    200,
		})
	}

	mux := http.NewServeMux()
	sessionRoutes(mux, folderOnly{})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/sessions/overview?days=7", nil))
	if w.Code != 200 {
		t.Fatalf("overview: %d %s", w.Code, w.Body)
	}
	var ov struct {
		Top map[string][]map[string]any `json:"top"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &ov); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, s := range ov.Top["tokens"] {
		ids[fmtID(s["id"])] = true
	}
	if !ids[mainID] || !ids[kidID] || len(ids) != 2 {
		t.Fatalf("gateway sessions: %v (%s)", ids, w.Body)
	}

	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/sessions", nil))
	if w.Code != 200 {
		t.Fatalf("sessions: %d %s", w.Code, w.Body)
	}
	var list struct {
		Sessions []struct {
			Agent   string `json:"agent"`
			ID      string `json:"id"`
			Gateway bool   `json:"gateway"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range list.Sessions {
		if !s.Gateway {
			t.Fatalf("non-gateway row: %+v", s)
		}
		got = append(got, s.ID)
	}
	slices.Sort(got)
	want := []string{kidID, mainID}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("omp's sessions as listed: %v, want %v", got, want)
	}
}

func fmtID(v any) string {
	s, _ := v.(string)
	return s
}
