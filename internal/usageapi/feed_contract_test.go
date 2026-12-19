package usageapi

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/testenv"
	"github.com/yetone/magpie/internal/usage"
)

// A plugin-reported call is a feed row of its own. Its ids are the ones
// the reporter supplied, and no session-file-only id is invented for it.
func TestFeedReportsTheReportedRowsOriginalIDs(t *testing.T) {
	testenv.SetHome(t, t.TempDir())
	usage.ResetFeedForTest()
	t.Cleanup(usage.ResetFeedForTest)
	now := time.Now().Truncate(time.Second)
	usage.Append(usage.Record{
		Time: now.Add(-time.Minute), Agent: "cursor", Provider: "cursor", Model: "claude",
		RequestID: "cursor:ev-1", ResponseID: "resp-client-1", Session: "conv-1",
		NativeSession: "native-conv-1", Input: 10, Output: 2, Status: 200,
		Source: usage.SourceReported,
	})

	result, err := Feed(usage.FeedStart, usage.Filter{}, 20, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Rows) != 1 || len(result.Deleted) != 0 {
		t.Fatalf("feed rows %+v, deleted %+v", result.Rows, result.Deleted)
	}
	row := result.Rows[0]
	if row.Origin != "reported" {
		t.Errorf("origin %q, want reported", row.Origin)
	}
	if row.Granularity() != "request" {
		t.Errorf("granularity %q, want request", row.Granularity())
	}
	if row.Originals.RequestID != "cursor:ev-1" {
		t.Errorf("request id %q", row.Originals.RequestID)
	}
	if row.Originals.SessionID != "conv-1" || row.Originals.NativeSessionID != "native-conv-1" {
		t.Errorf("session ids %+v", row.Originals)
	}
	if row.Originals.ClientResponseID != "resp-client-1" {
		t.Errorf("client response id %q", row.Originals.ClientResponseID)
	}
	if row.Originals.ResponseID != "" || row.Originals.MessageID != "" {
		t.Errorf("legacy session-file ids are filled: %+v", row.Originals)
	}
	encoded, err := json.Marshal(row.Originals)
	if err != nil {
		t.Fatal(err)
	}
	var originalIDs map[string]any
	if err := json.Unmarshal(encoded, &originalIDs); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"response_id", "message_id"} {
		if _, ok := originalIDs[key]; ok {
			t.Errorf("legacy field %q is still serialized: %s", key, encoded)
		}
	}
}
