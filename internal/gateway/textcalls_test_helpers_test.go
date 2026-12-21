package gateway

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

// cutInto is s in pieces of n bytes at most, cut on rune boundaries.
func cutInto(s string, n int) []string {
	var out []string
	for s != "" {
		i := min(n, len(s))
		for i < len(s) && !utf8.RuneStart(s[i]) {
			i++
		}
		out = append(out, s[:i])
		s = s[i:]
	}
	return out
}

// anthropicSSE is a Messages stream whose one text block says text, in
// pieces.
func anthropicSSE(text string) string {
	ev := func(typ string, v any) string {
		b, _ := json.Marshal(v)
		return "event: " + typ + "\ndata: " + string(b)
	}
	lines := []string{
		ev("message_start", map[string]any{"type": "message_start", "message": map[string]any{"id": "msg_1", "type": "message", "role": "assistant", "model": "m", "content": []any{}, "usage": map[string]any{"input_tokens": 9, "output_tokens": 1}}}),
		ev("content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": ""}}),
	}
	for _, p := range cutInto(text, 9) {
		lines = append(lines, ev("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": p}}))
	}
	lines = append(lines,
		ev("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0}),
		ev("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": "end_turn"}, "usage": map[string]any{"output_tokens": 40}}),
		ev("message_stop", map[string]any{"type": "message_stop"}))
	return sse(lines...)
}

// anthropicRead is what a Messages client reads of a stream: the text,
// each tool_use's name and input, and the stop reason. Blocks must open
// and close in order, each index once.
func anthropicRead(t *testing.T, raw string) (text string, names []string, inputs []string, stop string) {
	t.Helper()
	open, next := -1, 0
	for _, line := range strings.Split(raw, "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		var ev struct {
			Type         string `json:"type"`
			Index        int    `json:"index"`
			ContentBlock struct {
				Type string `json:"type"`
				Name string `json:"name"`
			} `json:"content_block"`
			Delta struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				PartialJSON string `json:"partial_json"`
				StopReason  string `json:"stop_reason"`
			} `json:"delta"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			t.Fatalf("unreadable event %q: %v", data, err)
		}
		switch ev.Type {
		case "content_block_start":
			if open >= 0 || ev.Index != next {
				t.Fatalf("block %d opened (open %d, next %d)\n%s", ev.Index, open, next, raw)
			}
			open, next = ev.Index, next+1
			if ev.ContentBlock.Type == "tool_use" {
				names, inputs = append(names, ev.ContentBlock.Name), append(inputs, "")
			}
		case "content_block_delta":
			if ev.Index != open {
				t.Fatalf("delta for %d, %d open\n%s", ev.Index, open, raw)
			}
			text += ev.Delta.Text
			if ev.Delta.Type == "input_json_delta" {
				inputs[len(inputs)-1] += ev.Delta.PartialJSON
			}
		case "content_block_stop":
			if ev.Index != open {
				t.Fatalf("stop for %d, %d open\n%s", ev.Index, open, raw)
			}
			open = -1
		case "message_delta":
			stop = ev.Delta.StopReason
		}
	}
	return text, names, inputs, stop
}

// responsesSSE is a Responses stream whose one message item's output_text
// says text, in pieces, as OpenAI's own send one.
func responsesSSE(text string) string {
	ev := func(typ string, v any) string {
		b, _ := json.Marshal(v)
		return "event: " + typ + "\ndata: " + string(b)
	}
	part := map[string]any{"type": "output_text", "text": text, "annotations": []any{}}
	lines := []string{
		ev("response.created", map[string]any{"type": "response.created", "response": map[string]any{"id": "r1", "model": "m"}}),
		ev("response.output_item.added", map[string]any{"type": "response.output_item.added", "output_index": 0,
			"item": map[string]any{"type": "message", "role": "assistant", "id": "msg_1", "status": "in_progress", "content": []any{}}}),
		ev("response.content_part.added", map[string]any{"type": "response.content_part.added", "item_id": "msg_1",
			"output_index": 0, "content_index": 0, "part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}}}),
	}
	for i, p := range cutInto(text, 9) {
		lines = append(lines, ev("response.output_text.delta", map[string]any{"type": "response.output_text.delta",
			"item_id": "msg_1", "output_index": 0, "content_index": 0, "delta": p, "sequence_number": i}))
	}
	lines = append(lines,
		ev("response.output_text.done", map[string]any{"type": "response.output_text.done", "item_id": "msg_1",
			"output_index": 0, "content_index": 0, "text": text}),
		ev("response.content_part.done", map[string]any{"type": "response.content_part.done", "item_id": "msg_1",
			"output_index": 0, "content_index": 0, "part": part}),
		ev("response.output_item.done", map[string]any{"type": "response.output_item.done", "output_index": 0,
			"item": map[string]any{"type": "message", "role": "assistant", "id": "msg_1", "status": "completed", "content": []any{part}}}),
		ev("response.completed", map[string]any{"type": "response.completed",
			"response": map[string]any{"id": "r1", "model": "m", "status": "completed", "output": []any{
				map[string]any{"type": "message", "role": "assistant", "id": "msg_1", "status": "completed", "content": []any{part}}}}}))
	return sse(lines...)
}

// responsesStreamRead is what a Responses client reads of a stream: the
// text the deltas carried, each function_call item's name and arguments as
// its output_item.done said them, and the items the completed reply's
// output named.
func responsesStreamRead(t *testing.T, raw string) (text string, names, args []string, done, output []map[string]any) {
	t.Helper()
	for _, e := range events(raw) {
		switch e["type"] {
		case "response.output_text.delta":
			text += e["delta"].(string)
		case "response.output_item.done":
			it := e["item"].(map[string]any)
			done = append(done, it)
			if it["type"] == "function_call" {
				names = append(names, it["name"].(string))
				args = append(args, it["arguments"].(string))
			}
		case "response.completed":
			out, _ := e["response"].(map[string]any)["output"].([]any)
			for _, it := range out {
				output = append(output, it.(map[string]any))
			}
		}
	}
	return text, names, args, done, output
}

// geminiTextChunk is one chunk of a Gemini stream: the model's parts, and
// finish for the last one's finishReason.
func geminiTextChunk(parts []map[string]any, finish string) string {
	cand := map[string]any{"content": map[string]any{"role": "model", "parts": parts}}
	if finish != "" {
		cand["finishReason"] = "STOP"
	}
	c := map[string]any{"candidates": []any{cand}}
	if finish != "" {
		c["usageMetadata"] = map[string]any{"promptTokenCount": 9, "candidatesTokenCount": 40}
	}
	b, _ := json.Marshal(c)
	return "data: " + string(b)
}

// geminiSSE is a Gemini stream whose answer parts say text, in pieces.
func geminiSSE(text string) string {
	var chunks []string
	for _, p := range cutInto(text, 9) {
		b, _ := json.Marshal(p)
		chunks = append(chunks, geminiTextChunk([]map[string]any{{"text": json.RawMessage(b)}}, ""))
	}
	chunks = append(chunks, geminiTextChunk([]map[string]any{{"text": ""}}, "STOP"))
	return sse(chunks...)
}

// geminiRead is what a Gemini client reads of a stream: the answer text
// and each functionCall's name and args.
func geminiRead(t *testing.T, raw string) (text string, names []string, args []json.RawMessage) {
	t.Helper()
	for _, line := range strings.Split(raw, "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		var ch struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text    string `json:"text"`
						Thought bool   `json:"thought"`
						Call    struct {
							Name string          `json:"name"`
							Args json.RawMessage `json:"args"`
						} `json:"functionCall"`
					} `json:"parts"`
				} `json:"content"`
			} `json:"candidates"`
		}
		if err := json.Unmarshal([]byte(data), &ch); err != nil {
			t.Fatalf("unreadable chunk %q: %v", data, err)
		}
		for _, c := range ch.Candidates {
			for _, p := range c.Content.Parts {
				if !p.Thought {
					text += p.Text
				}
				if p.Call.Name != "" {
					names = append(names, p.Call.Name)
					args = append(args, p.Call.Args)
				}
			}
		}
	}
	return text, names, args
}
