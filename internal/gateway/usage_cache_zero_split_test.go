package gateway

import (
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/usage"
)

const (
	zeroSplitBefore = `"cache_creation_input_tokens":30,"cache_creation":{"ephemeral_5m_input_tokens":20,"ephemeral_1h_input_tokens":10}`
	zeroSplitStart  = `"cache_creation_input_tokens":20,"cache_creation":{"ephemeral_5m_input_tokens":15,"ephemeral_1h_input_tokens":5}`
	// zeroSplitBefore1h is the first request's 1h writes in zeroSplitBefore
	zeroSplitBefore1h = 10
	zeroSplitDelta    = `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7,"cache_creation_input_tokens":20,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":0}}}`
)

func cacheSplitRoundStart(fields string) string {
	return `{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"m","content":[],"usage":{` + fields + `}}}`
}

func wantCacheLedger(t *testing.T, hour int) {
	t.Helper()
	records := usage.Load(time.Time{})
	if len(records) != 1 {
		t.Fatalf("ledger records = %d, want 1", len(records))
	}
	if u := records[0]; u.CacheWrite != 50 || u.CacheWrite1h != hour {
		t.Errorf("ledger writes: %d/hour%d, want 50/hour%d", u.CacheWrite, u.CacheWrite1h, hour)
	}
}

func TestProbe1717ContinuationTotalZeroSplit(t *testing.T) {
	checkCacheContinuation(t, zeroSplitDelta, 15)
}

func checkCacheContinuation(t *testing.T, delta string, hour int) {
	t.Helper()
	f := &cutAnthropic{
		cuts:  map[int][]string{0: {cacheSplitRoundStart(zeroSplitBefore), anthText("hel")}},
		whole: []string{cacheSplitRoundStart(zeroSplitStart), anthText("lo"), delta, `{"type":"message_stop"}`},
	}
	body := continuationChatServer(t, "m", f)
	if f.calls() != 2 || chatTextOf(body) != "hello" {
		t.Fatalf("continuation failed: calls%d body%s", f.calls(), body)
	}
	if prefill, ok := f.lastAssistantText(t, 1); !ok || prefill != "hel" {
		t.Fatalf("retry did not continue cut reply: %q %t", prefill, ok)
	}
	u := chatUsageOf(body)
	details, _ := u["prompt_tokens_details"].(map[string]any)
	// the client is told the last try's writes, the ledger every try's
	if details["cache_write_tokens"] != 20.0 {
		t.Errorf("client cache writes=%v, want the last try's 20", details["cache_write_tokens"])
	}
	wantCacheLedger(t, hour)
}

func TestProbe1717BridgeTotalZeroSplit(t *testing.T) {
	ev := func(e string) string { return `{"type":"stream_event","event":` + e + `}` }
	before := `"cache_creation_input_tokens":30,"cache_creation":{"ephemeral_5m_input_tokens":20,"ephemeral_1h_input_tokens":10}`
	start := `"cache_creation_input_tokens":20,"cache_creation":{"ephemeral_5m_input_tokens":15,"ephemeral_1h_input_tokens":5}`
	delta := `"cache_creation_input_tokens":20,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":0}`
	lines := []string{
		ev(`{"type":"message_start","message":{"id":"m1","model":"x","usage":{` + before + `}}}`),
		ev(`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"t1","name":"WebSearch"}}`),
		ev(`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}`),
		ev(`{"type":"message_stop"}`),
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"results"}]}}`,
		ev(`{"type":"message_start","message":{"id":"m2","model":"x","usage":{` + start + `}}}`),
		ev(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"answer"}}`),
		ev(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7,` + delta + `}}`),
		ev(`{"type":"message_stop"}`),
	}
	run := &subscriptionRun{}
	seg := run.attach()
	done := make(chan struct{})
	go func() { defer close(done); run.readOutput(strings.NewReader(strings.Join(lines, "\n") + "\n")) }()
	var client Usage
	for e := range seg {
		if e.Kind == KStart || e.Kind == KUsage {
			client.add(e.Usage)
		}
	}
	<-done
	// told the second message's, billed both: 10 from the first + 5 from
	// the second's message_start
	if client.CacheWrite1h != 5 || client.billed().CacheWrite1h != 15 {
		t.Errorf("1h writes = %d told, %d billed; want 5 and 15", client.CacheWrite1h, client.billed().CacheWrite1h)
	}
}
