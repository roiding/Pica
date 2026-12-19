package usage

import (
	"testing"
	"time"
)

func TestGatewayRowKeepsSubagentRelationship(t *testing.T) {
	c := &rowChunk{}
	c.add(Row{Record: Record{Time: time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC), Agent: "claude", Session: "conv-1", Subagent: "a1", ParentAgent: "a0"}}, "request-1", 1, false)
	for _, chunk := range []*rowChunk{c, c.pack().unpack()} {
		if r := chunk.row(0); r.Subagent != "a1" || r.ParentAgent != "a0" || r.Session != "conv-1" || chunk.Strings[chunk.text(&chunk.Rows[0], rowMsg)] != "request-1" {
			t.Fatalf("read back: %+v", r)
		}
	}
}

func TestGatewayCodexRecordKeepsMetadata(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 12, 18, 12, 0, 0, 0, time.Local))
	rec := Record{
		Time: now.Add(-time.Minute), Agent: "codex", Provider: "relay", Model: "gpt-5", Requested: "gpt-5",
		Input: 120, Output: 30, Status: 200,
		Session: "root-session", NativeSession: "native-root",
		Subagent: "child-thread", ParentAgent: "parent-thread",
		Effort: "high", Kind: "compact", ResponseID: "resp-1",
	}
	Append(rec)
	check := func(name string, row Row) {
		t.Helper()
		if row.Session != rec.Session || row.NativeSession != rec.NativeSession ||
			row.Subagent != rec.Subagent || row.ParentAgent != rec.ParentAgent ||
			row.Effort != rec.Effort || row.Kind != rec.Kind {
			t.Fatalf("%s lost gateway Codex metadata: %+v", name, row)
		}
	}
	page := QueryPage(Today, Filter{}, 0, 20)
	if page.Total != 1 || len(page.Rows) != 1 {
		t.Fatalf("page rows = %d/%d, want 1", page.Total, len(page.Rows))
	}
	check("page", page.Rows[0])
	ledger := LedgerOf(Today, Filter{})
	if len(ledger.Rows) != 1 || ledger.Sum.Calls != 1 {
		t.Fatalf("ledger rows = %d/%d, want 1", len(ledger.Rows), ledger.Sum.Calls)
	}
	check("ledger", ledger.Rows[0])
}
