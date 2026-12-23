package library

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestHubReachabilityRespectsEntryConflicts(t *testing.T) {
	for _, conflict := range []string{"library name taken", "agent entry own"} {
		t.Run(conflict, func(t *testing.T) {
			_, piFile := literalPiMCP(t)
			t.Cleanup(hubStopAll)
			mcpPath := piFile.Path
			if conflict == "agent entry own" {
				write(t, mcpPath, `{"mcpServers":{"magpie":{"command":"user-mcp","args":["--keep"]}}}`)
			} else {
				write(t, mcpPath, `{}`)
			}

			ok(t)(SetMCPHub(true))
			if conflict == "library name taken" {
				ok(t)(SaveServer("", Server{Name: HubEntry, Transport: "stdio", Command: "magpie-mcp", Hub: HubDirect}))
			}
			ref := Server{Name: "docs", Transport: "http", URL: "https://example.com/mcp",
				Headers: map[string]string{"Authorization": "Bearer ${DOCS_TOKEN}"}}
			direct := Server{Name: "local", Transport: "stdio", Command: "npx", Args: []string{"-y", "local-mcp"}, Hub: HubDirect}
			ok(t)(SaveServer("", ref))
			ok(t)(SaveServer("", direct))

			l, err := load()
			if err != nil {
				t.Fatal(err)
			}
			view, err := Read(nil)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, a := range view.Agents {
				if a.ID == "pi" && a.Hub != map[string]string{"library name taken": hubTaken, "agent entry own": hubOwn}[conflict] {
					t.Errorf("%s conflict: view reports hub %q", conflict, a.Hub)
				}
				if a.ID == "pi" {
					found = true
				}
			}
			if !found {
				t.Fatal("Pi is missing from the view")
			}
			r := reachNow(l)
			if got := r.takes("pi", &ref); got {
				t.Errorf("%s conflict: Pi can be given the reference server through a router entry that cannot be written", conflict)
			}
			if got := r.takes("pi", &direct); !got {
				t.Errorf("%s conflict: Pi cannot be given a directly supported server", conflict)
			}

			if _, err := EveryServerAgents([]string{"pi"}, true); err != nil {
				t.Fatal(err)
			}
			l, err = load()
			if err != nil {
				t.Fatal(err)
			}
			if slices.Contains(l.server("docs").Agents, "pi") {
				t.Errorf("%s conflict: Turn all on selected docs: %v", conflict, l.server("docs").Agents)
			}
			if !slices.Contains(l.server("local").Agents, "pi") {
				t.Errorf("%s conflict: Turn all on omitted the directly supported server: %v", conflict, l.server("local").Agents)
			}

			entries, err := piFile.entries()
			if err != nil {
				t.Fatal(err)
			}
			if conflict == "agent entry own" {
				entry, _ := json.Marshal(entries[HubEntry])
				if string(entry) != `{"args":["--keep"],"command":"user-mcp"}` {
					t.Errorf("the agent's own magpie entry changed: %s", entry)
				}
			}
		})
	}
}

func TestHubReachabilityAllowsEnvRefThroughRouter(t *testing.T) {
	_, piFile := literalPiMCP(t)
	t.Cleanup(hubStopAll)
	mcpPath := piFile.Path
	write(t, mcpPath, `{}`)
	ok(t)(SetMCPHub(true))
	ref := Server{Name: "docs", Transport: "http", URL: "https://example.com/mcp",
		Headers: map[string]string{"Authorization": "Bearer ${DOCS_TOKEN}"}}
	ok(t)(SaveServer("", ref))

	l, err := load()
	if err != nil {
		t.Fatal(err)
	}
	if got := reachNow(l).takes("pi", &ref); !got {
		t.Fatal("Pi cannot take a reference server through the available router")
	}
	if _, err := EveryServerAgents([]string{"pi"}, true); err != nil {
		t.Fatal(err)
	}
	l, err = load()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(l.server("docs").Agents, "pi") {
		t.Fatalf("Turn all on did not select docs: %v", l.server("docs").Agents)
	}
	entries, err := piFile.entries()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := entries[HubEntry]; !ok {
		t.Fatal("Pi did not receive the router entry")
	}
	if _, ok := entries["docs"]; ok {
		t.Fatal("the reference server was written directly to Pi")
	}
	b, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains([]byte(string(b)), byte('$')) {
		t.Fatalf("${NAME} reached Pi's MCP file: %s", b)
	}
}

// A router entry cannot be considered ready when the agent's MCP file cannot
// be read, while a directly supported server remains reachable.
func TestHubReachabilityRejectsUnreadableMCPFile(t *testing.T) {
	_, piFile := literalPiMCP(t)
	t.Cleanup(hubStopAll)
	mcpPath := piFile.Path
	write(t, mcpPath, `{}`)
	ok(t)(SetMCPHub(true))
	ref := Server{Name: "docs", Transport: "http", URL: "https://example.com/mcp",
		Headers: map[string]string{"Authorization": "Bearer ${DOCS_TOKEN}"}}
	direct := Server{Name: "local", Transport: "stdio", Command: "npx", Args: []string{"-y", "local-mcp"}, Hub: HubDirect}
	ok(t)(SaveServer("", ref))
	ok(t)(SaveServer("", direct))
	write(t, mcpPath, `{`) // leave the agent's file unreadable

	l, err := load()
	if err != nil {
		t.Fatal(err)
	}
	r := reachNow(l)
	view, err := Read(nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range view.Agents {
		if a.ID == "pi" {
			found = true
			if a.Hub != hubUnreadable {
				t.Fatalf("unreadable MCP file: view reports hub %q, want %q", a.Hub, hubUnreadable)
			}
		}
	}
	if !found {
		t.Fatal("unreadable MCP file: Pi is missing from the view")
	}
	if got := r.takes("pi", &ref); got {
		t.Fatal("Pi can be given a router server when its MCP file cannot be read")
	}
	if got := r.takes("pi", &direct); !got {
		t.Fatal("Pi cannot be given a directly supported server after an MCP read failure")
	}
}
