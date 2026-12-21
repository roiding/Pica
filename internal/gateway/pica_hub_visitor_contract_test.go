package gateway

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/access"
)

// A caller on another computer, by any gateway key, is never given a
// server that acts as this computer's user. A key held to some models is
// not given a program run here either, from another computer. Neither is
// listed, and neither runs when called by name.
func TestPicaHubVisitorHereOnlyAndProgram(t *testing.T) {
	fresh(t)
	t.Setenv("PICA_ADDR", "")
	t.Setenv("MAGPIE_PUBLIC_URL", "")
	t.Setenv("MAGPIE_TRUST_PROXY", "")
	servers := []HubServer{
		{Name: "here-service", HereOnly: true, Program: true},
		{Name: "home-router", HereOnly: true, Bridge: true},
		{Name: "program-tool", Program: true},
		{Name: "docs"},
	}
	var tools []HubTool
	for _, s := range servers {
		tools = append(tools, HubTool{Server: s.Name, Tool: "do", Spec: hubSpec("do")})
	}
	f := &fakeHub{on: true, tools: map[string][]HubTool{"": tools}, servers: map[string][]HubServer{"": servers}}
	withHub(t, f)
	h := lanGuard(New().Handler())
	keys, secrets := newCaller(t, "Full", "Narrow")
	if _, err := access.Update("models-key", access.Change{Key: keys[1].ID, Models: []string{"some/model"}}); err != nil {
		t.Fatal(err)
	}
	const there = "192.0.2.7:4000"
	listed := func(addr string, hdr ...string) []string {
		t.Helper()
		m := readMCP(t, hubPostAt(h, HubMCPAll, addr, toolsList, hdr...))
		var out []string
		for _, tool := range m.Result.Tools {
			if tool.Name != hubCodeTool { // run_code is the router's own
				out = append(out, strings.TrimSuffix(tool.Name, hubSep+"do"))
			}
		}
		slices.Sort(out)
		return out
	}
	full := []string{"Authorization", "Bearer " + secrets[0]}
	narrow := []string{"Authorization", "Bearer " + secrets[1]}
	if got, want := listed(here), []string{"docs", "here-service", "home-router", "program-tool"}; !slices.Equal(got, want) {
		t.Errorf("this computer is given %v, want %v", got, want)
	}
	if got, want := listed(there, full...), []string{"docs", "program-tool"}; !slices.Equal(got, want) {
		t.Errorf("a full key from there is given %v, want %v", got, want)
	}
	if got, want := listed(there, narrow...), []string{"docs"}; !slices.Equal(got, want) {
		t.Errorf("a held key from there is given %v, want %v", got, want)
	}
	if got, want := listed(here, append([]string{"X-Forwarded-For", "203.0.113.9"}, full...)...), []string{"docs", "program-tool"}; !slices.Equal(got, want) {
		t.Errorf("through a proxy here, a full key is given %v, want %v", got, want)
	}
	for _, c := range []struct {
		name string
		auth []string
	}{
		{"here-service", full}, {"home-router", full},
		{"program-tool", narrow},
	} {
		m := readMCP(t, hubPostAt(h, HubMCPAll, there, toolsCall(c.name+hubSep+"do", `{"q":"x"}`), c.auth...))
		if m.Error == nil && !m.Result.IsError {
			t.Errorf("%s ran for a caller not given it: %+v", c.name, m)
		}
	}
	if got := f.ran(); len(got) != 0 {
		t.Fatalf("ran for a caller not given them: %q", got)
	}
	if m := readMCP(t, hubPostAt(h, HubMCPAll, there, toolsCall("docs"+hubSep+"do", `{}`), narrow...)); m.Error != nil || m.Result.IsError {
		t.Fatalf("docs for the held key: %+v", m)
	}
	if m := readMCP(t, hubPostAt(h, HubMCPAll, there, toolsCall("program-tool"+hubSep+"do", `{}`), full...)); m.Error != nil || m.Result.IsError {
		t.Fatalf("program-tool for the full key: %+v", m)
	}
	if got := f.ran(); len(got) != 2 || !strings.Contains(got[0], " docs do ") || !strings.Contains(got[1], " program-tool do ") {
		t.Fatalf("ran %q, want docs and program-tool", got)
	}
}

// Alma's MCP client is Node's fetch: Sec-Fetch-Mode: cors, no Origin, no
// Sec-Fetch-Site, no browser agent. It is this computer's own agent and is
// given this computer's here-only servers. A web page, whatever Origin a
// browser can send it with, still isn't, with no key.
func TestPicaHubVisitorAlmaAndPages(t *testing.T) {
	fresh(t)
	t.Setenv("PICA_ADDR", "")
	t.Setenv("MAGPIE_PUBLIC_URL", "")
	t.Setenv("MAGPIE_TRUST_PROXY", "")
	servers := []HubServer{{Name: "here-service", HereOnly: true, Program: true}, {Name: "docs"}}
	var tools []HubTool
	for _, s := range servers {
		tools = append(tools, HubTool{Server: s.Name, Tool: "do", Spec: hubSpec("do")})
	}
	f := &fakeHub{on: true, tools: map[string][]HubTool{"alma": tools}, servers: map[string][]HubServer{"alma": servers}}
	withHub(t, f)
	h := lanGuard(New().Handler())
	path := HubMCPPath + "alma"
	listed := func(host string, hdr ...string) (int, []string) {
		t.Helper()
		w := hubPostAt(h, path, here, toolsList, hdr...)
		if host != "" {
			r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(toolsList))
			r.RemoteAddr, r.Host = here, host
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json, text/event-stream")
			for i := 0; i+1 < len(hdr); i += 2 {
				r.Header.Set(hdr[i], hdr[i+1])
			}
			w = httptest.NewRecorder()
			h.ServeHTTP(w, r)
		}
		if w.Code != http.StatusOK {
			return w.Code, nil
		}
		var out []string
		for _, tool := range readMCP(t, w).Result.Tools {
			if tool.Name != hubCodeTool { // run_code is the router's own
				out = append(out, strings.TrimSuffix(tool.Name, hubSep+"do"))
			}
		}
		slices.Sort(out)
		return w.Code, out
	}
	if code, got := listed("", "Sec-Fetch-Mode", "cors", "User-Agent", "node"); code != http.StatusOK || !slices.Equal(got, []string{"docs", "here-service"}) {
		t.Errorf("Alma's fetch is given %d %v", code, got)
	}
	pages := [][]string{
		{"Origin", "null"},
		{"Origin", "null", "Sec-Fetch-Mode", "cors"},
		{"Origin", "https://evil.example", "Sec-Fetch-Site", "cross-site", "Sec-Fetch-Mode", "cors"},
		{"Origin", "http://localhost:5173", "Sec-Fetch-Site", "same-site", "Sec-Fetch-Mode", "cors"},
		{"Origin", "http://evil.localhost:3425", "Sec-Fetch-Site", "same-site", "Sec-Fetch-Mode", "cors"},
		{"Origin", "http://tauri.localhost", "Sec-Fetch-Mode", "cors"},
		{"Origin", "app://obsidian.md", "Sec-Fetch-Mode", "cors"},
		{"Origin", "chrome-extension://abcdefghijklmnopabcdefghijklmnop", "Sec-Fetch-Mode", "cors"},
		{"Sec-Fetch-Site", "cross-site", "Sec-Fetch-Mode", "no-cors"},
		{"Sec-Fetch-Site", "none", "Sec-Fetch-Mode", "navigate"},
		{"User-Agent", "Mozilla/5.0 (Macintosh) AppleWebKit/605.1.15 Safari/605.1.15"},
		{"User-Agent", "Mozilla/5.0 (Macintosh) AppleWebKit/605.1.15 Safari/605.1.15", "Sec-Fetch-Mode", "cors"},
	}
	for _, hdr := range pages {
		if _, got := listed("", hdr...); slices.Contains(got, "here-service") {
			t.Errorf("a page %v is given %v", hdr, got)
		}
		w := hubPostAt(h, path, here, toolsCall("here-service"+hubSep+"do", `{}`), hdr...)
		if w.Code == http.StatusOK {
			if m := readMCP(t, w); m.Error == nil && !m.Result.IsError {
				t.Errorf("a page %v ran here-service", hdr)
			}
		}
	}
	// a page rebound to 127.0.0.1 under its own name, with and without an Origin
	for _, hdr := range [][]string{
		{"Origin", "http://rebind.example:3425", "Sec-Fetch-Site", "same-origin"},
		{"Sec-Fetch-Mode", "cors", "User-Agent", "Mozilla/5.0"},
		{"Origin", "http://rebind.example:3425"},
	} {
		if _, got := listed("rebind.example:3425", hdr...); slices.Contains(got, "here-service") {
			t.Errorf("a rebound page %v is given %v", hdr, got)
		}
	}
	if got := f.ran(); len(got) != 0 {
		t.Fatalf("ran for a page: %q", got)
	}
}

// PI-Desktop's MCP client is Electron's net.fetch: with no origin given,
// Chromium sends Sec-Fetch-Site: none, Sec-Fetch-Mode: no-cors,
// Sec-Fetch-Dest: empty and the app's Mozilla/ agent. With the hub key
// magpie wrote into its entry it is this computer's own agent and is
// given here-only servers. Without the key, with a wrong one, from
// elsewhere, or with any Origin a browser can send, it is a page's and
// isn't.
func TestPicaHubVisitorPIDesktopHubKey(t *testing.T) {
	fresh(t)
	t.Setenv("PICA_ADDR", "")
	t.Setenv("MAGPIE_PUBLIC_URL", "")
	t.Setenv("MAGPIE_TRUST_PROXY", "")
	servers := []HubServer{
		{Name: "here-service", HereOnly: true, Program: true},
		{Name: "docs"},
	}
	var tools []HubTool
	for _, s := range servers {
		tools = append(tools, HubTool{Server: s.Name, Tool: "do", Spec: hubSpec("do")})
	}
	f := &fakeHub{on: true, tools: map[string][]HubTool{"pi-desktop": tools}, servers: map[string][]HubServer{"pi-desktop": servers}}
	withHub(t, f)
	h := lanGuard(New().Handler())
	path := HubMCPPath + "pi-desktop"
	listed := func(addr string, hdr ...string) (int, []string) {
		t.Helper()
		w := hubPostAt(h, path, addr, toolsList, hdr...)
		if w.Code != http.StatusOK {
			return w.Code, nil
		}
		var out []string
		for _, tool := range readMCP(t, w).Result.Tools {
			if tool.Name != hubCodeTool { // run_code is the router's own
				out = append(out, strings.TrimSuffix(tool.Name, hubSep+"do"))
			}
		}
		slices.Sort(out)
		return w.Code, out
	}
	key := HubKey()
	if len(key) != 64 {
		t.Fatalf("hub key %q", key)
	}
	if key == SelfProof("magpie mcp hub key\x00") || key == SelfProof("magpie mcp hub key") {
		t.Fatal("the hub key is an answer GET /?self= gives anyone")
	}
	electron := []string{
		"User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) PI-Desktop/0.24.0 Chrome/140.0.7339.133 Electron/38.2.0 Safari/537.36",
		"Sec-Fetch-Site", "none", "Sec-Fetch-Mode", "no-cors", "Sec-Fetch-Dest", "empty",
	}
	keyed := append(slices.Clone(electron), HubKeyHeader, key)
	if code, got := listed(here, keyed...); code != http.StatusOK || !slices.Equal(got, []string{"docs", "here-service"}) {
		t.Errorf("PI-Desktop with the hub key is given %d %v", code, got)
	}
	m := readMCP(t, hubPostAt(h, path, here, toolsCall("here-service"+hubSep+"do", `{}`), keyed...))
	if m.Error != nil || m.Result.IsError {
		t.Errorf("here-service for PI-Desktop with the hub key: %+v", m)
	}
	if got := f.ran(); len(got) != 1 || !strings.Contains(got[0], "pi-desktop here-service do") {
		t.Fatalf("ran %q, want pi-desktop here-service do", got)
	}
	pages := [][]string{
		electron, // no key
		append(slices.Clone(electron), HubKeyHeader, strings.Repeat("0", 64)),
		append(slices.Clone(electron), HubKeyHeader, SelfProof("magpie mcp hub key\x00")),
		{"Sec-Fetch-Site", "none", "Sec-Fetch-Mode", "navigate"},
		{"User-Agent", "Mozilla/5.0 (Macintosh) AppleWebKit/605.1.15 Safari/605.1.15"},
	}
	// every Origin a browser can send, each with the key too: a page's
	// POST always carries one, and with it the key lets nothing in
	for _, o := range []string{"null", "https://evil.example", "http://localhost:5173", "http://evil.localhost:3425", "http://tauri.localhost", "app://pi-desktop", "file://", "chrome-extension://abcdefghijklmnopabcdefghijklmnop"} {
		pages = append(pages,
			[]string{"Origin", o, "Sec-Fetch-Site", "cross-site", "Sec-Fetch-Mode", "cors"},
			append([]string{"Origin", o}, keyed...))
	}
	for _, hdr := range pages {
		// the hub's own rule, not only the guards in front of it
		r := httptest.NewRequest(http.MethodPost, path, nil)
		r.RemoteAddr, r.Host = here, "127.0.0.1:3425"
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		if !hubFromPage(r) {
			t.Errorf("hubFromPage(%v) = false", hdr)
		}
		if _, got := listed(here, hdr...); slices.Contains(got, "here-service") {
			t.Errorf("a page %v is given %v", hdr, got)
		}
		w := hubPostAt(h, path, here, toolsCall("here-service"+hubSep+"do", `{}`), hdr...)
		if w.Code == http.StatusOK {
			if m := readMCP(t, w); m.Error == nil && !m.Result.IsError {
				t.Errorf("a page %v ran here-service", hdr)
			}
		}
	}
	// the key is this computer's: from another one, or through a proxy
	// here, it vouches for nothing
	const there = "192.0.2.7:4000"
	if _, got := listed(there, keyed...); slices.Contains(got, "here-service") {
		t.Errorf("the hub key from elsewhere is given %v", got)
	}
	if _, got := listed(here, append([]string{"X-Forwarded-For", "203.0.113.9"}, keyed...)...); slices.Contains(got, "here-service") {
		t.Errorf("the hub key through a proxy is given %v", got)
	}
	// a page rebound to 127.0.0.1 under its own name, key or none
	for _, hdr := range [][]string{electron, keyed} {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(toolsList))
		r.RemoteAddr, r.Host = here, "rebind.example:3425"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code == http.StatusOK && strings.Contains(w.Body.String(), "here-service") {
			t.Errorf("a rebound page %v is given here-service: %s", hdr[len(hdr)-2:], w.Body.String())
		}
	}
	if got := f.ran(); len(got) != 1 {
		t.Fatalf("ran for a page: %q", got)
	}
}

// A caller not given some of the servers is told in initialize which, why,
// and what lets them through. A server the key may not use at all
// (access.Key.MCP) is only counted, never named. A caller given every
// server is told nothing.
func TestPicaHubVisitorDisclosesHeldBack(t *testing.T) {
	fresh(t)
	t.Setenv("PICA_ADDR", "")
	t.Setenv("MAGPIE_PUBLIC_URL", "")
	t.Setenv("MAGPIE_TRUST_PROXY", "")
	servers := []HubServer{
		{Name: "here-service", HereOnly: true, Program: true},
		{Name: "program-tool", Program: true},
		{Name: "program-two", Program: true},
		{Name: "docs"},
	}
	var tools []HubTool
	for _, s := range servers {
		tools = append(tools, HubTool{Server: s.Name, Tool: "do", Spec: hubSpec("do")})
	}
	f := &fakeHub{on: true, tools: map[string][]HubTool{"": tools}, servers: map[string][]HubServer{"": servers}}
	withHub(t, f)
	h := lanGuard(New().Handler())
	keys, secrets := newCaller(t, "Full", "Narrow", "Docs")
	if _, err := access.Update("models-key", access.Change{Key: keys[1].ID, Models: []string{"some/model"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := access.Update("mcp-key", access.Change{Key: keys[2].ID, MCP: []string{"docs"}}); err != nil {
		t.Fatal(err)
	}
	const there = "192.0.2.7:4000"
	say := func(addr string, hdr ...string) string {
		t.Helper()
		return initInstructions(t, hubPostAt(h, HubMCPAll, addr, hubInit, hdr...).Body.String())
	}
	auth := func(i int) []string { return []string{"Authorization", "Bearer " + secrets[i]} }
	if s := say(here); strings.Contains(s, "Not given") || strings.Contains(s, "left out") {
		t.Errorf("this computer is told of servers held back: %q", s)
	}
	narrow := say(there, auth(1)...)
	for _, want := range []string{
		"Not given to this caller: program-tool, program-two. They run as programs on the computer magpie runs on, and this caller's gateway key, from another computer, has a model, account or spend limit. A key with no such limit, or a connection from that computer, is given them.",
		"Not given to this caller: here-service. It acts as the user of the computer magpie runs on, so only a caller on that computer is given it.",
	} {
		if !strings.Contains(narrow, want) {
			t.Errorf("the held key isn't told %q:\n%s", want, narrow)
		}
	}
	full := say(there, auth(0)...)
	if strings.Contains(full, "Not given to this caller: program-tool") || !strings.Contains(full, "Not given to this caller: here-service. ") {
		t.Errorf("a full key from there is told:\n%s", full)
	}
	docs := say(there, auth(2)...)
	if !strings.Contains(docs, "This gateway key may use only some MCP servers here; 3 more are left out.") {
		t.Errorf("the docs key isn't told how many are left out:\n%s", docs)
	}
	for _, name := range []string{"here-service", "program-tool", "program-two"} {
		if strings.Contains(docs, name) {
			t.Errorf("the docs key is told the name of %s, which it may not use:\n%s", name, docs)
		}
	}
	m := readMCP(t, hubPostAt(h, HubMCPAll, there, toolsCall("program-tool"+hubSep+"do", `{}`), auth(1)...))
	if m.Error == nil || !strings.Contains(m.Error.Message, "the MCP server program-tool isn't given to this caller. It runs as a program on the computer magpie runs on, and this caller's gateway key, from another computer, has a model, account or spend limit. A key with no such limit, or a connection from that computer, is given it.") {
		t.Errorf("a call of program-tool by the held key: %+v", m.Error)
	}
	if got := f.ran(); len(got) != 0 {
		t.Fatalf("ran for a caller not given them: %q", got)
	}
}
