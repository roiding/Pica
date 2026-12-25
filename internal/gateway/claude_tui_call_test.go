package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// tuiCalls is a run in Claude Code's interactive mode, its transcript's
// lines written by the test, and its client's tools called through the
// bridge's MCP handler as Claude Code's MCP helper calls them.
type tuiCalls struct {
	t      *testing.T
	run    *subscriptionRun
	bridge *subscriptionBridge
	out    *io.PipeWriter
	called map[string]chan struct{}
}

func newTUICalls(t *testing.T) *tuiCalls {
	t.Helper()
	for v, d := range map[*time.Duration]time.Duration{&callFirst: 50 * time.Millisecond, &unstreamedQuiet: 50 * time.Millisecond} {
		was := *v
		*v = d
		t.Cleanup(func() { *v = was })
	}
	run := &subscriptionRun{tui: true, model: "claude-haiku-5-5", pending: map[string]chan mcpToolResult{}}
	c := &tuiCalls{t: t, run: run, bridge: &subscriptionBridge{runs: map[string]*subscriptionRun{"run": run}, calls: map[string]*subscriptionRun{}}, called: map[string]chan struct{}{}}
	run.attach()
	pr, pw := io.Pipe()
	c.out = pw
	t.Cleanup(func() { pw.Close() })
	go run.readOutput(pr)
	for deadline := time.Now().Add(5 * time.Second); ; {
		run.mu.Lock()
		set := run.onCall != nil
		run.mu.Unlock()
		if set {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the reader never took the run's calls")
		}
		time.Sleep(time.Millisecond)
	}
	return c
}

func (c *tuiCalls) write(lines ...string) {
	for _, l := range lines {
		c.out.Write([]byte(l + "\n"))
	}
}

func (c *tuiCalls) call(id, args string) {
	done := make(chan struct{})
	c.called[id] = done
	ctx, cancel := context.WithCancel(context.Background())
	c.t.Cleanup(func() { cancel(); <-done })
	go func() {
		defer close(done)
		body := `{"tool_call_id":"` + id + `","name":"Read"`
		if args != "" {
			body += `,"arguments":` + args
		}
		body += `}`
		r := httptest.NewRequestWithContext(ctx, "POST", "/", strings.NewReader(body))
		r.SetPathValue("token", "run")
		c.bridge.mcpCall(httptest.NewRecorder(), r)
	}()
}

func (c *tuiCalls) answer(id string) chan Event {
	c.t.Helper()
	seg := c.run.attach()
	c.run.mu.Lock()
	waiter := c.run.pending[id]
	delete(c.run.pending, id)
	c.run.answeredAt = time.Now()
	c.run.mu.Unlock()
	if waiter == nil {
		c.t.Fatalf("%s isn't waiting", id)
	}
	waiter <- mcpToolResult{Content: []map[string]any{{"type": "text", "text": "result of " + id}}}
	close(waiter)
	select {
	case <-c.called[id]:
	case <-time.After(5 * time.Second):
		c.t.Fatalf("%s's call didn't return", id)
	}
	return seg
}

func (c *tuiCalls) reply(seg chan Event) (text string, calls []string, stop string, out int, raw string) {
	c.t.Helper()
	done := make(chan struct{})
	rec := httptest.NewRecorder()
	go func() {
		defer close(done)
		var usage Usage
		relay(rec, httptest.NewRequest("POST", "/v1/messages", nil), provider.Anthropic, "Claude Code", &Request{Model: "claude-haiku-5-5", Stream: true}, seg, &usage,
			func() {}, nil, func(string, string, bool) {})
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		c.t.Fatal("the reply never ended: the client never heard the call (deadlock)")
	}
	raw = rec.Body.String()
	for _, l := range strings.Split(raw, "\n") {
		data, found := strings.CutPrefix(l, "data: ")
		if !found {
			continue
		}
		var ev struct {
			Type         string `json:"type"`
			ContentBlock struct {
				Type string `json:"type"`
				ID   string `json:"id"`
			} `json:"content_block"`
			Delta struct {
				Text        string `json:"text"`
				PartialJSON string `json:"partial_json"`
				StopReason  string `json:"stop_reason"`
			} `json:"delta"`
			Usage struct {
				Output int `json:"output_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(data), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "content_block_start":
			if ev.ContentBlock.Type == "tool_use" {
				calls = append(calls, ev.ContentBlock.ID)
			}
		case "content_block_delta":
			text += ev.Delta.Text
			if ev.Delta.PartialJSON != "" {
				calls[len(calls)-1] += ev.Delta.PartialJSON
			}
		case "message_delta":
			stop, out = ev.Delta.StopReason, ev.Usage.Output
		}
	}
	if stop == "tool_use" && len(calls) == 0 {
		c.t.Errorf("a reply stopped on tool_use with no tool_use block:\n%s", raw)
	}
	return
}

func tuiRow(id string, block string, stop string, out int) string {
	return `{"type":"assistant","message":{"id":"` + id + `","model":"claude-haiku-5-5","role":"assistant","content":[` + block + `],"stop_reason":"` + stop + `","usage":{"input_tokens":3,"output_tokens":` + itoa(out) + `}}}`
}

func tuiCall(id string, p int) string {
	return `{"type":"tool_use","id":"` + id + `","name":"mcp__tools__Read","input":{"p":` + itoa(p) + `}}`
}

const tuiDone = `{"type":"result","subtype":"success","is_error":false,"result":"done"}`

func se(event string) string { return `{"type":"stream_event","event":` + event + `}` }
