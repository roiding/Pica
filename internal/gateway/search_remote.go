package gateway

import (
	"slices"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// A Remote magpie's list tells another magpie which of its models search
// natively (web_search: "native"). A web search offered to one of them
// goes to it as offered rather than being run here.
const searchNative = "native"

// remoteSearch is how a Remote magpie says it searches the web for model,
// "" for another provider or a model it doesn't.
func remoteSearch(p provider.Provider, model string) string {
	if !p.IsRemoteMagpie() {
		return ""
	}
	if i := slices.IndexFunc(p.Available(), func(m catalog.Model) bool { return m.ID == model }); i >= 0 {
		return p.Available()[i].WebSearch
	}
	return ""
}

// webSearchOf is what this magpie's list tells another magpie of how it
// searches natively for e (remoteSearch). An AI Studio key's image models
// are not said to search, which googleSearch doesn't do for them.
func webSearchOf(e provider.Entry) string {
	p := *e.Provider
	if e.Group == "" {
		if p.IsRemoteMagpie() && remoteSearch(p, e.Model) == searchNative || codeAssistSearches(p, provider.CodeAssist, e.Model) ||
			pluginSearches(p, e.Model) {
			return searchNative
		}
		for _, proto := range p.Speaks() {
			if proto == provider.Gemini && geminiKeySearches(p) {
				// googleSearch is Gemini's own (searchesFor): an image
				// model on the key searches for nothing
				if searchModel(e.Model) {
					return searchNative
				}
				continue
			}
			if searchesItself(p, proto) || modelSearches(p, proto, e.Model) {
				return searchNative
			}
		}
	}
	return ""
}
