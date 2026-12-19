package usage

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

func TestKimiCodeProviderCostInLedger(t *testing.T) {
	sessionHome(t)
	b, err := os.ReadFile(filepath.Join("..", "provider", "testdata", "kimi_code_catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(catalog.CachePath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalog.CachePath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	catalog.Reset()
	t.Cleanup(catalog.Reset)
	for _, id := range []string{"kimi-code-cn", "moonshot"} {
		p, err := provider.FromPreset(id)
		if err != nil {
			t.Fatal(err)
		}
		p.Key = "sk-test"
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	in, out, cached := 240_000, 78_400, 10_000_000
	k3 := (float64(in)*3 + float64(out)*15 + float64(cached)*0.3) / 1e6
	k31 := (float64(in)*2 + float64(out)*10 + float64(cached)*0.2) / 1e6
	calls := []struct {
		provider string
		model    string
		priced   bool
		cost     float64
	}{
		{"kimi-code-cn", "k3", true, k3},
		{"kimi-code-cn", "k3.1-pro", true, k31},
		{"kimi-code-cn", "kimi-for-coding", false, 0},
		{"moonshot", "kimi-k3", true, k3},
	}
	now := holdClock(t, time.Date(2026, 12, 15, 12, 0, 0, 0, time.Local))
	for index, call := range calls {
		Append(Record{
			Time:      now.Add(-time.Duration(len(calls)-index) * time.Minute),
			Agent:     "claude-code",
			Provider:  call.provider,
			Model:     call.model,
			Input:     in,
			Output:    out,
			CacheRead: cached,
			Status:    200,
		})
	}
	rows, total, _ := Ledger(Month, Filter{})
	if len(rows) != len(calls) {
		t.Fatalf("ledger rows %d, want %d", len(rows), len(calls))
	}
	for index, call := range calls {
		row := rows[len(calls)-1-index]
		if row.Model != call.model || row.Priced != call.priced || math.Abs(row.Cost-call.cost) > 1e-9 {
			t.Errorf("%s/%s: priced=%v cost=%v, want %v %v", call.provider, call.model, row.Priced, row.Cost, call.priced, call.cost)
		}
	}
	wantCost := 2*k3 + k31
	if summary := Summarize(Month); summary.Unpriced != 1 || math.Abs(summary.Cost-wantCost) > 1e-9 || math.Abs(total.Cost-wantCost) > 1e-9 {
		t.Fatalf("summary cost=%v unpriced=%d ledger=%v, want %v and 1", summary.Cost, summary.Unpriced, total.Cost, wantCost)
	}
}
