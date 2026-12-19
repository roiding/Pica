package usageapi

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/testenv"
	"github.com/yetone/magpie/internal/usage"
)

// Pica counts gateway calls and calls reported by plugins apart. The old
// session-file "direct" total and agy's signed-in annotation are gone.
func TestLedgerJSONSplitsGatewayAndReportedOnly(t *testing.T) {
	home := t.TempDir()
	testenv.SetHome(t, home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	now := time.Now().Truncate(time.Second)
	usage.Append(usage.Record{
		Time: now.Add(-2 * time.Minute), Agent: "claude", Provider: "relay", Model: "gateway-model",
		RequestID: "gateway-1", Input: 10, Output: 2, Status: 200,
	})
	usage.Append(usage.Record{
		Time: now.Add(-time.Minute), Agent: "plugin-agent", Provider: "third-party", Model: "reported-model",
		RequestID: "reported-1", Input: 5, Output: 1, Status: 200, Source: usage.SourceReported,
	})

	page := LedgerPage(usage.All, usage.Filter{}, 0, 20)
	if page.Total != 2 || page.Through.Calls != 1 || page.Reported.Calls != 1 {
		t.Fatalf("total %d, through %+v, reported %+v", page.Total, page.Through, page.Reported)
	}

	b, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Through  *usage.Totals `json:"through"`
		Reported *usage.Totals `json:"reported"`
		Rows     []struct {
			Source   string `json:"source"`
			SignedIn any    `json:"signed_in"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.Through == nil || got.Through.Calls != 1 || got.Reported == nil || got.Reported.Calls != 1 {
		t.Fatalf("source totals in %s", b)
	}
	for _, row := range got.Rows {
		if row.SignedIn != nil {
			t.Fatalf("a ledger row still says signed_in: %s", b)
		}
	}
	var top map[string]any
	if err := json.Unmarshal(b, &top); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"direct", "signed_in"} {
		if _, ok := top[field]; ok {
			t.Fatalf("ledger still has %s: %s", field, b)
		}
	}
}
