package usage

import "testing"

// CrazyJal on X: Claude Desktop's Code tab writes the id the gateway listed
// the model by (magpie-<number>.anthropic.<Claude model>) as the model of
// each turn, and the gateway's own log counts the turn under the model that
// served it. The file's call is the same call: it showed again under the
// alias, a row for a model that is none, its cost counted twice. A call under
// a model of the agent's own stays (it never went through the gateway).
func TestMagpieAliasForms(t *testing.T) {
	for id, want := range map[string]bool{
		"magpie-7416897221.anthropic.claude-opus-5-5":   true,
		"magpie-7416897221.anthropic.claude-opus-5[1m]": true,
		"mythos-magpie-0123456789":                      true,
		"anthropic/magpie-0123456789":                   true,
		"claude-magpie-0123456789[1m]":                  true,
		"magpie":                                        false,
		"magpie-123.anthropic.claude-opus-5-5":          false, // not ten digits
		"claude-opus-5-5":                               false,
		"magpie-agent/claude-opus-5-5":                  false,
		"":                                              false,
	} {
		if got := MagpieAlias(id); got != want {
			t.Errorf("MagpieAlias(%q) = %v, want %v", id, got, want)
		}
	}
}
