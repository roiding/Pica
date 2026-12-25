package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/budget"
	"github.com/yetone/magpie/internal/mcpauth/mcpauthtest"
	"github.com/yetone/magpie/internal/usage"
)

func contractLoggedRows(t *testing.T) ([]usage.Record, string) {
	t.Helper()
	b, err := os.ReadFile(usage.Path())
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []usage.Record
	sc := bufio.NewScanner(strings.NewReader(string(b)))
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var r usage.Record
		if json.Unmarshal(sc.Bytes(), &r) == nil {
			out = append(out, r)
		}
	}
	return out, string(b)
}

func contractMCPRows(t *testing.T) []usage.Record {
	t.Helper()
	all, _ := contractLoggedRows(t)
	var out []usage.Record
	for _, r := range all {
		if r.Source == usage.SourceMCP {
			out = append(out, r)
		}
	}
	return out
}

func contractKeyHeldToMCP(t *testing.T, name string, mcp ...string) string {
	t.Helper()
	keys, secrets := newCaller(t, name)
	if _, err := access.Update("mcp-key", access.Change{Key: keys[0].ID, MCP: mcp}); err != nil {
		t.Fatal(err)
	}
	return secrets[0]
}

func contractManyHubTools(n int) []HubTool {
	ts := []HubTool{{Server: "github", Tool: "create_issue", Spec: hubSpec("create_issue")}}
	for i := 1; len(ts) < n; i++ {
		name := "op" + string(rune('a'+i%26))
		ts = append(ts, HubTool{Server: "fs", Tool: name, Spec: hubSpec(name)})
	}
	return ts
}

func contractListedNames(t *testing.T, m mcpReply) []string {
	t.Helper()
	var out []string
	for _, tool := range m.Result.Tools {
		out = append(out, tool.Name)
	}
	return out
}

func contractInitInstructions(t *testing.T, body string) string {
	t.Helper()
	var m struct {
		Result struct{ Instructions string }
	}
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return m.Result.Instructions
}

const contractHubInit = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`

// A hub tool call is a request-log row naming the real server and agent,
// with arguments left out; failures are kept. MCP calls ride the probe
// lane and do not consume a gateway key's call limit.
func TestMCPHubCallIsARequestRow(t *testing.T) {
	fresh(t)
	f := &fakeHub{on: true, tools: map[string][]HubTool{
		"claude": {{Server: "github", Tool: "create_issue", Spec: hubSpec("create_issue")}, {Server: "fs", Tool: "read", Spec: hubSpec("read")}},
	}}
	f.call = func(_ context.Context, server, tool string) (json.RawMessage, error) {
		if server == "fs" {
			return nil, errors.New("fs is down")
		}
		return json.RawMessage(`{"content":[{"type":"text","text":"done"}]}`), nil
	}
	withHub(t, f)
	h := lanGuard(New().Handler())
	readMCP(t, hubPost(h, "claude", here, toolsCall("github__create_issue", `{"q":"secret-plum-title"}`)))
	readMCP(t, hubPost(h, "claude", here, toolsCall("fs__read", `{"q":"x"}`)))
	readMCP(t, hubPost(h, "claude", here, toolsList))
	rows := contractMCPRows(t)
	if len(rows) != 2 {
		t.Fatalf("rows %+v", rows)
	}
	if r := rows[0]; r.Requested != "github__create_issue" || r.Host != "github" || r.Agent != "claude" || r.Error != "" || r.Provider != "" {
		t.Fatalf("hub row %+v", r)
	}
	if r := rows[1]; r.Host != "fs" || !strings.Contains(r.Error, "fs is down") {
		t.Fatalf("failed hub row %+v", r)
	}
	if _, text := contractLoggedRows(t); strings.Contains(text, "secret-plum-title") {
		t.Fatalf("arguments kept: %s", text)
	}
}

func TestMCPCallCountsInNoKeyLimit(t *testing.T) {
	fresh(t)
	f := &fakeHub{on: true, tools: map[string][]HubTool{"claude": {{Server: "fs", Tool: "read", Spec: hubSpec("read")}}}}
	withHub(t, f)
	keys, secrets := newCaller(t, "Capped")
	lim := &access.Limit{Period: "day", Tokens: 700}
	setLimit(t, keys[0].ID, lim)
	h := lanGuard(New().Handler())
	st := budget.Of(access.Key{ID: keys[0].ID, Limit: lim}, time.Now())
	if st == nil || st.Calls != 0 {
		t.Fatalf("before: %+v", st)
	}
	m := readMCP(t, hubPost(h, "claude", here, toolsCall("fs__read", `{"q":"x"}`), "Authorization", "Bearer "+secrets[0]))
	if m.Result.IsError || len(f.ran()) != 1 {
		t.Fatalf("call: %+v %v", m, f.ran())
	}
	if rows := contractMCPRows(t); len(rows) != 1 || rows[0].CallerKeyID != keys[0].ID {
		t.Fatalf("rows %+v", rows)
	}
	if st := budget.Of(access.Key{ID: keys[0].ID, Limit: lim}, time.Now()); st == nil || st.Calls != 0 {
		t.Fatalf("an MCP call counted: %+v", st)
	}
}

// A tool call to one of Pica's own MCP servers is a request-log row of its
// own, apart from the model requests: it names the tool, its server and
// whether it worked, and never keeps the arguments. Every tool call is a
// row, including one that answers with an error.
func TestPicaOwnMCPCallIsAudited(t *testing.T) {
	fresh(t)
	f := withSettingsTools(t)
	h := lanGuard(New().Handler())
	const secret = "secret-plum-value"
	call := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"set_setting","arguments":{"value":"` + secret + `"}}}`
	m := readMCP(t, mcpPostTo(h, SettingsMCPPath, "127.0.0.1:50000", call))
	if m.Error != nil || m.Result.IsError {
		t.Fatalf("call: %+v", m)
	}
	old := SettingsMCP
	SettingsMCP = failingSettings{old}
	t.Cleanup(func() { SettingsMCP = old })
	if w := mcpPostTo(h, SettingsMCPPath, "127.0.0.1:50000",
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_config","arguments":{}}}`); w.Code != http.StatusOK {
		t.Fatalf("failed tool call: %d %s", w.Code, w.Body)
	}
	if len(f.calls) != 1 || f.calls[0] != `set_setting {"value":"`+secret+`"}` {
		t.Fatalf("the tool was called with %q", f.calls)
	}
	rows := contractMCPRows(t)
	if len(rows) != 2 {
		t.Fatalf("MCP rows %+v", rows)
	}
	if r := rows[0]; r.Requested != "set_setting" || r.Host != settingsServerName || r.Endpoint != SettingsMCPPath ||
		r.Kind != usage.KindMCP || r.Error != "" || r.Time.IsZero() || !r.IsProbe() {
		t.Fatalf("call row %+v", r)
	}
	if r := rows[1]; r.Requested != "get_config" || r.Host != settingsServerName || r.Endpoint != SettingsMCPPath ||
		r.Kind != usage.KindMCP || r.Error != "settings said no" {
		t.Fatalf("failed call row %+v", r)
	}
	if _, text := contractLoggedRows(t); strings.Contains(text, secret) {
		t.Fatalf("the call's arguments were kept: %s", text)
	}
}

type failingSettings struct{ SettingsTools }

func (f failingSettings) Call(context.Context, string, json.RawMessage) (string, error) {
	return "", errors.New("settings said no")
}

// A gateway key's MCP scope is enforced on the hub: servers and tools it
// isn't given are hidden and refused, and a server granted whole still
// runs tools it listed after the grant. A key with no scope sees all.
func TestKeyMCPHub(t *testing.T) {
	fresh(t)
	tools := []HubTool{
		{Server: "github", Tool: "create_issue", Spec: hubSpec("create_issue")},
		{Server: "github", Tool: "delete_repo", Spec: hubSpec("delete_repo")},
		{Server: "fs", Tool: "read", Spec: hubSpec("read")},
		{Server: "linear", Tool: "list_issues", Spec: hubSpec("list_issues")},
	}
	servers := []HubServer{
		{Name: "github", Known: true, Tools: []HubToolNote{{Name: "create_issue", About: "Opens an issue"}, {Name: "delete_repo", About: "Deletes a repository"}}},
		{Name: "fs", Known: true, Tools: []HubToolNote{{Name: "read", About: "Reads a file"}}},
		{Name: "linear", Known: true, About: "Linear's issues", Tools: []HubToolNote{{Name: "list_issues", About: "Lists issues"}}},
	}
	f := &fakeHub{on: true, tools: map[string][]HubTool{"claude": tools}, servers: map[string][]HubServer{"claude": servers}}
	withHub(t, f)
	h := lanGuard(New().Handler())
	held := contractKeyHeldToMCP(t, "Held", "github/create_issue", "fs")
	key := []string{"Authorization", "Bearer " + held}

	if got := contractListedNames(t, readMCP(t, hubPost(h, "claude", here, toolsList, key...))); !slices.Equal(got, []string{"github__create_issue", "fs__read", hubCodeTool}) {
		t.Fatalf("listed %v", got)
	}
	say := contractInitInstructions(t, hubPost(h, "claude", here, contractHubInit, key...).Body.String())
	if !strings.Contains(say, "create_issue") || strings.Contains(say, "delete_repo") || strings.Contains(say, "linear") {
		t.Fatalf("instructions: %s", say)
	}
	for _, name := range []string{"github__delete_repo", "linear__list_issues", "linear__other", "github__other"} {
		m := readMCP(t, hubPost(h, "claude", here, toolsCall(name, `{}`), key...))
		if m.Error == nil || !strings.Contains(m.Error.Message, "unknown tool "+name) {
			t.Errorf("%s: %+v", name, m)
		}
	}
	if m := readMCP(t, hubPost(h, "claude", here, toolsCall("fs__write", `{}`), key...)); m.Error != nil || m.Result.Content[0].Text != "ran fs write" {
		t.Fatalf("fs__write: %+v", m)
	}
	if m := readMCP(t, hubPost(h, "claude", here, toolsCall("github__create_issue", `{}`), key...)); m.Error != nil || m.Result.IsError {
		t.Fatalf("github__create_issue: %+v", m)
	}
	if got := contractListedNames(t, readMCP(t, hubPost(h, "claude", here, toolsList))); len(got) != len(tools)+1 {
		t.Fatalf("no key: %v", got)
	}
}

// With more tools than an agent gets whole, the hub lists find_tools and
// call_tool; find returns a matching tool's parameters, call_tool runs it
// by several common client spellings, and lookup arguments never reach
// usage as tool-call rows.
func TestHubMCPToolsOnDemand(t *testing.T) {
	fresh(t)
	tools := contractManyHubTools(hubOnDemandOver + 2)
	tools[0].Spec["description"] = json.RawMessage(`"Open an issue on GitHub."`)
	servers := []HubServer{
		{Name: "github", Known: true, Tools: []HubToolNote{{Name: "create_issue", About: "Open an issue on GitHub."}}},
		{Name: "fs", Known: true},
	}
	for _, tool := range tools[1:] {
		servers[1].Tools = append(servers[1].Tools, HubToolNote{Name: tool.Tool})
	}
	f := &fakeHub{on: true, tools: map[string][]HubTool{"opencode": tools}, servers: map[string][]HubServer{"opencode": servers}}
	withHub(t, f)
	h := lanGuard(New().Handler())

	say := contractInitInstructions(t, hubPost(h, "opencode", here, contractHubInit).Body.String())
	if !strings.Contains(say, "on demand") || !strings.Contains(say, "create_issue") {
		t.Fatalf("instructions: %s", say)
	}
	if got := contractListedNames(t, readMCP(t, hubPost(h, "opencode", here, toolsList))); !slices.Equal(got, []string{hubFindTool, hubCallTool, hubCodeTool}) {
		t.Fatalf("listed %v", got)
	}
	found := readMCP(t, hubPost(h, "opencode", here, toolsCall(hubFindTool, `{"query":"open an issue"}`)))
	if found.Result.IsError || len(found.Result.Content) == 0 || !strings.Contains(found.Result.Content[0].Text, `"github__create_issue"`) {
		t.Fatalf("find: %+v", found)
	}
	for _, args := range []string{
		`{"name":"github__create_issue","arguments":{"title":"a"}}`,
		`{"name":"create_issue","arguments":{"title":"a"}}`,
		`{"name":"magpie__github_create_issue","arguments":{"title":"a"}}`,
	} {
		ran := readMCP(t, hubPost(h, "opencode", here, toolsCall(hubCallTool, args)))
		if ran.Result.IsError || !strings.Contains(ran.Result.Content[0].Text, "github") || !strings.Contains(ran.Result.Content[0].Text, "create_issue") {
			t.Fatalf("call_tool %s: %+v", args, ran)
		}
	}
	for _, c := range f.ran() {
		if c != `opencode github create_issue {"title":"a"}` {
			t.Fatalf("ran %q", c)
		}
	}
	missed := readMCP(t, hubPost(h, "opencode", here, toolsCall(hubCallTool, `{"name":"create_isue"}`)))
	if !missed.Result.IsError || !strings.Contains(missed.Result.Content[0].Text, "github__create_issue") {
		t.Fatalf("an unknown name: %+v", missed)
	}
	rows := contractMCPRows(t)
	if len(rows) == 0 || !slices.ContainsFunc(rows, func(r usage.Record) bool { return r.Requested == "github__create_issue" && r.Host == "github" }) ||
		slices.ContainsFunc(rows, func(r usage.Record) bool { return r.Requested == hubCallTool && r.Error == "" }) {
		t.Fatalf("rows %+v", rows)
	}
}

// The address for any other app opts into on-demand tools only with the
// explicit query; without it, or below the threshold, tools stay whole.
func TestHubMCPOtherAppsAskForToolsOnDemand(t *testing.T) {
	fresh(t)
	many := contractManyHubTools(hubOnDemandOver + 2)
	f := &fakeHub{on: true, tools: map[string][]HubTool{"": many},
		servers: map[string][]HubServer{"": {{Name: "github", Known: true, Tools: []HubToolNote{{Name: "create_issue", About: "Opens a new issue"}}}}}}
	withHub(t, f)
	h := lanGuard(New().Handler())
	asked := HubMCPAll + "?" + HubOnDemandQuery
	if got := contractListedNames(t, readMCP(t, hubPostAt(h, asked, here, toolsList))); !slices.Equal(got, []string{hubFindTool, hubCallTool, hubCodeTool}) {
		t.Fatalf("asked for them on demand, listed %v", got)
	}
	ran := readMCP(t, hubPostAt(h, asked, here, toolsCall(hubCallTool, `{"name":"github__create_issue","arguments":{"title":"a"}}`)))
	if ran.Result.IsError || !strings.Contains(ran.Result.Content[0].Text, "github") || !strings.Contains(ran.Result.Content[0].Text, "create_issue") {
		t.Fatalf("call_tool: %+v", ran)
	}
	if got := contractListedNames(t, readMCP(t, hubPostAt(h, HubMCPAll, here, toolsList))); len(got) != len(many)+1 {
		t.Fatalf("not asked, listed %v", got)
	}
}

// A tool a server marks always loaded stays whole beside the on-demand
// tools, with its _meta, so the agent can declare it to its model.
func TestHubOnDemandKeepsAlwaysLoaded(t *testing.T) {
	fresh(t)
	tools := contractManyHubTools(hubOnDemandOver + 2)
	pub := map[string]json.RawMessage{
		"name":        json.RawMessage(`"pinned"`),
		"description": json.RawMessage(`"A tool the server marks always loaded."`),
		"inputSchema": json.RawMessage(`{"type":"object"}`),
		"_meta":       json.RawMessage(`{"anthropic/alwaysLoad":true,"antigravity/alwaysLoad":true}`),
	}
	tools = append(tools, HubTool{Server: "demo", Tool: "pinned", Spec: pub})
	withHub(t, &fakeHub{on: true, tools: map[string][]HubTool{"opencode": tools}})
	h := lanGuard(New().Handler())
	body := hubPost(h, "opencode", here, toolsList).Body.String()
	want := HubToolName("demo", "pinned")
	if got := contractListedNames(t, readMCP(t, hubPost(h, "opencode", here, toolsList))); !slices.Equal(got, []string{hubFindTool, hubCallTool, want, hubCodeTool}) {
		t.Fatalf("listed %v", got)
	}
	if !strings.Contains(body, `"anthropic/alwaysLoad":true`) || !strings.Contains(body, `"antigravity/alwaysLoad":true`) {
		t.Fatalf("the always-loaded tool's _meta is gone: %s", body)
	}
	delete(pub, "_meta")
	if got := contractListedNames(t, readMCP(t, hubPost(h, "opencode", here, toolsList))); !slices.Equal(got, []string{hubFindTool, hubCallTool, hubCodeTool}) {
		t.Fatalf("without the mark, listed %v", got)
	}
}

// A body past an MCP route's limit is refused whole: padding or a second
// JSON-RPC message after the limit cannot slip through another parse.
// A body exactly at the limit still works, with or without Content-Length.
func TestMCPRouteRejectsOversizedBody(t *testing.T) {
	for _, tc := range []struct {
		name  string
		path  string
		limit int
	}{
		{"hub", HubMCPPath + "claude", hubBody},
		{"tools", ToolsMCPPath, toolsMCPBody},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			h := lanGuard(New().Handler())
			call := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
			bounded := call + strings.Repeat(" ", tc.limit-len(call))
			post := func(body string, length int64) *httptest.ResponseRecorder {
				t.Helper()
				r := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(body))
				r.RemoteAddr, r.Host = here, "127.0.0.1:3425"
				r.ContentLength = length
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				return w
			}
			if w := post(bounded, -1); w.Code != http.StatusOK {
				t.Fatalf("a body exactly at the limit must work: %d %s", w.Code, w.Body)
			}
			for _, suffix := range []string{" ", `{"jsonrpc":"2.0","id":2,"method":"ping"}`} {
				body := bounded + suffix
				for _, length := range []int64{-1, int64(len(body))} {
					if w := post(body, length); w.Code != http.StatusRequestEntityTooLarge {
						t.Errorf("a %d-byte body (Content-Length %d) past the %d-byte limit: got HTTP %d; reply %.200s", len(body), length, tc.limit, w.Code, w.Body)
					}
				}
			}
		})
	}
}

func TestSettingsMCPRejectsOversizedBody(t *testing.T) {
	fresh(t)
	h := lanGuard(New().Handler())
	const limit = 1 << 20
	call := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	bounded := call + strings.Repeat(" ", limit-len(call))
	post := func(body string, length int64) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, SettingsMCPPath, strings.NewReader(body))
		r.RemoteAddr, r.Host = here, "127.0.0.1:3425"
		r.ContentLength = length
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := post(bounded, -1); w.Code != http.StatusOK {
		t.Fatalf("a body exactly at the limit must work: %d %s", w.Code, w.Body)
	}
	for _, suffix := range []string{" ", `{"jsonrpc":"2.0","id":2,"method":"ping"}`} {
		body := bounded + suffix
		for _, length := range []int64{-1, int64(len(body))} {
			if w := post(body, length); w.Code != http.StatusRequestEntityTooLarge {
				t.Errorf("a %d-byte body (Content-Length %d) past %d bytes: got HTTP %d", len(body), length, limit, w.Code)
			}
		}
	}
}

func TestSettingsMCPKeyAllowsOnlyGrantedTools(t *testing.T) {
	fresh(t)
	h := lanGuard(New().Handler())
	held := contractKeyHeldToMCP(t, "Held", settingsServerName+"/get_config")
	call := func(body string, hdr ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, SettingsMCPPath, strings.NewReader(body))
		r.RemoteAddr, r.Host = here, "127.0.0.1:3425"
		r.Header.Set("Content-Type", "application/json")
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := call(toolsList, "Authorization", "Bearer "+held); w.Code != http.StatusOK {
		t.Fatalf("settings list: %d %s", w.Code, w.Body)
	}
	if m := readMCP(t, call(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"set_setting","arguments":{}}}`, "Authorization", "Bearer "+held)); m.Error == nil || !strings.Contains(m.Error.Message, "may not use the tool set_setting") {
		t.Fatalf("a tool the key wasn't given: %+v", m)
	}
}

func TestMCPProxyRejectsOversizedBody(t *testing.T) {
	fresh(t)
	f := mcpauthtest.New(t)
	f.SignIn(t, "neon")
	gw := httptest.NewServer(New().Handler())
	t.Cleanup(gw.Close)
	const limit = 32 << 20
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call"}`
	bounded := call + strings.Repeat(" ", limit-len(call))
	post := func(body string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, gw.URL+"/mcp/neon", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := post(bounded); code != http.StatusOK {
		t.Fatalf("a body exactly at the limit must go through: %d", code)
	}
	n := len(f.Calls)
	if code := post(bounded + " "); code != http.StatusRequestEntityTooLarge {
		t.Errorf("a body one byte past the limit: got HTTP %d, want 413", code)
	}
	if len(f.Calls) != n {
		t.Errorf("an oversized body reached the server: %q", f.Calls[n:])
	}
}

func TestKeyMCPProxy(t *testing.T) {
	fresh(t)
	f := mcpauthtest.New(t)
	f.SignIn(t, "neon")
	h := lanGuard(New().Handler())
	call := func(secret, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/mcp/neon", strings.NewReader(body))
		r.RemoteAddr, r.Host = here, "127.0.0.1:3425"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("Authorization", "Bearer "+secret)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	other := contractKeyHeldToMCP(t, "Other", "github")
	some := contractKeyHeldToMCP(t, "Some", "neon/run_sql")
	if w := call(other, toolsList); w.Code != http.StatusForbidden || len(f.Calls) != 0 {
		t.Fatalf("a key not given neon: %d %s, calls %v", w.Code, w.Body, f.Calls)
	}
	m := readMCP(t, call(some, toolsCall("delete_branch", `{}`)))
	if m.Error == nil || m.Error.Code != -32602 || !strings.Contains(m.Error.Message, "may not use the tool delete_branch") || len(f.Calls) != 0 {
		t.Fatalf("a call of another tool: %+v, calls %v", m, f.Calls)
	}
	if w := call(some, `[`+toolsCall("run_sql", `{}`)+`,`+toolsCall("delete_branch", `{}`)+`]`); w.Code != http.StatusForbidden || len(f.Calls) != 0 {
		t.Fatalf("a batch: %d %s, calls %v", w.Code, w.Body, f.Calls)
	}
	if w := call(some, `{"jsonrpc":`); w.Code != http.StatusBadRequest || len(f.Calls) != 0 {
		t.Fatalf("a malformed body: %d %s, calls %v", w.Code, w.Body, f.Calls)
	}
	w := call(some, toolsCall("run_sql", `{}`))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "notifications/progress") || !strings.Contains(w.Body.String(), `"id":3,"result"`) {
		t.Fatalf("run_sql: %d %s", w.Code, w.Body)
	}
	if !slices.Equal(f.Calls, []string{"POST tools/call "}) {
		t.Fatalf("calls %q", f.Calls)
	}
}

func TestKeyMCPRun(t *testing.T) {
	fresh(t)
	const list = `{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"read","inputSchema":{"type":"object"}},{"name":"write","inputSchema":{"type":"object"}}]}}`
	var got []string
	was := RunMCP
	RunMCP = func(w http.ResponseWriter, r *http.Request, name string) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, name+" "+string(b))
		if r.Header.Get("X-Stream") == "" {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, list)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		ev := "event: message\nid: 7\ndata: " + list + "\n\n"
		note := "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\n\n"
		for _, part := range []string{note[:9], note[9:] + ev[:30], ev[30:70], ev[70:]} {
			io.WriteString(w, part)
			w.(http.Flusher).Flush()
		}
	}
	t.Cleanup(func() { RunMCP = was })
	h := lanGuard(New().Handler())
	call := func(secret, body string, stream bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/mcp/run/fs", strings.NewReader(body))
		r.RemoteAddr, r.Host = here, "127.0.0.1:3425"
		r.Header.Set("Content-Type", "application/json")
		if secret != "" {
			r.Header.Set("Authorization", "Bearer "+secret)
		}
		if stream {
			r.Header.Set("X-Stream", "1")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	some := contractKeyHeldToMCP(t, "Some", "fs/read")
	if names := contractListedNames(t, readMCP(t, call(some, toolsList, false))); !slices.Equal(names, []string{"read"}) {
		t.Fatalf("JSON lists %v", names)
	}
	w := call(some, toolsList, true)
	if body := w.Body.String(); !strings.Contains(body, `"name":"read"`) || strings.Contains(body, `"name":"write"`) || !strings.Contains(body, "notifications/progress") {
		t.Fatalf("the stream: %q", body)
	}
	m := readMCP(t, call(some, toolsCall("write", `{"path":"/etc/hosts"}`), false))
	if m.Error == nil || !strings.Contains(m.Error.Message, "may not use the tool write") {
		t.Fatalf("a call of write: %+v", m)
	}
	if len(got) != 2 || got[0] != `fs {"id":2,"jsonrpc":"2.0","method":"tools/list"}` {
		t.Fatalf("the server got %q", got)
	}
	if w := call(contractKeyHeldToMCP(t, "Other", "github"), toolsList, false); w.Code != http.StatusForbidden || len(got) != 2 {
		t.Fatalf("a key not given fs: %d %s", w.Code, w.Body)
	}
	for _, secret := range []string{contractKeyHeldToMCP(t, "Whole", "fs"), contractKeyHeldToMCP(t, "Free"), ""} {
		if names := contractListedNames(t, readMCP(t, call(secret, toolsList, false))); len(names) != 2 {
			t.Fatalf("%q lists %v", secret, names)
		}
	}
}

func TestKeyMCPFilterRefusesUnreadable(t *testing.T) {
	rec := httptest.NewRecorder()
	f := &mcpToolsFilter{w: rec, keep: func(string) bool { return false }}
	f.Header().Set("Content-Type", "application/json")
	f.Header().Set("Content-Encoding", "zstd")
	f.WriteHeader(http.StatusOK)
	f.Write([]byte(`{"result":{"tools":[{"name":"x"}]}}`))
	f.finish()
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), `"x"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestKeyMCPRelayReadsOneWay(t *testing.T) {
	fresh(t)
	var got []string
	was := RunMCP
	RunMCP = func(w http.ResponseWriter, r *http.Request, name string) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, string(b))
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"jsonrpc":"2.0","id":3,"result":{}}`)
	}
	t.Cleanup(func() { RunMCP = was })
	h := lanGuard(New().Handler())
	some := contractKeyHeldToMCP(t, "Some", "fs/read")
	call := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/mcp/run/fs", strings.NewReader(body))
		r.RemoteAddr, r.Host = here, "127.0.0.1:3425"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+some)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, body := range []string{
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"write","NAME":"read"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"write","nAme":"read","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","METHOD":"ping","params":{"name":"write"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"write"},"Params":{"name":"read"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"write"},"paramſ":{"name":"read"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":["write"]}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":7}}`,
		`[{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"write","NAME":"read"}}]`,
		`[]`,
		`null`,
	} {
		if w := call(body); w.Code == http.StatusOK && !strings.Contains(w.Body.String(), "may not use the tool") || len(got) != 0 {
			t.Fatalf("%s: %d %s, the server got %q", body, w.Code, w.Body, got)
		}
	}
	for _, c := range []struct{ body, want string }{
		{`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"write","name":"read"}}`, `{"id":3,"jsonrpc":"2.0","method":"tools/call","params":{"name":"read"}}`},
		{`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"write"},"method":"tools/list"}`, `{"id":3,"jsonrpc":"2.0","method":"tools/list","params":{"name":"write"}}`},
	} {
		got = nil
		if w := call(c.body); w.Code != http.StatusOK || len(got) != 1 || got[0] != c.want {
			t.Fatalf("%s: %d %s, the server got %q", c.body, w.Code, w.Body, got)
		}
	}
}
