package gateway

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
)

// A tool the client named "spawn.agent" came back as "spawn_agent", a tool
// it never offered: Claude Code takes an MCP tool's name as [A-Za-z0-9_-]
// only, and changed it. Each tool is offered under a name Claude Code
// keeps, unique and short enough with bridgeMCPPrefix before it, and its
// calls are handed back under the name the client declared.
func TestPicaClaudeBridgeToolNameNormalization(t *testing.T) {
	long := "tools.example.com/" + strings.Repeat("very_long_segment.", 5) + "end"
	valid := regexp.MustCompile(`^[A-Za-z0-9_-]{1,52}$`)
	for _, name := range []string{"spawn.agent", "fs/read", "has space", long} {
		got := bridgeToolName(name)
		if !valid.MatchString(got) || len(got) > 52 {
			t.Errorf("bridgeToolName(%q) = %q, not a valid MCP tool name of at most 52", name, got)
		}
		if again := bridgeToolName(name); again != got {
			t.Errorf("bridgeToolName(%q) is not stable: %q then %q", name, got, again)
		}
		if got := declaredName(bridgeNames([]Tool{{Name: name}}), bridgeToolName(name)); got != name {
			t.Errorf("a call of %q (offered %q) comes back as %q", name, bridgeToolName(name), got)
		}
		if got, want := bridgeName(name), bridgeMCPPrefix+bridgeToolName(name); got != want {
			t.Errorf("bridgeName(%q) = %q, want %q", name, got, want)
		}
		if n := len(bridgeName(name)); n > 64 {
			t.Errorf("bridgeName(%q) is %d characters, past 64", name, n)
		}
	}
	if bridgeToolName("a.b") == bridgeToolName("a_b") {
		t.Errorf("a.b and a_b collide at %q", bridgeToolName("a.b"))
	}
	if got := bridgeToolName(bridgeMCPPrefix + "browser__click"); got != "browser__click" {
		t.Errorf("an already prefixed name is offered as %q, want browser__click", got)
	}
	if got, want := bridgeName(bridgeMCPPrefix+"browser__click"), bridgeMCPPrefix+"browser__click"; got != want || strings.Contains(got, bridgeMCPPrefix+bridgeMCPPrefix) {
		t.Errorf("an already prefixed name is named %q, want %q without a doubled prefix", got, want)
	}
	tools := []Tool{{Name: "a.b"}, {Name: "a_b"}, {Name: "spawn.agent"}, {Name: "Read"}}
	names := bridgeNames(tools)
	if len(names) != 2 {
		t.Errorf("bridgeNames records %v, want only the two changed names", names)
	}
	for _, changed := range []string{"a.b", "spawn.agent"} {
		if got := names[bridgeToolName(changed)]; got != changed {
			t.Errorf("bridgeNames[%q] = %q, want %q", bridgeToolName(changed), got, changed)
		}
	}
	for _, unchanged := range []string{"a_b", "Read"} {
		if _, ok := names[unchanged]; ok {
			t.Errorf("bridgeNames records unchanged name %q", unchanged)
		}
		if got := declaredName(names, unchanged); got != unchanged {
			t.Errorf("unchanged %q comes back as %q", unchanged, got)
		}
	}
}

// A client tool already prefixed with bridgeMCPPrefix ("mcp__tools__") is
// offered under the rest of its name so the run's model never sees a
// doubled mcp__tools__mcp__tools__ prefix; other servers' tools
// (mcp__linear__, mcp__image-tools__) keep their declared names under
// mcp__tools__, and ordinary tools like Read carry no "magpie" anywhere.
func TestPicaClaudeBridgeKeepsMCPNames(t *testing.T) {
	declared := []string{
		"mcp__tools__browser__click",
		"mcp__tools__vision__analyze_image",
		"mcp__linear__get_issue",
		"mcp__image-tools__generate_image",
		"Read",
	}
	var tools []Tool
	for _, n := range declared {
		tools = append(tools, Tool{Name: n})
	}
	req := &Request{Tools: tools}
	names := bridgeNames(tools)
	for i, offer := range bridgeTools(req) {
		n := declared[i]
		seen := bridgeMCPPrefix + offer.Name
		if strings.HasPrefix(n, bridgeMCPPrefix) && seen != n {
			t.Errorf("%s is shown to the run's model as %s", n, seen)
		}
		if strings.Contains(seen, bridgeMCPPrefix+bridgeMCPPrefix) {
			t.Errorf("%s is offered with %s twice: %s", n, bridgeMCPPrefix, seen)
		}
		if !strings.Contains(strings.ToLower(n), "magpie") && strings.Contains(strings.ToLower(seen), "magpie") {
			t.Errorf("%s leaked magpie into run tool name: %s", n, seen)
		}
		if got := declaredName(names, offer.Name); got != n {
			t.Errorf("a call of %s (offered %s) comes back as %s", n, offer.Name, got)
		}
		if bridgeName(n) != seen {
			t.Errorf("history and tool choice name %s as %s, the tool list as %s", n, bridgeName(n), seen)
		}
	}
	offers := bridgeTools(req)
	if offers[0].Name != "browser__click" {
		t.Errorf("mcp__tools__browser__click is offered as %q, want browser__click", offers[0].Name)
	}
	for _, i := range []int{2, 3, 4} {
		if offers[i].Name != declared[i] {
			t.Errorf("%s is offered as %q, want its declared name", declared[i], offers[i].Name)
		}
	}
	var text strings.Builder
	renderParts(nil, &text, []Part{{Kind: ToolCall, ID: "c1", Name: declared[0], Args: json.RawMessage(`{}`)}}, offeredTools(tools))
	if !strings.Contains(text.String(), "[tool call "+declared[0]+" id=c1 ") {
		t.Errorf("history tells %s as %q", declared[0], text.String())
	}
	req.ToolChoice = "name:" + declared[0]
	if got := toolChoiceAsk(req); !strings.Contains(got, "You must call the "+declared[0]+" tool.") {
		t.Errorf("tool choice %q", got)
	}
}

// A named tool_choice offers only the chosen tool, under the name Claude
// Code can call, and the history names that call as offered.
func TestPicaClaudeBridgeToolChoiceOffersDeclaredName(t *testing.T) {
	long := "tools.example.com/" + strings.Repeat("very_long_segment.", 5) + "end"
	req := &Request{Tools: []Tool{{Name: "a.b"}, {Name: "a_b"}, {Name: long}}, ToolChoice: "name:a.b"}
	offer := bridgeTools(req)
	validRe := regexp.MustCompile(`^[A-Za-z0-9_-]{1,52}$`)
	if len(offer) != 1 || !validRe.MatchString(offer[0].Name) || offer[0].Name == "a_b" {
		t.Fatalf("tool_choice a.b offers %+v", offer)
	}
	if got, want := toolChoiceAsk(req), "You must call the "+bridgeMCPPrefix+offer[0].Name+" tool."; !strings.Contains(got, want) {
		t.Errorf("tool choice %q, want %q", got, want)
	}
	var text strings.Builder
	renderParts(nil, &text, []Part{
		{Kind: ToolCall, ID: "c1", Name: "a.b", Args: json.RawMessage(`{}`)},
		{Kind: ToolCall, ID: "c2", Name: long, Args: json.RawMessage(`{}`)},
	}, offeredTools(req.Tools))
	if !strings.Contains(text.String(), "[tool call "+bridgeMCPPrefix+offer[0].Name+" id=c1 ") {
		t.Errorf("history tells a.b otherwise than it is offered (%s): %q", offer[0].Name, text.String())
	}
	if !strings.Contains(text.String(), "[tool call "+bridgeMCPPrefix+bridgeToolName(long)+" id=c2 ") || len(bridgeMCPPrefix+bridgeToolName(long)) > 64 {
		t.Errorf("history tells the long name as %q", text.String())
	}
}

// A tool name the client declared comes back unchanged on every API the
// bridge serves, streamed or whole, after Claude Code has rewritten it to
// the MCP characters it takes.
func TestPicaClaudeBridgeToolNamesRoundTrip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script stands in for Claude Code")
	}
	long := "tools.example.com/" + strings.Repeat("very_long_segment.", 5) + "end"
	declared := []string{
		"spawn.agent",
		"fs/read",
		"has space",
		long,
		"a.b",
		"a_b",
		"mcp__tools__browser__click",
		"mcp__image-tools__generate_image",
	}

	dir := t.TempDir()
	offered := filepath.Join(dir, "offered")
	// Claude Code as it treats an MCP tool's name: what isn't
	// [A-Za-z0-9_-] becomes "_". It calls every tool it was offered, in
	// one message of its stream, or whole when asked to.
	script := `#!/bin/sh
for a in "$@"; do
  case "$a" in *mcpServers*) tp=$(printf '%s' "$a" | sed 's/.*"\([^"]*tools\.json\)".*/\1/');; esac
done
while read -r line; do
  grep -o '"name":"[^"]*"' "$tp" | sed 's/"name":"//; s/"$//' > ` + offered + `
  names=$(tr -c 'A-Za-z0-9_\n-' '_' < ` + offered + `)
  case "$line" in
  *wholeplease*)
    content="" i=0
    for n in $names; do
      i=$((i+1))
      [ -n "$content" ] && content="$content,"
      content="$content"'{"type":"tool_use","id":"toolu_'$i'","name":"__PICA_BRIDGE_PREFIX__'$n'","input":{"n":'$i'}}'
    done
    echo '{"type":"assistant","message":{"id":"m","model":"claude-sonnet-5","content":['"$content"'],"stop_reason":"tool_use","usage":{"output_tokens":3}}}' ;;
  *)
    echo '{"type":"stream_event","event":{"type":"message_start","message":{"id":"m","model":"claude-sonnet-5","usage":{"input_tokens":1}}}}'
    i=0
    for n in $names; do
      echo '{"type":"stream_event","event":{"type":"content_block_start","index":'$i',"content_block":{"type":"tool_use","id":"toolu_'$i'","name":"__PICA_BRIDGE_PREFIX__'$n'"}}}'
      echo '{"type":"stream_event","event":{"type":"content_block_delta","index":'$i',"delta":{"type":"input_json_delta","partial_json":"{\"n\":'$i'}"}}}'
      echo '{"type":"stream_event","event":{"type":"content_block_stop","index":'$i'}}'
      i=$((i+1))
    done
    echo '{"type":"stream_event","event":{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":3}}}'
    echo '{"type":"stream_event","event":{"type":"message_stop"}}' ;;
  esac
done
`
	script = strings.ReplaceAll(script, "__PICA_BRIDGE_PREFIX__", bridgeMCPPrefix)
	testenv.Program(t, filepath.Join(dir, "claude"), script)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	runsEndWithTest(t, dir)

	tools := func(f func(string) string) string {
		var out []string
		for _, n := range declared {
			q, _ := json.Marshal(n)
			out = append(out, f(string(q)))
		}
		return strings.Join(out, ",")
	}
	bodies := map[provider.Protocol]func(say string, stream bool) string{
		provider.Anthropic: func(say string, stream bool) string {
			return fmt.Sprintf(`{"model":"claude-sonnet-5","max_tokens":100,"stream":%t,"messages":[{"role":"user","content":%q}],"tools":[%s]}`, stream, say,
				tools(func(q string) string { return `{"name":` + q + `,"input_schema":{"type":"object"}}` }))
		},
		provider.Chat: func(say string, stream bool) string {
			return fmt.Sprintf(`{"model":"claude-sonnet-5","stream":%t,"messages":[{"role":"user","content":%q}],"tools":[%s]}`, stream, say,
				tools(func(q string) string {
					return `{"type":"function","function":{"name":` + q + `,"parameters":{"type":"object"}}}`
				}))
		},
		provider.Responses: func(say string, stream bool) string {
			return fmt.Sprintf(`{"model":"claude-sonnet-5","stream":%t,"input":%q,"tools":[%s]}`, stream, say,
				tools(func(q string) string { return `{"type":"function","name":` + q + `,"parameters":{"type":"object"}}` }))
		},
	}
	paths := map[provider.Protocol]string{provider.Anthropic: "/v1/messages", provider.Chat: "/v1/chat/completions", provider.Responses: "/v1/responses"}
	nameRe := regexp.MustCompile(`"name":"((?:[^"\\]|\\.)*)"`)
	validRe := regexp.MustCompile(`^[A-Za-z0-9_-]{1,52}$`)
	p := provider.Provider{ID: "claude", Account: &provider.Account{Agent: "claude", User: "u"}}
	for _, from := range []provider.Protocol{provider.Anthropic, provider.Chat, provider.Responses} {
		for _, stream := range []bool{false, true} {
			for _, say := range []string{"call them", "call them wholeplease"} {
				what := fmt.Sprintf("%s stream=%t %q", from, stream, say)
				s := New()
				body := bodies[from](say, stream)
				rec := httptest.NewRecorder()
				var u Usage
				if code, msg := s.serveClaudeSubscription(rec, httptest.NewRequest("POST", paths[from], strings.NewReader(body)), from, p, "claude-sonnet-5", []byte(body), &u); code != 200 {
					s.subscription.abortAll()
					t.Fatalf("%s: %d %s", what, code, msg)
				}
				s.subscription.abortAll()
				var got []string
				for _, m := range nameRe.FindAllStringSubmatch(rec.Body.String(), -1) {
					var n string
					_ = json.Unmarshal([]byte(`"`+m[1]+`"`), &n)
					if !slices.Contains(got, n) {
						got = append(got, n)
					}
				}
				slices.Sort(got)
				want := slices.Sorted(slices.Values(declared))
				if !slices.Equal(got, want) {
					t.Errorf("%s: the calls name %q, want the declared %q: %s", what, got, want, rec.Body)
				}
				b, _ := os.ReadFile(offered)
				names := strings.Fields(strings.ReplaceAll(string(b), " ", "\x00"))
				seen := map[string]bool{}
				for _, n := range names {
					if !validRe.MatchString(n) || seen[n] {
						t.Errorf("%s: Claude Code was offered %q, which isn't a valid, unique MCP tool name of at most 52: %q", what, n, names)
					}
					seen[n] = true
				}
				if len(names) != len(declared) {
					t.Errorf("%s: offered %d tools, want %d: %q", what, len(names), len(declared), names)
				}
				if !slices.Contains(names, "browser__click") || !slices.Contains(names, "mcp__image-tools__generate_image") {
					t.Errorf("%s: offered names %q don't keep the Pica MCP names as expected", what, names)
				}
			}
		}
	}
}
