package usage

import (
	"slices"
	"testing"
	"time"
)

func sum(xs []int) (n int) {
	for _, x := range xs {
		n += x
	}
	return n
}

func TestMCPActivity(t *testing.T) {
	reportedHome(t)
	for _, zone := range []string{"UTC", "Asia/Shanghai", "America/Los_Angeles"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		reportedHome(t)
		now := time.Date(2026, 11, 3, 15, 30, 0, 0, loc)
		call := func(ago time.Duration, server, tool, agent string, ms int64, failed string) {
			Append(Record{Time: now.Add(-ago), Agent: agent, Operation: "execute_tool", Requested: tool, Host: server,
				Millis: ms, Error: failed, Endpoint: "/mcp/magpie/hub/claude", Kind: KindMCP, Source: SourceMCP})
		}
		call(time.Minute, "github", "github__create_issue", "claude", 100, "")
		call(2*time.Minute, "github", "github__create_issue", "claude", 300, "")
		call(3*time.Minute, "github", "github__list_issues", "codex", 50, "")
		call(2*time.Hour, "github", "github__create_issue", "codex", 900, "it didn't answer")
		call(3*time.Hour, "github", "github__create_issue", "claude", 700, "it didn't answer")
		call(4*time.Hour, "github", "github__list_issues", "claude", 20, "401 bad token")
		call(26*time.Hour, "image-studio", "draw_picture", "claude", 9000, "")
		call(8*24*time.Hour, "github", "github__create_issue", "claude", 100, "")
		call(9*24*time.Hour, "github", "github__create_issue", "claude", 100, "gone")
		Append(Record{Time: now.Add(-time.Minute), Agent: "claude", Provider: "openai", Model: "gpt-5", Requested: "gpt-5", Status: 200, Millis: 10})
		Append(Record{Time: now.Add(-time.Minute), Agent: "magpie", Provider: "openai", Model: "gpt-5", Source: SourceProbe, Kind: "test"})
		call(-time.Hour, "github", "github__create_issue", "claude", 1, "")

		a := MCPActivityOf("7d", now)
		if a.Period != "7d" || a.Bucket != "day" || len(a.Starts) != 7 || a.Calls != 7 || a.Failed != 3 || a.PrevCalls != 2 || a.PrevFailed != 1 {
			t.Fatalf("%s: week %+v", zone, a)
		}
		if a.Starts[6] != time.Date(2026, 11, 3, 0, 0, 0, 0, loc) || a.Starts[0] != time.Date(2026, 10, 28, 0, 0, 0, 0, loc) {
			t.Fatalf("%s: starts %v", zone, a.Starts)
		}
		if a.P50 != 300 || a.P95 != 9000 {
			t.Fatalf("%s: p50 %d p95 %d", zone, a.P50, a.P95)
		}
		if len(a.Servers) != 2 || a.Servers[0].Name != "github" || a.Servers[0].Calls != 6 || a.Servers[0].Failed != 3 || a.Servers[1].Name != "image-studio" {
			t.Fatalf("%s: servers %+v", zone, a.Servers)
		}
		gh := a.Servers[0]
		if len(gh.Tools) != 2 || gh.Tools[0].Name != "create_issue" || gh.Tools[0].Calls != 4 || gh.Tools[0].Failed != 2 ||
			gh.Tools[0].LastError != "it didn't answer" || !gh.Tools[0].LastErrorAt.Equal(now.Add(-2*time.Hour)) || gh.Tools[1].Name != "list_issues" || gh.Tools[1].LastError != "401 bad token" {
			t.Fatalf("%s: tools %+v", zone, gh.Tools)
		}
		if gh.Tools[0].P50 != 300 || gh.Tools[0].P95 != 900 || !gh.Last.Equal(now.Add(-time.Minute)) {
			t.Fatalf("%s: create_issue %+v", zone, gh.Tools[0])
		}
		if gh.Series[6] != 6 || gh.FailedSeries[6] != 3 || a.Servers[1].Series[5] != 1 || sum(a.Series) != 7 {
			t.Fatalf("%s: series %v %v %v", zone, gh.Series, gh.FailedSeries, a.Servers[1].Series)
		}
		if len(a.Agents) != 2 || a.Agents[0].Agent != "claude" || a.Agents[0].Calls != 5 || a.Agents[0].Failed != 2 || a.Agents[1].Failed != 1 {
			t.Fatalf("%s: agents %+v", zone, a.Agents)
		}
		f := a.Failures
		if len(f) != 2 || f[0].Tool != "create_issue" || f[0].Server != "github" || f[0].Error != "it didn't answer" || f[0].Count != 2 ||
			!f[0].Last.Equal(now.Add(-2*time.Hour)) || len(f[0].Calls) != 2 || f[0].Calls[0].Agent != "codex" || f[0].Calls[0].Millis != 900 ||
			f[0].Calls[1].Agent != "claude" || !f[0].Calls[1].Time.Equal(now.Add(-3*time.Hour)) ||
			f[1].Tool != "list_issues" || f[1].Error != "401 bad token" || f[1].Count != 1 {
			t.Fatalf("%s: failures %+v", zone, f)
		}

		d := MCPActivityOf("24h", now)
		if d.Bucket != "hour" || len(d.Starts) != 24 || d.Calls != 6 || d.PrevCalls != 1 || !d.Until.Equal(time.Date(2026, 11, 3, 16, 0, 0, 0, loc)) {
			t.Fatalf("%s: day %+v", zone, d)
		}
		if d.Series[23] != 3 || d.Series[21] != 1 || d.FailedSeries[21] != 1 || d.FailedSeries[20] != 1 || d.FailedSeries[19] != 1 {
			t.Fatalf("%s: hours %v", zone, d.Series)
		}
		if m := MCPActivityOf("30d", now); len(m.Starts) != 30 || m.Calls != 9 || m.Failed != 4 {
			t.Fatalf("%s: month %+v", zone, m.MCPStats)
		}
		if x := MCPActivityOf("nonsense", now); x.Period != "7d" {
			t.Fatalf("%s: unknown period read as %q", zone, x.Period)
		}
	}
}

func TestMCPActivityEmpty(t *testing.T) {
	reportedHome(t)
	a := MCPActivityOf("24h", time.Now())
	if a.Calls != 0 || a.Servers == nil || a.Agents == nil || a.Failures == nil || len(a.Series) != 24 {
		t.Fatalf("%+v", a)
	}
}

func TestMCPFailuresByMessage(t *testing.T) {
	reportedHome(t)
	now := time.Date(2026, 11, 3, 15, 30, 0, 0, time.UTC)
	fail := func(ago time.Duration, tool, msg string) {
		Append(Record{Time: now.Add(-ago), Agent: "claude", Operation: "execute_tool", Requested: "github__" + tool, Host: "github",
			Millis: int64(ago / time.Minute), Error: msg, Kind: KindMCP, Source: SourceMCP})
	}
	for i := range 10 {
		fail(time.Duration(i+1)*time.Minute, "create_issue", "422 title is too long")
	}
	fail(30*time.Minute, "create_issue", "401 bad token")
	for i := range 25 {
		fail(time.Duration(i+2)*time.Hour, "tool"+string(rune('a'+i)), "busy")
	}
	f := MCPActivityOf("7d", now).Failures
	if len(f) != mcpFailuresKept {
		t.Fatalf("%d failures kept, want %d", len(f), mcpFailuresKept)
	}
	if f[0].Error != "422 title is too long" || f[0].Count != 10 || len(f[0].Calls) != mcpFailedCallsKept || f[0].Calls[0].Millis != 1 || f[0].Calls[7].Millis != 8 {
		t.Fatalf("first %+v", f[0])
	}
	if f[1].Tool != "create_issue" || f[1].Error != "401 bad token" || f[1].Count != 1 {
		t.Fatalf("second %+v", f[1])
	}
	if last := f[len(f)-1]; last.Tool != "toolr" {
		t.Fatalf("last kept %+v, want the 18th failed last", last)
	}
}

func TestMCPToolName(t *testing.T) {
	for _, c := range [][3]string{
		{"github", "github__create_issue", "create_issue"},
		{"my server", "my-server__run", "run"},
		{"image-studio", "image-studio__draw_picture", "draw_picture"},
		{"github", "github__", "github__"},
		{"", "x__y", "x__y"},
	} {
		if got := mcpToolName(c[0], c[1]); got != c[2] {
			t.Errorf("mcpToolName(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestMCPCallRowsListedNotCounted(t *testing.T) {
	reportedHome(t)
	spy := &ledgerSpy{}
	t.Cleanup(Observe(spy))
	now := time.Now().Add(-time.Hour)
	Append(Record{Time: now, Agent: "claude", Provider: "openai", Model: "gpt-image-2", Requested: "gpt-image-2", Operation: "generate_content", Endpoint: "/v1/images/generations", Status: 200, Millis: 9000})
	Append(Record{Time: now.Add(time.Second), Agent: "claude", Operation: "execute_tool", Requested: "image-studio__draw_picture",
		Host: "image-studio", Millis: 9100, Endpoint: "/mcp/magpie/hub/claude", Kind: KindMCP, Source: SourceMCP})
	Append(Record{Time: now.Add(2 * time.Second), Agent: "claude", Operation: "execute_tool", Requested: "github__create_issue",
		Host: "github", Millis: 40, Error: "it didn't answer", Endpoint: "/mcp/magpie/hub/claude", Kind: KindMCP, Source: SourceMCP})

	page := QueryPage(All, Filter{}, 0, 50)
	if page.Total != 3 || len(page.Rows) != 3 {
		t.Fatalf("total %d, %d rows: %+v", page.Total, len(page.Rows), page.Rows)
	}
	hub, image := page.Rows[0], page.Rows[1]
	if hub.Source != SourceMCP || !hub.IsProbe() || hub.Requested != "github__create_issue" || hub.Host != "github" || !hub.Failed() || hub.Provider != "" {
		t.Fatalf("hub row %+v", hub)
	}
	if image.Source != SourceMCP || image.Requested != "image-studio__draw_picture" || image.Provider != "" || image.Model != "" ||
		image.Host != "image-studio" || image.Millis != 9100 || image.Failed() || image.Endpoint != "/mcp/magpie/hub/claude" {
		t.Fatalf("image row %+v", image)
	}
	if page.Sum.Calls != 1 || page.Sum.Errors != 0 || page.Through.Calls != 1 {
		t.Fatalf("sum %+v through %+v", page.Sum, page.Through)
	}
	if !slices.Contains(page.Purposes, "kind:mcp") || PurposeOf(KindMCP) != "kind:mcp" || PurposeKinds()[KindMCP].Name != "MCP tool" {
		t.Fatalf("purposes %v", page.Purposes)
	}
	for dim, shares := range page.By {
		for _, s := range shares {
			if s.ID == "image-studio__draw_picture" || s.ID == "github__create_issue" || (dim == "provider" && s.Calls != 1) {
				t.Fatalf("%s counts a tool call: %+v", dim, shares)
			}
		}
	}
	if s := Summarize(All); s.Calls != 1 || s.Errors != 0 {
		t.Fatalf("summary %+v", s.Totals)
	}
	if rs := Load(time.Time{}); len(rs) != 1 {
		t.Fatalf("Load %+v", rs)
	}
	if len(spy.rows) != 1 || spy.rows[0].IsProbe() {
		t.Fatalf("observer saw %+v", spy.rows)
	}
	p := QueryPage(All, Filter{Purpose: "kind:mcp"}, 0, 50)
	if p.Total != 2 || p.Sum.Calls != 0 || p.Rows[0].Source != SourceMCP || p.Rows[1].Source != SourceMCP {
		t.Fatalf("purpose filter: total %d sum %+v rows %+v", p.Total, p.Sum, p.Rows)
	}
	if hosts := readLogSnapshot().hosts; hosts["image-studio"] != "" || hosts["github"] != "" {
		t.Fatalf("hosts %v", hosts)
	}
}

func TestMCPToolCallsCounted(t *testing.T) {
	reportedHome(t)
	y, m, d := time.Now().Date()
	now := holdClock(t, time.Date(y, m, d, 12, 0, 0, 0, time.Local))
	call := func(at time.Time, agent, server, tool, failed string) {
		Append(Record{Time: at, Agent: agent, Operation: "execute_tool", Requested: tool, Host: server, Millis: 30, Error: failed,
			Endpoint: "/mcp/magpie/hub/" + agent, Kind: KindMCP, Source: SourceMCP})
	}
	day := 24 * time.Hour
	for i := range 6 {
		call(now.Add(-4*day+time.Duration(i)*time.Hour), "claude", "github", "create_issue", "")
	}
	call(now.Add(-2*day), "claude", "github", "create_issue", "it didn't answer")
	call(now.Add(-time.Hour), "claude", "fetch", "fetch", "")
	call(now.Add(-time.Minute), "codex", "fetch", "fetch", "")
	Append(Record{Time: now.Add(-time.Minute), Agent: "claude", Provider: "openai", Model: "gpt-5", Requested: "gpt-5", Status: 200, Input: 10, Output: 5})

	p := QueryPage(All, Filter{Purpose: "kind:mcp"}, 0, 50)
	if len(p.Tools) != 2 {
		t.Fatalf("tools %+v", p.Tools)
	}
	gh, fetch := p.Tools[0], p.Tools[1]
	if gh.Server != "github" || gh.Tool != "create_issue" || gh.Calls != 7 || gh.Failed != 1 || !gh.Last.Equal(now.Add(-2*day)) {
		t.Errorf("github %+v", gh)
	}
	if d := gh.PerDay; d < 7/4.01 || d > 7/3.99 {
		t.Errorf("github is called %v a day, want 7 over 4 days", d)
	}
	if fetch.Server != "fetch" || fetch.Tool != "fetch" || fetch.Calls != 2 || fetch.Failed != 0 || fetch.PerDay != 2 {
		t.Errorf("fetch %+v (called within the day: 2 a day)", fetch)
	}

	p = QueryPage(All, Filter{Purpose: "kind:mcp", Agent: "codex"}, 0, 50)
	if len(p.Tools) != 1 || p.Tools[0].Tool != "fetch" || p.Tools[0].Calls != 1 {
		t.Errorf("codex's tools %+v", p.Tools)
	}
	p = QueryPage(All, Filter{Purpose: "kind:mcp", Day: now.Add(-2 * day).Format(time.DateOnly)}, 0, 50)
	if len(p.Tools) != 1 || p.Tools[0].Calls != 1 || p.Tools[0].Failed != 1 || p.Tools[0].PerDay != 1 {
		t.Errorf("the day's tools %+v", p.Tools)
	}
	p = QueryPage(Today, Filter{Purpose: "kind:mcp"}, 0, 50)
	if len(p.Tools) != 1 || p.Tools[0].Tool != "fetch" || p.Tools[0].Calls != 2 {
		t.Errorf("the last day's tools %+v", p.Tools)
	}
	if p := QueryPage(All, Filter{}, 0, 50); p.Tools != nil {
		t.Errorf("the page of every purpose counts tools: %+v", p.Tools)
	}
}
