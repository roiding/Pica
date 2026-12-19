package sessions

import (
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
)

// Each Peak's hours are told apart, and only the ones its price carries
// count: Ollama Cloud's afternoon, the weekdays a Chinese holiday is in for
// Command Code and OpenCode Go but not for DeepSeek. A model no vendor
// bills by the hour keeps no share, whatever its price says.
func TestSessionCostByItsPricesPeak(t *testing.T) {
	m := Tokens{Input: 1_000_000}
	for _, c := range []struct {
		name  string
		model string
		peak  catalog.Peak
		at    time.Time
		want  float64
	}{
		{"ollama at its peak", "ollama-cloud/deepseek-v4-pro", catalog.PeakOllama, time.Date(2026, 11, 26, 13, 0, 0, 0, time.UTC), 2},
		{"ollama at deepseek's peak", "ollama-cloud/deepseek-v4-pro", catalog.PeakOllama, time.Date(2026, 11, 26, 3, 0, 0, 0, time.UTC), 1},
		{"deepseek at ollama's peak", "deepseek-v4-pro", catalog.PeakDeepSeek, time.Date(2026, 11, 26, 13, 0, 0, 0, time.UTC), 1},
		{"weekdays on a holiday", "opencode-go/deepseek-v4-pro", catalog.PeakWeekdays, time.Date(2026, 10, 5, 3, 0, 0, 0, time.UTC), 2},
		{"deepseek on a holiday", "deepseek-v4-pro", catalog.PeakDeepSeek, time.Date(2026, 10, 5, 3, 0, 0, 0, time.UTC), 1},
		{"no peak", "deepseek-v4-pro", "", time.Date(2026, 11, 26, 3, 0, 0, 0, time.UTC), 1},
		{"not billed by the hour", "gpt-6-astra", catalog.PeakDeepSeek, time.Date(2026, 11, 26, 3, 0, 0, 0, time.UTC), 1},
	} {
		for _, z := range []*time.Location{time.UTC, time.FixedZone("+14", 14*3600)} {
			var s state
			s.useAt(c.at.In(z), c.model, m)
			f := file{agent: "claude", key: "claude:p", path: "/p.jsonl", main: true, mod: modOf(c.at)}
			cache = map[string]*state{f.path: &s}
			price := func(string) *catalog.Price { return &catalog.Price{Input: 1, Peak: c.peak} }
			got, _ := assembleListed([]file{f}, price, func(string) string { return "" })
			if !near(got.Cost, c.want) {
				t.Errorf("%s in %v: %v, want %v", c.name, z, got.Cost, c.want)
			}
			// and taken back whole
			s.unuseAt(c.at.In(z), c.model, m)
			for date, d := range s.Days.all() {
				if d.Peaks != nil {
					t.Errorf("%s: %s keeps %v after its call was taken back", c.name, date, d.Peaks)
				}
			}
		}
	}
	cache = nil
}
