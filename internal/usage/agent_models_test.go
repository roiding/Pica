package usage

import (
	"reflect"
	"testing"
	"time"
)

// A page's AgentModels are, for each agent, what the same page with that
// agent picked has as its By["modelAt"]: a day's card reads them off the
// day's own page instead of building a page of each agent (WaiooT on X).
func TestAgentModelsAreEachAgentsPage(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 11, 15, 12, 0, 0, 0, time.Local))
	for i, r := range []Record{
		{Agent: "claude", Provider: "anthropic", Model: "claude-x", Input: 50, Output: 5, Status: 200},
		{Agent: "claude", Provider: "relay", Model: "claude-x", Input: 40, Output: 4, Status: 200},
		{Agent: "claude", Provider: "anthropic", Model: "claude-y", Input: 30, Output: 3, Status: 200},
		{Agent: "codex", Provider: "openai", Model: "gpt-z", Input: 20, Output: 2, Status: 200},
		{Agent: "plugin-agent", Provider: "relay", Model: "gpt-r", Input: 15, Output: 2, Status: 200, Source: SourceReported, RequestID: "reported-agent-model"},
		// yesterday's, which a page of today leaves out
		{Agent: "claude", Provider: "anthropic", Model: "claude-old", Input: 8, Output: 8, Time: now.AddDate(0, 0, -1), Status: 200},
		{Agent: "codex", Provider: "openai", Model: "gpt-old", Input: 9, Output: 9, Time: now.AddDate(0, 0, -1), Status: 200},
	} {
		if r.Time.IsZero() {
			r.Time = now.Add(-time.Duration(i+1) * time.Minute)
		}
		Append(r)
	}
	today := Filter{Day: now.Format(time.DateOnly), Zone: time.Local}
	yesterday := Filter{Day: now.AddDate(0, 0, -1).Format(time.DateOnly), Zone: time.Local}
	for _, c := range []struct {
		name     string
		filter   Filter
		reported int
	}{
		{name: "week", filter: Filter{}, reported: 1},
		{name: "today", filter: today, reported: 1},
		{name: "yesterday", filter: yesterday, reported: 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			page := QueryPage(Week, c.filter, 0, 1)
			if len(page.By["agent"]) < 1 {
				t.Fatalf("agents %+v", page.By["agent"])
			}
			if page.Reported.Calls != c.reported {
				t.Fatalf("reported calls %d, want %d", page.Reported.Calls, c.reported)
			}
			seenReported := false
			for _, a := range page.By["agent"] {
				if a.ID == "" {
					continue
				}
				if a.ID == "plugin-agent" {
					seenReported = true
				}
				af := c.filter
				af.Agent = a.ID
				want := QueryPage(Week, af, 0, 1).By["modelAt"]
				if got := page.AgentModels[a.ID]; !reflect.DeepEqual(got, want) {
					t.Errorf("%+v: %s's models %+v, its own page's %+v", c.filter, a.ID, got, want)
				}
			}
			if c.reported > 0 && !seenReported {
				t.Fatalf("reported agent missing from agents: %+v", page.By["agent"])
			}
		})
	}
}
