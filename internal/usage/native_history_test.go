package usage

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
)

func TestUsageDoesNotCountNativeClientHistory(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 12, 17, 12, 0, 0, 0, time.Local))
	path := filepath.Join(sessions.CodexDir(), "sessions", "2026", "12", "17", "rollout-2026-12-17T10-00-00-native.jsonl")
	writeCodexCall(t, path, "native", "native-session", `"vscode"`, "native-response", "native-model", "high", now.Add(-time.Minute), 900, 90)
	Append(Record{Time: now.Add(-30 * time.Second), Agent: "codex", Provider: "relay", Model: "gateway-model", Input: 100, Output: 10, Status: 200, ResponseID: "gateway-response"})

	page := QueryPage(Today, Filter{}, 0, 20)
	ledger := LedgerOf(Today, Filter{})
	if page.Total != 1 || page.Sum.Calls != 1 || len(page.Rows) != 1 || page.Rows[0].ResponseID != "gateway-response" {
		t.Fatalf("request page counted native client history: %+v", page)
	}
	if len(ledger.Rows) != 1 || ledger.Sum.Calls != 1 || ledger.Rows[0].ResponseID != "gateway-response" {
		t.Fatalf("ledger counted native client history: %+v", ledger)
	}
}

func TestUsageIgnoresLegacySharedClientHistory(t *testing.T) {
	settleHome(t)
	now := holdClock(t, time.Date(2026, 12, 17, 12, 0, 0, 0, time.Local))
	other := SharedDay{
		Computer: "a1b2c3d4e5f60718",
		Day:      now.Format(time.DateOnly),
		Calls: []SharedCall{
			{Record: Record{Time: now.Add(-3 * time.Minute), Agent: "codex", Provider: "relay", Model: "native-model", Input: 900, Output: 90, Status: 200, RequestID: "native"}, Source: "log"},
			{Record: Record{Time: now.Add(-2 * time.Minute), Agent: "codex", Provider: "relay", Model: "gateway-model", Input: 100, Output: 10, Status: 200, RequestID: "shared-gateway"}},
			{Record: Record{Time: now.Add(-time.Minute), Agent: "plugin", Provider: "third-party", Model: "reported-model", Input: 50, Output: 5, Status: 200, RequestID: "shared-reported"}, Source: SourceReported},
		},
	}
	if err := KeepShared(other); err != nil {
		t.Fatal(err)
	}
	Append(Record{Time: now.Add(-30 * time.Second), Agent: "claude", Provider: "relay", Model: "gateway-model", Input: 25, Output: 5, Status: 200, RequestID: "local-gateway"})

	page := QueryPage(All, Filter{}, 0, 20)
	if page.Total != 3 || page.Sum.Calls != 3 || page.Through.Calls != 2 || page.Reported.Calls != 1 {
		t.Fatalf("page counted legacy local history: %+v", page)
	}
	if len(page.Rows) != 3 {
		t.Fatalf("page rows: %+v", page.Rows)
	}
	for _, row := range page.Rows {
		if row.RequestID == "native" {
			t.Fatalf("legacy local history remained visible: %+v", page.Rows)
		}
	}
	if got := QueryPage(All, Filter{Through: SourceGateway}, 0, 20); got.Total != 2 {
		t.Fatalf("gateway filter counted %d rows, want 2", got.Total)
	}
	if got := QueryPage(All, Filter{Through: SourceReported}, 0, 20); got.Total != 1 {
		t.Fatalf("reported filter counted %d rows, want 1", got.Total)
	}
	if ledger := LedgerOf(All, Filter{}); len(ledger.Rows) != 3 || ledger.Sum.Calls != 3 {
		t.Fatalf("ledger counted legacy local history: %+v", ledger)
	}
	var heatCalls int
	for _, day := range HeatmapOf(Filter{}).Days {
		heatCalls += day.Calls
	}
	if heatCalls != 3 {
		t.Fatalf("heatmap counted %d calls, want 3", heatCalls)
	}
	shared, ok := readShared(sharedFile(other.Computer, other.Day))
	if !ok || len(shared.Calls) != 2 {
		t.Fatalf("shared history still contains legacy local rows: %+v, readable %v", shared.Calls, ok)
	}
}
