package gateway

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// TestGeminiTypesOtherVendorsKeepTheirs: only Copilot's Gemini leaves a
// union untyped; a Vertex-bound Gemini behind any other provider is still
// given the type Vertex requires.
func TestGeminiTypesOtherVendorsKeepTheirs(t *testing.T) {
	body := []byte(`{"model":"gemini-3.8-flash","tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object","properties":{"p":{"anyOf":[{"type":"string"},{"type":"null"}]}}}}}]}`)
	other := provider.Provider{Account: &provider.Account{Agent: "claude"}}
	if copilotGemini(other, body) {
		t.Fatal("another provider counted as Copilot")
	}
	if got := geminiTypes(body, copilotGemini(other, body)); !strings.Contains(string(got), `"p":{"type":"string","anyOf"`) {
		t.Errorf("another vendor's union lost its type: %s", got)
	}
	cp := provider.Provider{Account: &provider.Account{Agent: "copilot"}}
	if got := geminiTypes(body, copilotGemini(cp, body)); strings.Contains(string(got), `"type":"string","anyOf"`) {
		t.Errorf("Copilot's union was typed: %s", got)
	}
}
