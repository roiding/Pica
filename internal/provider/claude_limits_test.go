package provider

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// What Claude Code says as it answers is the account's allowance, without
// its /usage, which keeps the windows it alone tells.
func TestNoteClaudeLimits(t *testing.T) {
	var out atomic.Value
	out.Store("")
	var fail atomic.Bool
	fail.Store(true) // /usage fails
	fakeClaudeUsage(t, &out, &fail)
	reset := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	claudeUsage.Lock()
	claudeUsage.m = map[string]claudeUsageEntry{"kev@example.com": {at: time.Now().Add(-time.Hour), ws: []QuotaWindow{
		{Name: "7 days · Opus", Used: 30, Model: "opus"}, {Name: "5 hours", Used: 5},
	}}}
	claudeUsage.Unlock()
	defer func() { claudeUsage.Lock(); claudeUsage.m = nil; claudeUsage.Unlock() }()

	NoteClaudeLimits("Kev@example.com", []ClaudeLimit{{Kind: "five_hour", Used: 0.42, ResetsAt: reset.Unix()}, {Kind: "seven_day", Used: 0.1}, {Kind: "overage", Used: 1}})
	ws, err := claudeWindows(context.Background(), "kev@example.com", true)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, w := range ws {
		names = append(names, w.Name)
	}
	if len(ws) != 3 || ws[0].Name != "5 hours" || ws[0].Used != 42 || !ws[0].ResetsAt.Equal(reset) || ws[0].Span != 5*time.Hour || ws[1].Name != "7 days" || ws[1].Used != 10 || ws[2].Name != "7 days · Opus" {
		t.Fatalf("windows: %v %+v", names, ws)
	}

	// asked, /usage failing leaves what was heard
	AskClaudeUsage()
	claudeUsage.Lock()
	e := claudeUsage.m["kev@example.com"]
	e.at = time.Now().Add(-10 * time.Minute)
	e.tried = time.Now().Add(-time.Hour) // past the floor
	claudeUsage.m["kev@example.com"] = e
	claudeUsage.Unlock()
	if ws, err := claudeWindows(context.Background(), "kev@example.com", true); err != nil || len(ws) != 3 {
		t.Fatalf("after the endpoint failed: %v %v", ws, err)
	}
	// heard long ago, the failure is told
	AskClaudeUsage()
	claudeUsage.Lock()
	e.heard = time.Now().Add(-2 * time.Hour)
	e.tried = time.Now().Add(-time.Hour)
	claudeUsage.m["kev@example.com"] = e
	claudeUsage.Unlock()
	if _, err := claudeWindows(context.Background(), "kev@example.com", true); err == nil {
		t.Fatal("an old word hid the endpoint's failure")
	}
}

// What each window's status says when it was told, how it was read and
// whether it has renewed: those told by Anthropic are kept, and ones read
// without one, read otherwise, or renewed, it is unknown.
func TestKeptClaudeLimitsSayEachWindowsStatus(t *testing.T) {
	reset := func() { claudeUsage.Lock(); claudeUsage.m = nil; claudeUsage.Unlock() }
	reset()
	t.Cleanup(reset)
	five := time.Now().Add(2 * time.Hour).Truncate(time.Second).Unix()
	week := time.Now().Add(3 * 24 * time.Hour).Truncate(time.Second).Unix()
	status := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		for _, l := range KeptClaudeLimits("st@example.com") {
			out[l.Kind] = l.Status
		}
		return out
	}
	want := func(got, want map[string]string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("status %v, want %v", got, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Fatalf("status %v, want %v", got, want)
			}
		}
	}

	NoteClaudeLimits("st@example.com", []ClaudeLimit{
		{Kind: "five_hour", Used: 0.81, ResetsAt: five, Status: "allowed_warning"},
		{Kind: "seven_day", Used: 0.07, ResetsAt: week, Status: "allowed"},
	})
	want(status(), map[string]string{"five_hour": "allowed_warning", "seven_day": "allowed"})

	// a telling of the 5-hour window alone leaves the week's as it was;
	// one that says no status, or one Claude Code takes none of, has none
	NoteClaudeLimits("st@example.com", []ClaudeLimit{{Kind: "five_hour", Used: 0.83, ResetsAt: five}})
	want(status(), map[string]string{"five_hour": "", "seven_day": "allowed"})
	NoteClaudeLimits("st@example.com", []ClaudeLimit{{Kind: "five_hour", Used: 0.84, ResetsAt: five, Status: "maybe"}})
	want(status(), map[string]string{"five_hour": "", "seven_day": "allowed"})
	NoteClaudeLimits("st@example.com", []ClaudeLimit{{Kind: "five_hour", Used: 1, ResetsAt: five, Status: "rejected"}})
	want(status(), map[string]string{"five_hour": "rejected", "seven_day": "allowed"})

	// a window read otherwise since (/usage) says no status told of another
	claudeUsage.Lock()
	e := claudeUsage.m["st@example.com"]
	ws := append([]QuotaWindow(nil), e.ws...)
	for i := range ws {
		if ws[i].Name == "7 days" {
			ws[i].Used = 9
		}
	}
	e.ws = ws
	claudeUsage.m["st@example.com"] = e
	claudeUsage.Unlock()
	want(status(), map[string]string{"five_hour": "rejected", "seven_day": ""})

	// a window that has renewed says nothing, its status least of all
	claudeUsage.Lock()
	e = claudeUsage.m["st@example.com"]
	ws = append([]QuotaWindow(nil), e.ws...)
	gone := time.Now().Add(-time.Minute)
	for i := range ws {
		if ws[i].Name == "5 hours" {
			ws[i].ResetsAt = &gone
		}
	}
	e.ws = ws
	claudeUsage.m["st@example.com"] = e
	claudeUsage.Unlock()
	want(status(), map[string]string{"seven_day": ""})
}
