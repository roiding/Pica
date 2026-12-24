package provider

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/settings"
)

func picaPeakSchedule() *catalog.PeakSchedule {
	return &catalog.PeakSchedule{
		Multiplier: 3,
		Timezone:   "UTC",
		Windows: []catalog.PeakWindow{
			{Days: []string{"mon", "tue", "wed", "thu", "fri"}, Start: "01:00", End: "04:00"},
			{Days: []string{"mon", "tue", "wed", "thu", "fri"}, Start: "06:00", End: "10:00"},
		},
		ExcludeDates: []string{"2026-10-29"},
	}
}

func picaPluginProvider(id string, models ...plugin.Model) Provider {
	pp := &plugin.Provider{ID: id, Models: models}
	return Provider{ID: id, Chat: pluginBase + id + "/v1", Account: &Account{Agent: "plugin", plugin: pp}}
}

// A plugin's explicit peak metadata is applied to its own price, a price the
// user set and a maker's price; no metadata stays flat.
func TestPicaPluginExplicitPeakPricing(t *testing.T) {
	p := picaPluginProvider("peakco",
		plugin.Model{ID: "peak-model", Cost: &plugin.Cost{Input: 1, Output: 2}, Peak: picaPeakSchedule()},
		plugin.Model{ID: "flat-model", Cost: &plugin.Cost{Input: 1, Output: 2}},
	)
	peak := time.Date(2026, 11, 5, 2, 0, 0, 0, time.UTC) // Thursday
	off := time.Date(2026, 11, 5, 11, 0, 0, 0, time.UTC)
	excluded := time.Date(2026, 10, 29, 2, 0, 0, 0, time.UTC) // Thursday in ExcludeDates
	price := func(s settings.Settings, model string) catalog.Price {
		t.Helper()
		pr, ok := priceOf(s, p, true, model, time.Time{})
		if !ok {
			t.Fatalf("%s: unpriced", model)
		}
		return pr
	}

	pr := price(settings.Settings{}, "peak-model")
	if pr.Peak != "" || pr.PeakSchedule == nil || pr.PeakSchedule.Multiplier != 3 {
		t.Fatalf("peak-model price = %+v", pr)
	}
	if got := pr.In(peak); got.Input != 3 || got.Output != 6 || got.PeakSchedule != nil {
		t.Fatalf("peak-model at peak = %+v", got)
	}
	if got := pr.In(off); got.Input != 1 || got.Output != 2 {
		t.Fatalf("peak-model off peak = %+v", got)
	}
	if got := pr.In(excluded); got.Input != 1 || got.Output != 2 {
		t.Fatalf("peak-model on excluded date = %+v", got)
	}

	in, out := 0.5, 1.0
	user := settings.Settings{ModelPrices: map[string]settings.ModelPrice{
		"peakco/peak-model": {Input: &in, Output: &out, CacheRead: new(float64), CacheWrite: new(float64)},
	}}
	if got := price(user, "peak-model").In(peak); got.Input != 1.5 || got.Output != 3 {
		t.Fatalf("user price at peak = %+v", got)
	}

	flat := price(settings.Settings{}, "flat-model")
	if flat.Peak != "" || flat.PeakSchedule != nil {
		t.Fatalf("flat-model price = %+v", flat)
	}
	if got := flat.In(peak); got.Input != 1 || got.Output != 2 {
		t.Fatalf("flat-model at peak = %+v", got)
	}
}

// Plugin providers never use the built-in vendor, URL or model-id peak rules,
// and a plugin with no explicit metadata does not fall back to the maker's
// DeepSeek hours. A non-plugin provider keeps its existing rule.
func TestPicaPluginPeakNoHardcodedFallback(t *testing.T) {
	useDeepSeekCatalog(t)
	peak := time.Date(2026, 11, 5, 2, 0, 0, 0, time.UTC) // Thursday
	cc := picaPluginProvider(CommandCodePlanID,
		plugin.Model{ID: "deepseek/deepseek-v4.1-flash", Cost: &plugin.Cost{Input: 1, Output: 2}},
		plugin.Model{ID: "deepseek-flash", Peak: picaPeakSchedule()},
		plugin.Model{ID: "deepseek-v4.1-flash", Cost: &plugin.Cost{Input: 1, Output: 2}},
	)
	if got := cc.PeakOf("deepseek/deepseek-v4.1-flash"); got != "" {
		t.Fatalf("plugin PeakOf = %q, want empty", got)
	}
	if pr, ok := priceOf(settings.Settings{}, cc, true, "deepseek/deepseek-v4.1-flash", time.Time{}); !ok || pr.Peak != "" || pr.PeakSchedule != nil || pr.In(peak).Input != pr.In(time.Date(2026, 11, 5, 11, 0, 0, 0, time.UTC)).Input {
		t.Fatalf("plugin without metadata = %+v, %v; want flat price", pr, ok)
	}
	// A maker-priced model with no plugin metadata stays flat, even though
	// DeepSeek's own API doubles the same model in these hours.
	if pr, ok := priceOf(settings.Settings{}, cc, true, "deepseek-v4.1-flash", time.Time{}); !ok || pr.Peak != "" || pr.PeakSchedule != nil || pr.In(peak).Input != 0.15 {
		t.Fatalf("plugin maker price without metadata = %+v, %v; want flat 0.15", pr, ok)
	}
	// Explicit plugin metadata composes with the maker's base price.
	if pr, ok := priceOf(settings.Settings{}, cc, true, "deepseek-flash", time.Time{}); !ok || math.Abs(pr.In(peak).Input-0.45) > 1e-9 {
		t.Fatalf("plugin maker price with metadata = %+v, %v; want 0.45 at peak", pr, ok)
	}
	// Non-plugin providers keep their built-in rule.
	if got := (Provider{ID: "deepseek"}).PeakOf("deepseek-flash"); got != catalog.PeakDeepSeek {
		t.Fatalf("removed non-plugin deepseek = %q", got)
	}
	// A plugin can publish its metadata through the cached plugin list too.
	const spec = "@magpie-community/opencode-cachedpeak-auth"
	pp := plugin.Provider{ID: "cachedpeak", Spec: spec, Models: []plugin.Model{{
		ID: "m", Cost: &plugin.Cost{Input: 1, Output: 2}, Peak: picaPeakSchedule(),
	}}}
	isolate(t)
	writeFile(t, filepath.Join(settings.Dir(), "plugins.json"), map[string]any{
		"plugins": []map[string]any{{"spec": spec}},
	})
	plugin.UseCached([]plugin.Provider{pp})
	t.Cleanup(func() { plugin.UseCached(nil) })
	cached := PluginForTest("cachedpeak", "cachedpeak")
	if pr, ok := priceOf(settings.Settings{}, cached, true, "m", time.Time{}); !ok || pr.In(peak).Input != 3 {
		t.Fatalf("cached plugin price = %+v, %v; want 3 at peak", pr, ok)
	}
}

func TestPicaPluginPeakInvalidMetadataIgnored(t *testing.T) {
	p := picaPluginProvider("badpeak", plugin.Model{
		ID: "m", Cost: &plugin.Cost{Input: 1, Output: 2},
		Peak: &catalog.PeakSchedule{Multiplier: 0, Windows: []catalog.PeakWindow{{Days: []string{"mon"}, Start: "01:00", End: "04:00"}}},
	})
	pr, ok := priceOf(settings.Settings{}, p, true, "m", time.Time{})
	if !ok || pr.Peak != "" || pr.PeakSchedule != nil {
		t.Fatalf("invalid plugin peak applied: %+v, %v", pr, ok)
	}
	peak := time.Date(2026, 11, 5, 2, 0, 0, 0, time.UTC)
	if got := pr.In(peak); got.Input != 1 {
		t.Fatalf("invalid plugin peak changed price: %+v", got)
	}
}

func TestPicaPluginPeakPlanUntil(t *testing.T) {
	p := picaPluginProvider("planpeak",
		plugin.Model{ID: "m", Peak: picaPeakSchedule()},
		plugin.Model{ID: "flat"},
	)
	utc := func(day, h, m int) time.Time { return time.Date(2026, 11, day, h, m, 0, 0, time.UTC) }
	for _, c := range []struct {
		name  string
		model string
		at    time.Time
		want  time.Time
	}{
		{"in first window", "m", utc(5, 2, 15), utc(5, 4, 0)},
		{"at second start", "m", utc(5, 6, 0), utc(5, 10, 0)},
		{"between", "m", utc(5, 4, 30), time.Time{}},
		{"after", "m", utc(5, 10, 0), time.Time{}},
		{"saturday", "m", utc(7, 2, 0), time.Time{}},
		{"flat model", "flat", utc(5, 2, 0), time.Time{}},
	} {
		if got := p.PlanPeakUntil(c.model, c.at); !got.Equal(c.want) {
			t.Errorf("%s at %s: %v, want %v", c.name, c.at, got, c.want)
		}
	}
	// 2026-10-29 is in the schedule's ExcludeDates.
	if got := p.PlanPeakUntil("m", time.Date(2026, 10, 29, 2, 0, 0, 0, time.UTC)); !got.IsZero() {
		t.Fatalf("excluded date PlanPeakUntil = %v, want zero", got)
	}
	// A plugin with no metadata, and a non-plugin Command Code plan, have no
	// built-in plan peak rule.
	if got := p.PlanPeakUntil("flat", utc(5, 2, 0)); !got.IsZero() {
		t.Fatalf("flat PlanPeakUntil = %v", got)
	}
	if got := (Provider{ID: CommandCodePlanID}).PlanPeakUntil("deepseek/deepseek-v4-pro", utc(5, 2, 0)); !got.IsZero() {
		t.Fatalf("non-plugin Command Code PlanPeakUntil = %v", got)
	}
}
