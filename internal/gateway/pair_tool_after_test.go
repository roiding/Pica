package gateway

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// shapes is each item's type:call_id, in order.
func shapes(in []map[string]any) []string {
	var out []string
	for _, it := range in {
		id, _ := it["call_id"].(string)
		out = append(out, fmt.Sprint(it["type"])+":"+id)
	}
	return out
}

// openaiPairing answers a Responses input as OpenAI's Responses API and
// the ChatGPT backend check it: each call wants its output after it, and
// each output a call before it. "" when the exchange pairs.
func openaiPairing(body []byte) string {
	var q struct {
		Input []map[string]any `json:"input"`
	}
	if json.Unmarshal(body, &q) != nil {
		return "unreadable body"
	}
	open := map[string]int{}
	for _, it := range q.Input {
		id, _ := it["call_id"].(string)
		switch it["type"] {
		case "function_call", "custom_tool_call":
			open[id]++
		case "function_call_output", "custom_tool_call_output":
			if open[id] == 0 {
				return "No tool call found for function call output with call_id " + id + "."
			}
			open[id]--
		}
	}
	for _, it := range q.Input {
		id, _ := it["call_id"].(string)
		if (it["type"] == "function_call" || it["type"] == "custom_tool_call") && open[id] > 0 {
			return "No tool output found for function call " + id + "."
		}
	}
	return ""
}

// JiYiice on X: Pi through magpie on a ChatGPT account's model, with a
// context-compression proxy in front ("billion-context") whose own
// "compress" call reached magpie with no result after it, its result
// before it. The ChatGPT backend refused every retry of the conversation:
// "No tool output found for function call
// call_3fb6650014564573902ff01943f48f2e". pairToolItems counted a result
// anywhere in the input as the call's answer, so a call answered only
// before itself, or a call id used again after its first exchange, went
// unanswered.
func TestPairToolItemsWantsTheResultAfterItsCall(t *testing.T) {
	const id = "call_3fb6650014564573902ff01943f48f2e"
	// the call's only result sits before it: the result itself goes after
	// the call, so what it said is kept and no id is answered twice
	got := pairToolItems([]byte(`{"model":"m","input":[` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"go"}]},` +
		`{"type":"function_call_output","call_id":"` + id + `","output":"compressed: 40 turns"},` +
		`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]},` +
		`{"type":"function_call","call_id":"` + id + `","name":"compress","arguments":"{}"},` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"go on"}]}]}`))
	in := inputOf(t, got)
	want := []string{"message:", "message:", "function_call:" + id, "function_call_output:" + id, "message:"}
	if s := shapes(in); strings.Join(s, ",") != strings.Join(want, ",") {
		t.Fatalf("items %v, want %v", s, want)
	}
	if in[3]["output"] != "compressed: 40 turns" {
		t.Fatalf("the call's own result was not kept: %v", in[3])
	}
	if refusal := openaiPairing(got); refusal != "" {
		t.Fatalf("OpenAI would refuse: %s\n%s", refusal, got)
	}

	// an id used again after its first exchange: the second call gets its
	// own result, the first exchange stays as it was
	got = pairToolItems([]byte(`{"model":"m","input":[` +
		`{"type":"function_call","call_id":"` + id + `","name":"compress","arguments":"{}"},` +
		`{"type":"function_call_output","call_id":"` + id + `","output":"first"},` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"more"}]},` +
		`{"type":"function_call","call_id":"` + id + `","name":"compress","arguments":"{}"},` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"go on"}]}]}`))
	in = inputOf(t, got)
	want = []string{"function_call:" + id, "function_call_output:" + id, "message:", "function_call:" + id, "function_call_output:" + id, "message:"}
	if s := shapes(in); strings.Join(s, ",") != strings.Join(want, ",") {
		t.Fatalf("items %v, want %v", s, want)
	}
	if in[1]["output"] != "first" || in[4]["output"] != interruptedTool {
		t.Fatalf("results %v / %v", in[1], in[4])
	}

	// in a batch of calls, the early result goes after the batch's
	// results, never between two calls; a custom call takes its own kind
	got = pairToolItems([]byte(`{"model":"m","input":[` +
		`{"type":"custom_tool_call_output","call_id":"p1","output":"patched"},` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"go"}]},` +
		`{"type":"custom_tool_call","call_id":"p1","name":"apply_patch","input":"x"},` +
		`{"type":"function_call","call_id":"c2","name":"echo","arguments":"{}"},` +
		`{"type":"function_call_output","call_id":"c2","output":"two"}]}`))
	in = inputOf(t, got)
	want = []string{"message:", "custom_tool_call:p1", "function_call:c2", "function_call_output:c2", "custom_tool_call_output:p1"}
	if s := shapes(in); strings.Join(s, ",") != strings.Join(want, ",") {
		t.Fatalf("items %v, want %v", s, want)
	}
	if in[4]["output"] != "patched" {
		t.Fatalf("the custom call's own result was not kept: %v", in[4])
	}

	// a result of another kind than its call isn't taken for it: the call
	// gets a synthetic one, and the other stays where it was
	got = pairToolItems([]byte(`{"model":"m","input":[` +
		`{"type":"function_call_output","call_id":"p1","output":"other kind"},` +
		`{"type":"custom_tool_call","call_id":"p1","name":"apply_patch","input":"x"}]}`))
	in = inputOf(t, got)
	want = []string{"function_call_output:p1", "custom_tool_call:p1", "custom_tool_call_output:p1"}
	if s := shapes(in); strings.Join(s, ",") != strings.Join(want, ",") {
		t.Fatalf("items %v, want %v", s, want)
	}
}

// The reporter's conversation, on each API a client can send it on, to a
// Responses provider: a call whose only result sits before it (the
// compressor's), and a call no result answers at all, with Pi's call_ ids
// and the toolu_ ids a conversation begun on Claude carries. The provider
// refuses a tool exchange that doesn't pair, as OpenAI's Responses API
// does, and each API's request is mended before it goes: every call is
// answered after it.
func TestResponsesProviderGetsEachCallAnsweredAfterIt(t *testing.T) {
	f := &fake{
		t: t,
		reply: sse(
			`data: {"type":"response.created","response":{"id":"r1","model":"m1"}}`,
			`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"OK"}]}}`,
			`data: {"type":"response.completed","response":{"id":"r1","status":"completed","output":[],"usage":{"input_tokens":5,"output_tokens":1}}}`,
		),
		refuse: func(body []byte) (int, string) {
			if refusal := openaiPairing(body); refusal != "" {
				return 400, `{"error":{"message":"` + refusal + `","type":"invalid_request_error","param":"input","code":null}}`
			}
			return 0, ""
		},
	}
	setup(t, provider.Responses, f)
	const early = "call_3fb6650014564573902ff01943f48f2e"
	const lone = "toolu_01BE1WQFDWNsGYdPjtaByLnx"
	for _, c := range []struct{ name, path, body string }{
		{"responses, result before its call", "/v1/responses", `{"model":"fake/m1","stream":true,"input":[
		  {"type":"message","role":"user","content":[{"type":"input_text","text":"go"}]},
		  {"type":"function_call_output","call_id":"` + early + `","output":"compressed: 40 turns"},
		  {"type":"function_call","call_id":"` + early + `","name":"compress","arguments":"{}"},
		  {"type":"message","role":"user","content":[{"type":"input_text","text":"go on"}]}]}`},
		{"responses, no result", "/v1/responses", `{"model":"fake/m1","stream":true,"input":[
		  {"type":"message","role":"user","content":[{"type":"input_text","text":"go"}]},
		  {"type":"function_call","call_id":"` + lone + `","name":"read","arguments":"{}"},
		  {"type":"message","role":"user","content":[{"type":"input_text","text":"go on"}]}]}`},
		{"chat, result before its call", "/v1/chat/completions", `{"model":"fake/m1","stream":true,"messages":[
		  {"role":"user","content":"go"},
		  {"role":"tool","tool_call_id":"` + early + `","content":"compressed: 40 turns"},
		  {"role":"assistant","tool_calls":[{"id":"` + early + `","type":"function","function":{"name":"compress","arguments":"{}"}}]},
		  {"role":"user","content":"go on"}]}`},
		{"chat, no result", "/v1/chat/completions", `{"model":"fake/m1","stream":true,"messages":[
		  {"role":"user","content":"go"},
		  {"role":"assistant","tool_calls":[{"id":"` + lone + `","type":"function","function":{"name":"read","arguments":"{}"}}]},
		  {"role":"user","content":"go on"}]}`},
		{"messages, result before its call", "/v1/messages", `{"model":"fake/m1","stream":true,"max_tokens":64,"messages":[
		  {"role":"user","content":[{"type":"text","text":"go"},{"type":"tool_result","tool_use_id":"` + early + `","content":"compressed: 40 turns"}]},
		  {"role":"assistant","content":[{"type":"tool_use","id":"` + early + `","name":"compress","input":{}}]},
		  {"role":"user","content":"go on"}]}`},
		{"messages, no result", "/v1/messages", `{"model":"fake/m1","stream":true,"max_tokens":64,"messages":[
		  {"role":"user","content":"go"},
		  {"role":"assistant","content":[{"type":"tool_use","id":"` + lone + `","name":"read","input":{}}]},
		  {"role":"user","content":"go on"}]}`},
	} {
		calls := f.calls
		code, out := post(t, c.path, c.body)
		if f.calls == calls {
			t.Errorf("%s: the provider was never asked: %d %s", c.name, code, out)
			continue
		}
		if code != 200 || strings.Contains(out, "No tool") {
			t.Errorf("%s: %d %s\nthe provider was sent %s", c.name, code, out, f.got)
			continue
		}
		if refusal := openaiPairing(f.got); refusal != "" {
			t.Errorf("%s: %s\n%s", c.name, refusal, f.got)
		}
		var q struct {
			Input json.RawMessage `json:"input"`
		}
		json.Unmarshal(f.got, &q)
		if strings.Contains(c.name, "before") && !strings.Contains(string(q.Input), "compressed: 40 turns") {
			t.Errorf("%s: the call's own result was lost: %s", c.name, q.Input)
		}
	}
}
