package usage

import (
	"slices"
	"testing"
	"time"
)

// Each web search a provider's model runs with its own tool is a row of the
// request log, picked by the Web search purpose, and counted nowhere: its
// tokens belong to the request's own row.
func TestNativeSearchRowsListedNotCounted(t *testing.T) {
	reportedHome(t)
	spy := &ledgerSpy{}
	t.Cleanup(Observe(spy))
	now := time.Now().Add(-time.Hour)
	Append(Record{Time: now, Agent: "claude", Provider: "openai", Host: "api.openai.com", Model: "gpt-5-mini", Requested: "gpt-5-mini", Status: 200, Millis: 3000})
	Append(Record{Time: now.Add(time.Second), Agent: "claude", Provider: "deepseek", Host: "api.deepseek.com", Model: "deepseek-flash", Requested: "deepseek-flash",
		Millis: 800, Status: 200, Kind: "web_search", Source: SourceSearch})
	Append(Record{Time: now.Add(2 * time.Second), Agent: "claude", Provider: "deepseek", Host: "api.deepseek.com", Model: "deepseek-flash", Requested: "deepseek-flash",
		Error: "rate limited", Kind: "web_search", Source: SourceSearch})

	page := QueryPage(All, Filter{}, 0, 50)
	if page.Total != 3 || len(page.Rows) != 3 {
		t.Fatalf("total %d, %d rows: %+v", page.Total, len(page.Rows), page.Rows)
	}
	failed, found := page.Rows[0], page.Rows[1]
	if found.Source != SourceSearch || !found.IsProbe() || found.Provider != "deepseek" || found.Model != "deepseek-flash" ||
		found.Requested != "deepseek-flash" || found.Failed() || found.Millis != 800 {
		t.Fatalf("native search row %+v", found)
	}
	if failed.Source != SourceSearch || !failed.Failed() {
		t.Fatalf("failed native search row %+v", failed)
	}
	if page.Sum.Calls != 1 || page.Sum.Errors != 0 || page.Through.Calls != 1 {
		t.Fatalf("sum %+v through %+v", page.Sum, page.Through)
	}
	for dim, shares := range page.By {
		for _, s := range shares {
			if s.ID == "deepseek" && dim == "provider" && s.Calls != 1 {
				t.Fatalf("native search counted as a provider call: %s %+v", dim, shares)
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
	p := QueryPage(All, Filter{Purpose: PurposeOf("web_search")}, 0, 50)
	if p.Total != 2 || p.Sum.Calls != 0 {
		t.Fatalf("purpose filter: total %d sum %+v", p.Total, p.Sum)
	}
}

// A provider's own web search gives the purpose list Web search, and that
// purpose picks its row.
func TestSearchRowsListTheirPurpose(t *testing.T) {
	reportedHome(t)
	now := time.Now().Add(-time.Hour)
	Append(Record{Time: now, Agent: "claude", Provider: "deepseek", Host: "api.deepseek.com", Model: "deepseek-flash", Requested: "deepseek-flash", Status: 200, Millis: 3000})
	Append(Record{Time: now, Agent: "claude", Provider: "deepseek", Host: "api.deepseek.com", Model: "deepseek-flash", Requested: "deepseek-flash",
		Status: 200, Kind: "web_search", Source: SourceSearch})
	page := QueryPage(All, Filter{}, 0, 50)
	if !slices.Contains(page.Purposes, PurposeOf("web_search")) {
		t.Fatalf("purposes %v", page.Purposes)
	}
	p := QueryPage(All, Filter{Purpose: PurposeOf("web_search")}, 0, 50)
	if p.Total != 1 || p.Rows[0].Source != SourceSearch || p.Sum.Calls != 0 {
		t.Fatalf("purpose filter: total %d rows %+v sum %+v", p.Total, p.Rows, p.Sum)
	}
}
