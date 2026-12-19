package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

const deepseekMissingThinkingErr = "The content[].thinking in the thinking mode must be passed back to the API."

// deepseekThinkingOrderCheck enforces the live-verified api.deepseek.com/anthropic
// rule (2026-12-11, deepseek-flash, 8/8): in thinking mode, a tool_use appearing
// after a server tool result block (web_search_tool_result / web_fetch_tool_result
// / any *_tool_result other than tool_result) without an intervening thinking or
// redacted_thinking block is refused with 400.
func deepseekThinkingOrderCheck(body []byte) string {
	th := gjson.GetBytes(body, "thinking.type").String()
	if th != "enabled" && th != "adaptive" {
		return ""
	}
	for _, msg := range gjson.GetBytes(body, "messages").Array() {
		if msg.Get("role").String() != "assistant" {
			continue
		}
		afterServerResult := false
		for _, blk := range msg.Get("content").Array() {
			typ := blk.Get("type").String()
			switch {
			case typ == "thinking" || typ == "redacted_thinking":
				afterServerResult = false
			case typ == "tool_use":
				if afterServerResult {
					return deepseekMissingThinkingErr
				}
			case strings.HasSuffix(typ, "_tool_result") && typ != "tool_result":
				afterServerResult = true
			}
		}
	}
	return ""
}

func deepseekBlockTypes(body []byte, msgIdx int) []string {
	var out []string
	for _, b := range gjson.GetBytes(body, fmt.Sprintf("messages.%d.content", msgIdx)).Array() {
		out = append(out, b.Get("type").String())
	}
	return out
}

// TestBlocksCallsLastServerBlocksAndOtherUpstreams verifies:
//  1. Sealed server blocks of any type (including non-hardcoded native result
//     types) stay in place after tool_use on DeepSeek's own Anthropic API.
//  2. Text after tool_use is still moved ahead of the first tool_use, both on
//     DeepSeek (alongside server blocks) and on non-DeepSeek Anthropic upstreams.
//  3. Non-DeepSeek Anthropic upstreams (api.anthropic.com, Kimi, relay) produce
//     the exact same bytes as before: ServerBlock parts are omitted and block
//     reordering for tool_use/text is unchanged.
func TestBlocksCallsLastServerBlocksAndOtherUpstreams(t *testing.T) {
	srvUse := json.RawMessage(`{"type":"server_tool_use","id":"call_00_s1","name":"web_search","input":{"query":"q"}}`)
	srvRes := json.RawMessage(`{"type":"web_search_tool_result","tool_use_id":"call_00_s1","content":[{"type":"web_search_result","title":"T","url":"https://docs.example/","encrypted_content":"ENC1"}]}`)
	srvFetchRes := json.RawMessage(`{"type":"web_fetch_tool_result","tool_use_id":"call_00_f1","content":{"type":"web_fetch_result","url":"https://docs.example/"}}`)
	srvCustomRes := json.RawMessage(`{"type":"deepseek_custom_tool_result","tool_use_id":"call_00_c1","content":[]}`)

	// 1. DeepSeek: server blocks of any ServerBlock type stay after tool_use,
	//    while trailing text still moves before the first tool_use.
	ds := dsPresetProvider(true)
	dsReq := &Request{
		MaxTokens: 4096,
		Thinking:  true,
		Messages: []Message{
			{Role: "user", Parts: []Part{{Kind: Text, Text: "check"}}},
			{Role: "assistant", Parts: []Part{
				{Kind: Thinking, Text: "plan", Signature: "SIG1"},
				{Kind: ServerBlock, Sealed: srvUse, SealedBy: sealAnthropic},
				{Kind: ToolCall, ID: "call_01_wf", Name: "web_fetch", Args: json.RawMessage(`{"url":"https://docs.example/"}`)},
				{Kind: ServerBlock, Sealed: srvRes, SealedBy: sealAnthropic},
				{Kind: ServerBlock, Sealed: srvFetchRes, SealedBy: sealAnthropic},
				{Kind: ServerBlock, Sealed: srvCustomRes, SealedBy: sealAnthropic},
				{Kind: Text, Text: "trailing note"},
			}},
			{Role: "user", Parts: []Part{{Kind: ToolResult, CallID: "call_01_wf", Text: "page text"}}},
		},
	}
	gotDS, err := buildFor(ds, provider.Anthropic, dsReq, "deepseek-flash")
	if err != nil {
		t.Fatal(err)
	}
	gotOrder := deepseekBlockTypes(gotDS, 1)
	wantOrder := []string{
		"thinking",
		"server_tool_use",
		"text",
		"tool_use",
		"web_search_tool_result",
		"web_fetch_tool_result",
		"deepseek_custom_tool_result",
	}
	if strings.Join(gotOrder, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("DeepSeek mixed order = %v, want %v\nbody=%s", gotOrder, wantOrder, gotDS)
	}
	if why := deepseekThinkingOrderCheck(gotDS); why != "" {
		t.Fatalf("DeepSeek rejected built body: %s\nbody=%s", why, gotDS)
	}

	// 2. DeepSeek sequential (no blocks after tool_use): byte-for-byte
	//    unchanged by blocksCallsLast.
	seqReq := &Request{
		MaxTokens: 4096,
		Thinking:  true,
		Messages: []Message{
			{Role: "user", Parts: []Part{{Kind: Text, Text: "check"}}},
			{Role: "assistant", Parts: []Part{
				{Kind: Thinking, Text: "first", Signature: "SIG1"},
				{Kind: Text, Text: "searching"},
				{Kind: ServerBlock, Sealed: srvUse, SealedBy: sealAnthropic},
				{Kind: ServerBlock, Sealed: srvRes, SealedBy: sealAnthropic},
				{Kind: Thinking, Text: "second", Signature: "SIG2"},
				{Kind: ToolCall, ID: "call_01_wf", Name: "web_fetch", Args: json.RawMessage(`{"url":"https://docs.example/"}`)},
			}},
			{Role: "user", Parts: []Part{{Kind: ToolResult, CallID: "call_01_wf", Text: "page text"}}},
		},
	}
	gotSeq, err := buildFor(ds, provider.Anthropic, seqReq, "deepseek-flash")
	if err != nil {
		t.Fatal(err)
	}
	wantSeqOrder := []string{"thinking", "text", "server_tool_use", "web_search_tool_result", "thinking", "tool_use"}
	if got := deepseekBlockTypes(gotSeq, 1); strings.Join(got, ",") != strings.Join(wantSeqOrder, ",") {
		t.Fatalf("DeepSeek sequential order = %v, want %v\nbody=%s", got, wantSeqOrder, gotSeq)
	}

	// 3. Non-DeepSeek Anthropic upstreams: text after tool_use is still moved
	//    ahead of tool_use, and presence of ServerBlock parts leaves the built
	//    request byte-for-byte identical to one without ServerBlock parts.
	makeNonDS := func(withServer bool) *Request {
		parts := []Part{
			{Kind: Thinking, Text: "plan", Signature: "SIG1"},
			{Kind: ToolCall, ID: "toolu_1", Name: "Read", Args: json.RawMessage(`{"path":"a.go"}`)},
			{Kind: Text, Text: "after call"},
		}
		if withServer {
			parts = []Part{
				{Kind: Thinking, Text: "plan", Signature: "SIG1"},
				{Kind: ServerBlock, Sealed: srvUse, SealedBy: sealAnthropic},
				{Kind: ToolCall, ID: "toolu_1", Name: "Read", Args: json.RawMessage(`{"path":"a.go"}`)},
				{Kind: ServerBlock, Sealed: srvRes, SealedBy: sealAnthropic},
				{Kind: Text, Text: "after call"},
			}
		}
		return &Request{
			MaxTokens: 4096,
			Thinking:  true,
			Messages: []Message{
				{Role: "user", Parts: []Part{{Kind: Text, Text: "read a.go"}}},
				{Role: "assistant", Parts: parts},
				{Role: "user", Parts: []Part{{Kind: ToolResult, CallID: "toolu_1", Text: "package main"}}},
			},
		}
	}
	for _, p := range []provider.Provider{
		{ID: "anthropic-key", Key: "k", Anthropic: "https://api.anthropic.com"},
		{ID: "kimi", Key: "k", Anthropic: "https://api.moonshot.ai/anthropic"},
		{ID: "relay", Key: "k", Anthropic: "https://relay.example/deepseek/anthropic"},
	} {
		withSrv, err := buildFor(p, provider.Anthropic, makeNonDS(true), "claude-sonnet-4-6")
		if err != nil {
			t.Fatal(err)
		}
		withoutSrv, err := buildFor(p, provider.Anthropic, makeNonDS(false), "claude-sonnet-4-6")
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(withSrv, withoutSrv) {
			t.Errorf("%s: request bytes changed when ServerBlock parts were present\nwith:    %s\nwithout: %s", p.ID, withSrv, withoutSrv)
		}
		got := deepseekBlockTypes(withoutSrv, 1)
		want := []string{"thinking", "text", "tool_use"}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s: text after tool_use was not moved before tool_use: got %v, want %v\nbody=%s", p.ID, got, want, withoutSrv)
		}
	}
}
