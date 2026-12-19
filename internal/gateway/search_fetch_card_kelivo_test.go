package gateway

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// kelivoCardHistory is a turn of Kelivo 1.3.9 through a relay
// (claude_history.dart with replayServerToolBlocks off): the cards magpie
// showed come back as its own calls, a tool_use with the card's id and
// Kelivo's name for it (search_web for web_search), then a tool_result
// with the card cut to 4000 characters. Beside them, a web_fetch of
// Anthropic's own sent back the same way, a call of the client's, and
// the advisor's call under an id like a card's: all three go on.
const kelivoCardHistory = `{"model":"%MODEL%","max_tokens":100,"stream":false,"messages":[
	{"role":"user","content":"read go.dev"},
	{"role":"assistant","content":[
		{"type":"text","text":"Go 1.24 came out in February."},
		{"type":"tool_use","id":"srvtoolu_magpiefetch_18a0b1c2d3e4f5a600000001","name":"web_fetch","input":{"url":"https://go.dev/doc/go1.24","offset":2000}},
		{"type":"tool_use","id":"srvtoolu_18a0b1c2d3e4f5a600000003","name":"search_web","input":{"query":"go 1.24"}}]},
	{"role":"user","content":[
		{"type":"tool_result","tool_use_id":"srvtoolu_magpiefetch_18a0b1c2d3e4f5a600000001","content":"{\"type\":\"web_fetch_result\",\"content\":\"MAGPIE_CARD_TEXT\"}"},
		{"type":"tool_result","tool_use_id":"srvtoolu_18a0b1c2d3e4f5a600000003","content":"MAGPIE_SEARCH_TEXT"}]},
	{"role":"user","content":"next"},
	{"role":"assistant","content":[
		{"type":"tool_use","id":"srvtoolu_01ANTHROPICOWN","name":"web_fetch","input":{"url":"https://go.dev/dl/"}},
		{"type":"tool_use","id":"srvtoolu_18a0b1c2d3e4f5a600000009","name":"advisor","input":{}},
		{"type":"tool_use","id":"toolu_client1","name":"read_file","input":{"path":"a"}}]},
	{"role":"user","content":[
		{"type":"tool_result","tool_use_id":"srvtoolu_01ANTHROPICOWN","content":"ANTHROPIC_FETCHED"},
		{"type":"tool_result","tool_use_id":"srvtoolu_18a0b1c2d3e4f5a600000009","content":"ADVISOR_SAID"},
		{"type":"tool_result","tool_use_id":"toolu_client1","content":"CLIENT_TOOL_RESULT"}]},
	{"role":"assistant","content":[{"type":"text","text":"read it"}]},
	{"role":"user","content":"and Go 1.25?"}]}`

var (
	kelivoGone = []string{fetchCardMark, "MAGPIE_CARD_TEXT", "MAGPIE_SEARCH_TEXT", "srvtoolu_18a0b1c2d3e4f5a600000003"}
	kelivoKept = []string{"Go 1.24 came out in February.", "srvtoolu_01ANTHROPICOWN", "ANTHROPIC_FETCHED",
		"srvtoolu_18a0b1c2d3e4f5a600000009", "ADVISOR_SAID", "toolu_client1", "CLIENT_TOOL_RESULT", "read it", "and Go 1.25?"}
)

// Only the ids magpie mints for its cards are its own: Anthropic's are
// base62, and an id one character off newID's shape is someone else's.
func TestOwnCardIDs(t *testing.T) {
	for id, want := range map[string]bool{
		"srvtoolu_magpiefetch_18a0b1c2d3e4f5a600000001": true,
		"srvtoolu_" + newID():                           true,
		"srvtoolu_18a0b1c2d3e4f5a600000003":             true,
		"srvtoolu_01WYG3ziw53XMcoyKL4XcZmE":             false,
		"srvtoolu_18a0b1c2d3e4f5a60000000":              false,
		"srvtoolu_18a0b1c2d3e4f5a6000000033":            false,
		"srvtoolu_18A0B1C2D3E4F5A600000003":             false,
		"toolu_18a0b1c2d3e4f5a600000003":                false,
		"18a0b1c2d3e4f5a600000003":                      false,
		"":                                              false,
	} {
		if got := ownCardID(id); got != want {
			t.Errorf("ownCardID(%q) = %v, want %v", id, got, want)
		}
	}
	if ownCardCall(advisorTool, "srvtoolu_18a0b1c2d3e4f5a600000009") {
		t.Error("the advisor's call was taken for a card")
	}
}

// Relayed as the client wrote it, Kelivo's history loses the cards it sent
// back as calls, with their results, and a message left with nothing.
func TestOwnCardsOutKelivo(t *testing.T) {
	got := ownCardsOut([]byte(kelivoCardHistory))
	if !json.Valid(got) {
		t.Fatalf("not JSON: %s", got)
	}
	for _, gone := range kelivoGone {
		if bytes.Contains(got, []byte(gone)) {
			t.Errorf("%q is still in the request: %s", gone, got)
		}
	}
	for _, kept := range kelivoKept {
		if !bytes.Contains(got, []byte(kept)) {
			t.Errorf("%q was lost: %s", kept, got)
		}
	}
	var msgs struct{ Messages []json.RawMessage }
	_ = json.Unmarshal(got, &msgs)
	if len(msgs.Messages) != 7 {
		t.Errorf("the message of the cards' results alone should go, leaving 7 of 8: %s", got)
	}
}

// Read into a request, for the Claude subscription and every translated
// upstream, and for the routing facts, the cards Kelivo sent back as calls
// are nothing, and the rest is as it came.
func TestKelivoCardsReadAsNothing(t *testing.T) {
	for _, facts := range []bool{false, true} {
		req, err := readAnthropic([]byte(strings.Replace(kelivoCardHistory, "%MODEL%", "m", 1)), false, facts)
		if err != nil {
			t.Fatal(err)
		}
		if len(req.Messages) != 7 {
			t.Errorf("facts %v: %d messages, want 7 (the cards' results alone go)", facts, len(req.Messages))
		}
		ids := map[string]bool{}
		for _, m := range req.Messages {
			for _, p := range m.Parts {
				ids[p.ID], ids[p.CallID] = true, true
				if strings.Contains(p.Text, "MAGPIE_") {
					t.Errorf("facts %v: a card's text was read: %+v", facts, p)
				}
			}
		}
		for id := range ids {
			if ownCardID(id) && id != "srvtoolu_18a0b1c2d3e4f5a600000009" {
				t.Errorf("facts %v: a card's call or result was read: %s", facts, id)
			}
		}
		if !facts && (!ids["srvtoolu_01ANTHROPICOWN"] || !ids["toolu_client1"] || !ids["srvtoolu_18a0b1c2d3e4f5a600000009"]) {
			t.Errorf("a call that isn't a card was lost: %v", ids)
		}
	}
}
