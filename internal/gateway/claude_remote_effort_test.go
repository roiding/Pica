package gateway

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// TestTurnEffortBeatsBudget: a High carried in the turn's own message is the
// level routing reads too, not the budget beside it (DIYgod on X, #5379).
func TestTurnEffortBeatsBudget(t *testing.T) {
	body := []byte(`{"model":"m","thinking":{"type":"enabled","budget_tokens":31999},"messages":[{"role":"user","content":"x"},{"role":"system","content":[],"output_config":{"effort":"high"}}]}`)
	if got := requestEffort(provider.Anthropic, body); got != "high" {
		t.Errorf("requestEffort = %q, want high", got)
	}
	r, err := parseAnthropicRequest(body, false)
	if err != nil || r.Effort != "high" {
		t.Errorf("parsed effort = %q (%v), want high", r.Effort, err)
	}
}
