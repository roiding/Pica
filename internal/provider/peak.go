package provider

import (
	"cmp"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/catalog"
)

// peakBill is a vendor that bills DeepSeek's models by the hour a call is
// made at: its list price is the off-peak one, doubled in the peak hours
// (catalog.Peak). Each one's own pricing page says so, and so does its
// models.dev entry's cost multiplier, which models.dev's api.json leaves
// out. Others that resell DeepSeek's models keep one price at every hour:
// OpenCode Zen lists deepseek-v4.1-flash at $0.30/$1.20 flat
// (https://opencode.ai/docs/zen); a relay's price is its own.
type peakBill struct {
	// at is whether a base URL is the vendor's API
	at func(base string) bool
	// ids are its preset's id: how a provider with no URL of its own (one
	// removed since) is told. Plugin providers never use this table; their
	// peak hours come from the model metadata they publish.
	ids  []string
	peak catalog.Peak
	// models are the ids it bills so, without a maker's prefix
	// ("deepseek/"); nil: every model it serves
	models []string
	// tagged: a listed model with a tag after a colon is the same model
	// (Ollama's dated deepseek-v4.1-flash:1017 beside deepseek-v4.1-flash)
	tagged bool
}

var peakBills = []peakBill{
	// DeepSeek's own API, every model: "Off-peak rates are half of the
	// peak rates" (https://api-docs.deepseek.com/quick_start/pricing)
	{at: func(b string) bool { return HostOf(b) == "api.deepseek.com" }, ids: []string{"deepseek"}, peak: catalog.PeakDeepSeek},
	// Command Code's DeepSeek V4 models, its Provider API's
	// (https://commandcode.ai/docs/resources/pricing-limits): its
	// deepseek-v4-flash-fast is one price at every hour
	{at: func(b string) bool { return HostOf(b) == "api.commandcode.ai" }, ids: []string{"commandcode"}, peak: catalog.PeakWeekdays,
		models: []string{"deepseek-v4.1-flash", "deepseek-v4.1-flash-fast", "deepseek-v4-flash", "deepseek-v4-flash-vision-exp", "deepseek-v4-pro"}},
	// OpenCode Go's (https://opencode.ai/docs/go): Off-Peak and Peak rows
	{at: func(b string) bool { return openCodeGateway(b) == "go" }, ids: []string{"opencode-go"}, peak: catalog.PeakWeekdays,
		models: []string{"deepseek-v4.1-flash", "deepseek-v4-pro"}},
	// Ollama Cloud's (https://ollama.com/pricing): the two models with an
	// Off-Peak row, at half the price 12:00 to 18:00 UTC on weekdays,
	// which models.dev lists as their price; every other model there is
	// one price at every hour
	{at: func(b string) bool { return HostOf(b) == "ollama.com" }, ids: []string{"ollama-cloud"}, peak: catalog.PeakOllama,
		models: []string{"deepseek-v4.1-flash", "deepseek-v4-pro"}, tagged: true},
}

// PeakOf is the hours a call to model at p is billed double in, by the
// vendor p sends it to: its base URLs say which, and only a non-plugin
// provider with none is told by its preset or id. A plugin provider (or a
// provider whose base is plugin://) has no built-in rule: its hours are the
// explicit schedule its plugin publishes for the model (WithPeak). Empty for
// any other provider or model.
func (p Provider) PeakOf(model string) catalog.Peak {
	if p.IsPlugin() {
		return ""
	}
	m := strings.ToLower(strings.TrimSpace(model))
	m = m[strings.LastIndexByte(m, '/')+1:]
	// the model first: the Providers page asks this of every model of
	// every list, and few are billed by the hour, while telling a vendor by
	// its URLs parses each of them (HostOf)
	var buf [3]string
	var urls []string
	looked := false
	for _, b := range peakBills {
		if b.models != nil && !slices.Contains(b.models, m) {
			if i := strings.IndexByte(m, ':'); !b.tagged || i < 0 || !slices.Contains(b.models, m[:i]) {
				continue
			}
		}
		if !looked {
			urls = buf[:0]
			for _, u := range [...]string{p.Chat, p.Responses, p.Anthropic} {
				u = strings.TrimSpace(u)
				if u == "" {
					continue
				}
				if strings.HasPrefix(u, pluginBase) {
					return ""
				}
				urls = append(urls, u)
			}
			looked = true
		}
		var is bool
		if len(urls) > 0 {
			is = slices.ContainsFunc(urls, b.at)
		} else {
			is = slices.Contains(b.ids, cmp.Or(p.Preset, p.ID))
		}
		if is {
			return b.peak
		}
	}
	return ""
}

// WithPeak marks pr with the peak pricing p declares for model: for a plugin
// provider, only the explicit metadata its model publishes (validated, so
// malformed data is ignored); for any other provider, the built-in PeakOf
// rule. A plugin model with no valid metadata stays flat, even if its id or
// vendor has a built-in rule elsewhere.
func (p Provider) WithPeak(model string, pr catalog.Price) catalog.Price {
	if p.IsPlugin() {
		pr.Peak = ""
		pr.PeakSchedule = p.pluginPeak(model)
		return pr
	}
	pr.PeakSchedule = nil
	pr.Peak = p.PeakOf(model)
	return pr
}

// pluginPeak is the validated peak schedule p's plugin explicitly publishes
// for model, or nil.
func (p Provider) pluginPeak(model string) *catalog.PeakSchedule {
	if !p.IsPlugin() {
		return nil
	}
	pp := *p.Account.plugin
	if cur, ok := PluginOf(p.ID); ok {
		pp = cur
	}
	m, ok := pluginModel(pp, model)
	if !ok || m.Peak == nil {
		return nil
	}
	return m.Peak.Normalized()
}

// HourBilled is whether some vendor may bill a call to model by the hour
// it is made at (catalog.Peak): a DeepSeek model, which every model
// peakBills names is, and every model DeepSeek's own API serves
// (TestHourBilledCoversEveryPeakBill). The Sessions page counts the
// tokens of a call made in peak hours apart only for these, so a session
// of other models keeps no more than it did.
func HourBilled(model string) bool {
	return strings.Contains(strings.ToLower(model), "deepseek")
}
