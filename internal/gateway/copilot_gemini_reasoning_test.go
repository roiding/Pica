package gateway

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

const copilotReasoningText = "The model is checking the request."

// a whole reply with only thoughts in it isn't an empty one, a streamed
// thought is live content, and the loop guard reads it as reasoning.
func TestReasoningTextReadEverywhereReasoningIs(t *testing.T) {
	whole := []byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"","reasoning_text":"` + copilotReasoningText + `"},"finish_reason":"stop"}]}`)
	if _, _, empty := readWhole(whole); empty {
		t.Errorf("a whole reply with reasoning_text read as empty")
	}
	chunk := []byte(`{"choices":[{"delta":{"reasoning_text":"` + copilotReasoningText + `"}}]}`)
	if n := liveContentOf(provider.Chat, chunk); n != len(copilotReasoningText) {
		t.Errorf("live content of a reasoning_text chunk = %d, want %d", n, len(copilotReasoningText))
	}
	if think, text := eventWords(append([]byte("data: "), chunk...)); think != copilotReasoningText || text != "" {
		t.Errorf("loop guard read think %q, text %q", think, text)
	}
}
