package usage

import (
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
)

// A Codex usage record's request metadata and compaction marker survive the
// ledger, the request page and the packed log blocks; no session file is read.
func TestCodexRequestMetadataAndCompactionSurvivePackedReads(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 12, 18, 12, 0, 0, 0, time.Local))
	compacted := true
	rec := Record{
		Time: now.Add(-time.Minute), Agent: "codex", Provider: "relay", Model: "gpt-5", Requested: "gpt-5", RequestID: "gateway-codex-1",
		Input: 120, Output: 30, Status: 200,
		Session: "root-session", NativeSession: "native-root",
		Subagent: "child-thread", ParentAgent: "parent-thread",
		ResponseID: "resp-gateway-1", Compaction: &compacted,
	}
	Append(rec)

	check := func(name string, row Row) {
		t.Helper()
		if row.Session != rec.Session || row.NativeSession != rec.NativeSession ||
			row.Subagent != rec.Subagent || row.ParentAgent != rec.ParentAgent ||
			row.ResponseID != rec.ResponseID {
			t.Fatalf("%s lost Codex ids: %+v", name, row)
		}
		if row.Compaction == nil || !*row.Compaction {
			t.Fatalf("%s lost compaction: %+v", name, row)
		}
		if row.SessionRole != "unknown" {
			t.Fatalf("%s session role %q, want unknown", name, row.SessionRole)
		}
	}

	ledger := LedgerOf(Today, Filter{})
	if len(ledger.Rows) != 1 {
		t.Fatalf("ledger rows %d, want 1", len(ledger.Rows))
	}
	check("ledger", ledger.Rows[0])

	page := QueryPage(Today, Filter{}, 0, 20)
	if len(page.Rows) != 1 {
		t.Fatalf("page rows %d, want 1", len(page.Rows))
	}
	check("page", page.Rows[0])

	chunk := readLogSnapshot().blocks[0]
	if chunk.Archive == nil {
		t.Fatal("gateway log block was not packed")
	}
	read := chunk.unpack()
	if read == nil || len(read.Rows) != 1 {
		t.Fatalf("packed read %+v", read)
	}
	check("packed block", read.row(0))

	visits := 0
	Visit(time.Time{}, func(r Record) {
		if r.RequestID == rec.RequestID {
			visits++
		}
	})
	if visits != 1 {
		t.Fatalf("packed log visit saw the call %d times, want 1", visits)
	}

	// The metadata is read from the gateway call itself: no client session
	// fixture is written or read.
	if paths := sessions.CallSources(); len(paths) != 0 {
		t.Fatalf("the fixture read client session files: %+v", paths)
	}
}
