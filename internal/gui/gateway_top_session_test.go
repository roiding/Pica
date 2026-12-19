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

// A Pi subagent's session exists only in the gateway ledger. The Overview
// marks such a session as the gateway's so the card can say so; Pica does
// not add a native row beside it.
func TestTopSessionsMarkWhatOnlyTheGatewaySaw(t *testing.T) {
	sandboxHome(t)
	sessions.Reset()
	forgetStats()
	t.Cleanup(func() { sessions.Reset(); forgetStats() })
	now := time.Now()
	usage.Append(usage.Record{
		Time:      now.Add(-time.Minute),
		Agent:     "pi",
		Session:   "0199f1c2-subagent",
		Requested: "deepseek/deepseek-v4-pro",
		Provider:  "deepseek",
		Model:     "deepseek-v4-pro",
		Input:     2000,
		Output:    300,
		CacheRead: 60000,
		Status:    200,
	})

	mux := http.NewServeMux()
	sessionRoutes(mux, folderOnly{})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/sessions/overview?days=7", nil))
	if w.Code != 200 {
		t.Fatalf("overview: %d %s", w.Code, w.Body)
	}
	var ov struct {
		Count int                         `json:"count"`
		Top   map[string][]map[string]any `json:"top"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &ov); err != nil {
		t.Fatal(err)
	}
	seen := map[string]any{}
	for _, s := range ov.Top["tokens"] {
		seen[fmt.Sprint(s["agent"], ":", s["id"])] = s["gateway"]
	}
	if ov.Count != 1 || len(seen) != 1 {
		t.Fatalf("top sessions: %s", w.Body)
	}
	if g := seen["pi:0199f1c2-subagent"]; g != true {
		t.Errorf("the gateway-only Pi session isn't marked the gateway's (gateway=%v): %s", g, w.Body)
	}
}
