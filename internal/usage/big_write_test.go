package usage

import (
	"testing"
	"time"
)

// recih on X (#6199): a page's cache totals hide one request that wrote a
// whole conversation again behind many that read it. The page names the
// largest write, and the request to jump to, on both paths that build it.
func TestRequestPageBigWrite(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 9, 30, 12, 0, 0, 0, time.Local))
	at := now.Add(-time.Hour)
	recs := []Record{
		{Time: at, Agent: "claude", Provider: "p", Model: "m", RouteID: 11, CacheWrite: 900, CacheRead: 50000, Status: 200},
		{Time: at.Add(time.Minute), Agent: "claude", Provider: "p", Model: "m", RouteID: 12, CacheWrite: 108546, CacheRead: 11541, Output: 197, Status: 200, Kind: KindAgentSummary + InferredSuffix},
		{Time: at.Add(2 * time.Minute), Agent: "claude", Provider: "p", Model: "m", RouteID: 13, CacheWrite: 400, Status: 200},
		// turned away: counted nowhere
		{Time: at.Add(3 * time.Minute), Agent: "claude", Provider: "p", Model: "m", RouteID: 14, CacheWrite: 999999, Rejected: true, Status: 400},
		// reported directly by a plugin: no gateway request to jump to
		{Time: at.Add(4 * time.Minute), Agent: "plugin-agent", Provider: "p", Model: "reported", CacheWrite: 5000000, Status: 200, Source: SourceReported, RequestID: "reported-big"},
	}
	rows, sum, agents, providers := ledgerWith(All.Since(now), Filter{}, recs)
	all := Ledgered{rows, sum, agents, providers}
	gateway := &rowChunk{}
	for i, row := range rows {
		gateway.add(row, "", int64(i), false)
	}
	want := BigWrite{N: 108546, RouteID: 12, At: recs[1].Time, Model: "m"}
	for name, filter := range map[string]Filter{
		"all":         {},
		"no matching": {Query: "no such request"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, page := range map[string]RequestPage{
				"streamed": buildRequestPage(All, filter, 0, 100, gateway, nil),
				"ledger":   pageFromLedger(All, filter, 0, 100, all),
			} {
				if filter.Query != "" {
					if page.Big != (BigWrite{}) {
						t.Errorf("no rows kept, largest write %+v", page.Big)
					}
					continue
				}
				if page.Big.N != want.N || page.Big.RouteID != want.RouteID || page.Big.Model != want.Model {
					t.Errorf("largest write %+v, want %+v", page.Big, want)
				}
			}
		})
	}
}

func TestInferredKindsShareThePurposeOfTheirKind(t *testing.T) {
	for _, kind := range []string{KindAgentSummary, KindAutoMode} {
		if PurposeOf(kind+InferredSuffix) != PurposeOf(kind) || PurposeOf(kind) != "kind:"+kind {
			t.Errorf("%s: purposes %q, %q", kind, PurposeOf(kind), PurposeOf(kind+InferredSuffix))
		}
		if purposeKinds[kind+InferredSuffix].Name != purposeKinds[kind].Name+" (inferred)" {
			t.Errorf("%s: inferred name %q", kind, purposeKinds[kind+InferredSuffix].Name)
		}
	}
}
