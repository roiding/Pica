package gui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/usage"
)

// The model menu takes stats' model names, while the list and overview
// filter their own models. Gateway rows only: a found group is named the
// same everywhere, for old and new group ids.
func TestSessionsAPIFoundGroupNames(t *testing.T) {
	sandboxHome(t)
	for _, id := range []string{"ds-a", "ds-b"} {
		if err := provider.Save(provider.Provider{ID: id, Name: id, Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"deepseek-flash"}}); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Now().Add(-time.Minute)
	for i, model := range []string{"group/auto-deepseek-flash", "auto/deepseek-flash"} {
		id := fmt.Sprintf("gateway-auto-%d", i+1)
		usage.Append(usage.Record{
			Time:     at,
			Agent:    "pi",
			Session:  id,
			Provider: "relay",
			Model:    model,
			Input:    15,
			Output:   2,
			Status:   200,
		})
	}
	sessions.Reset()
	usage.ForgetGatewaySessions()
	forgetStats()
	t.Cleanup(func() { sessions.Reset(); usage.ForgetGatewaySessions(); forgetStats() })

	mux := http.NewServeMux()
	sessionRoutes(mux, folderOnly{})
	get := func(path, tag string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("X-Magpie-Had", tag)
		mux.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return w
	}
	first := get("/api/sessions", "")
	var list sessionsJSON
	if err := json.Unmarshal(first.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Sessions) != 1 {
		t.Fatalf("list has %d sessions", len(list.Sessions))
	}
	s := list.Sessions[0]
	if len(s.Models) != 1 || s.Models[0].Model != "auto/deepseek-flash" || s.Input != 30 {
		t.Fatalf("list's group name and total: %+v", s.Models)
	}
	var stats struct {
		Days []sessions.Day `json:"days"`
	}
	if err := json.Unmarshal(get("/api/sessions/stats?days=0", "").Body.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, d := range stats.Days {
		for _, u := range d.Usage {
			if u.Model != "auto/deepseek-flash" {
				t.Fatalf("duplicate model option: %q", u.Model)
			}
			total += u.Input
		}
	}
	if total != 30 {
		t.Fatalf("stats input %d, want 30", total)
	}
	for _, model := range []string{"auto/deepseek-flash", "group/auto-deepseek-flash"} {
		var o sessions.Overview
		if err := json.Unmarshal(get("/api/sessions/overview?days=0&model="+url.QueryEscape(model), "").Body.Bytes(), &o); err != nil {
			t.Fatal(err)
		}
		if o.Count != 1 {
			t.Fatalf("%s filter lost sessions: %+v", model, o)
		}
	}
	tag := first.Header().Get("X-Magpie-Tag")
	if w := get("/api/sessions", tag); w.Header().Get("X-Magpie-Same") != "1" {
		t.Fatal("unchanged names did not keep the list tag")
	}
}
