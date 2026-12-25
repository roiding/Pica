package library

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	toml "github.com/pelletier/go-toml/v2"
)

func plugMCPFixture(t *testing.T, home, file, format string) string {
	t.Helper()
	id := "reader-" + format
	rel, err := filepath.Rel(home, file)
	if err != nil || !filepath.IsLocal(rel) {
		t.Fatalf("MCP file outside sandbox: %s (%v)", file, err)
	}
	root := "~/" + filepath.ToSlash(filepath.Dir(rel))
	plugAgents(t, home, fmt.Sprintf(`export const agent = {
  id: %q, name: %q, dir: %q, config: %q, model: "model",
  library: { mcp: %q, mcpFormat: %q, skills: %q }
};`, id, id, root, root+"/client.json", "~/"+filepath.ToSlash(rel), format, root+"/skills"))
	write(t, filepath.Join(filepath.Dir(file), "client.json"), "{}")
	return id
}

// miniMaxUserMCP is a server of the user's own in MiniMax Code's mcp.json,
// as its desktop app writes one (@minimax-ai/code 0.8.8: type, enabled,
// configured and builtin, a timeout in ms, then the command), turned off
// in the app.
const miniMaxUserMCP = `{
  "mcpServers": {
    "mine": {
      "type": "stdio",
      "enabled": false,
      "configured": true,
      "builtin": false,
      "timeout": 30000,
      "command": "uvx",
      "args": [
        "mine"
      ]
    }
  }
}
`

func TestAgentMCPFiles(t *testing.T) {
	type entry = map[string]any
	for _, c := range []struct {
		id   string
		file string // under the sandbox home
		env  map[string]string
		// the user's own server and file, as the agent writes them
		user string
		toml bool
		// what magpie writes for each server, as the agent's add does
		fs, web, sse entry
		noSSE        bool
		// pre makes the agent there, beyond its MCP file
		pre func(t *testing.T, h string)
	}{
		{
			id: "omp", file: ".omp/agent/mcp.json",
			user: `{"$schema": "x", "mcpServers": {"mine": {"command": "uvx", "args": ["mine"], "timeout": 30}}}`,
			fs:   entry{"command": "npx", "args": []any{"-y", "@mcp/fs"}, "env": entry{"K": "V"}},
			web:  entry{"type": "http", "url": "https://example.com/mcp", "headers": entry{"Authorization": "Bearer x"}},
			sse:  entry{"type": "sse", "url": "https://example.com/sse"},
		},
		{
			// the old Python kimi-cli, ~/.kimi
			id: "kimi", file: ".kimi/mcp.json",
			user: `{"mcpServers": {"mine": {"command": "uvx", "args": ["mine"], "timeout": 30}}}`,
			fs:   entry{"command": "npx", "args": []any{"-y", "@mcp/fs"}, "env": entry{"K": "V"}},
			web:  entry{"url": "https://example.com/mcp", "transport": "http", "headers": entry{"Authorization": "Bearer x"}},
			sse:  entry{"url": "https://example.com/sse", "transport": "sse"},
		},
		{
			// the new Kimi Code, $KIMI_CODE_HOME
			id: "kimi", file: "kc/mcp.json", env: map[string]string{"KIMI_CODE_HOME": "kc"},
			user: `{"mcpServers": {"mine": {"command": "uvx", "args": ["mine"], "enabled": false}}}`,
			fs:   entry{"command": "npx", "args": []any{"-y", "@mcp/fs"}, "env": entry{"K": "V"}},
			web:  entry{"url": "https://example.com/mcp", "transport": "http", "headers": entry{"Authorization": "Bearer x"}},
			sse:  entry{"url": "https://example.com/sse", "transport": "sse"},
		},
		{
			id: "devin", file: ".config/devin/mcp_config.json",
			user: `{"mcpServers": {"mine": {"command": "uvx", "args": ["mine"], "transport": "stdio", "disabled": true}}}`,
			fs:   entry{"command": "npx", "args": []any{"-y", "@mcp/fs"}, "env": entry{"K": "V"}, "transport": "stdio"},
			web:  entry{"url": "https://example.com/mcp", "transport": "http", "headers": entry{"Authorization": "Bearer x"}},
			sse:  entry{"url": "https://example.com/sse", "transport": "sse"},
		},
		{
			id: "droid", file: ".factory/mcp.json",
			user: `{"mcpServers": {"mine": {"type": "stdio", "command": "uvx", "args": ["mine"], "disabled": true}}}`,
			fs:   entry{"type": "stdio", "command": "npx", "args": []any{"-y", "@mcp/fs"}, "env": entry{"K": "V"}},
			web:  entry{"type": "http", "url": "https://example.com/mcp", "headers": entry{"Authorization": "Bearer x"}},
			sse:  entry{"type": "sse", "url": "https://example.com/sse"},
		},
		{
			// MiniMax Code's mcp.json in its data folder, the user's server
			// as its desktop app writes one (MilkDragon_00 on X)
			id: "minimax-code", file: ".minimax/mcp.json",
			pre: func(t *testing.T, h string) {
				t.Setenv("MINIMAX_DATA_DIR", "")
				t.Setenv("MAVIS_DATA_DIR", "")
				write(t, filepath.Join(h, ".minimax/config.yaml"), "")
			},
			user: miniMaxUserMCP,
			fs:   entry{"type": "stdio", "command": "npx", "args": []any{"-y", "@mcp/fs"}, "env": entry{"K": "V"}},
			web:  entry{"type": "http", "url": "https://example.com/mcp", "headers": entry{"Authorization": "Bearer x"}},
			sse:  entry{"type": "sse", "url": "https://example.com/sse"},
		},
		{
			// and in $MINIMAX_DATA_DIR, where the skills go too
			id: "minimax-code", file: "mm/mcp.json",
			env: map[string]string{"MINIMAX_DATA_DIR": "mm"},
			pre: func(t *testing.T, h string) {
				t.Setenv("MAVIS_DATA_DIR", "")
				write(t, filepath.Join(h, "mm/config.yaml"), "")
			},
			user: miniMaxUserMCP,
			fs:   entry{"type": "stdio", "command": "npx", "args": []any{"-y", "@mcp/fs"}, "env": entry{"K": "V"}},
			web:  entry{"type": "http", "url": "https://example.com/mcp", "headers": entry{"Authorization": "Bearer x"}},
			sse:  entry{"type": "sse", "url": "https://example.com/sse"},
		},
		{
			// Qoder's settings.json, which magpie's provider is in too
			id: "qoder", file: ".qoder/settings.json",
			user: `{"model": {"name": "auto"}, "mcpServers": {"mine": {"command": "uvx", "args": ["mine"], "trust": true}}}`,
			fs:   entry{"command": "npx", "args": []any{"-y", "@mcp/fs"}, "env": entry{"K": "V"}},
			web:  entry{"type": "http", "url": "https://example.com/mcp", "headers": entry{"Authorization": "Bearer x"}},
			sse:  entry{"type": "sse", "url": "https://example.com/sse"},
		},
		{
			// Qwen Code's settings.json, magpie's model in it too: SSE named
			// by type, which 0.29 and 1.0 both read as SSE; HTTP as httpUrl,
			// which both read as HTTP (plugins#1686)
			id: "qwen", file: ".qwen/settings.json",
			user: `{"model": {"name": "qwen3-coder-plus"}, "mcpServers": {"mine": {"command": "uvx", "args": ["mine"], "trust": true, "timeout": 30000}}}`,
			fs:   entry{"command": "npx", "args": []any{"-y", "@mcp/fs"}, "env": entry{"K": "V"}},
			web:  entry{"httpUrl": "https://example.com/mcp", "headers": entry{"Authorization": "Bearer x"}},
			sse:  entry{"type": "sse", "url": "https://example.com/sse"},
		},
		{
			id: "qwen", file: "qh/settings.json", env: map[string]string{"QWEN_HOME": "qh"},
			user: `{"mcpServers": {"mine": {"command": "uvx", "args": ["mine"]}}}`,
			fs:   entry{"command": "npx", "args": []any{"-y", "@mcp/fs"}, "env": entry{"K": "V"}},
			web:  entry{"httpUrl": "https://example.com/mcp", "headers": entry{"Authorization": "Bearer x"}},
			sse:  entry{"type": "sse", "url": "https://example.com/sse"},
		},
		{
			id: "qoder-cn", file: ".qoder-cn/settings.json",
			user: `{"mcpServers": {"mine": {"command": "uvx", "args": ["mine"]}}}`,
			fs:   entry{"command": "npx", "args": []any{"-y", "@mcp/fs"}, "env": entry{"K": "V"}},
			web:  entry{"type": "http", "url": "https://example.com/mcp", "headers": entry{"Authorization": "Bearer x"}},
			sse:  entry{"type": "sse", "url": "https://example.com/sse"},
		},
		{
			// as `cline mcp add` writes them, the user's in the flat shape
			id: "cline", file: ".cline/data/settings/cline_mcp_settings.json",
			user: `{"mcpServers": {"mine": {"command": "uvx", "args": ["mine"], "disabled": true, "timeout": 30}}}`,
			fs:   entry{"transport": entry{"type": "stdio", "command": "npx", "args": []any{"-y", "@mcp/fs"}, "env": entry{"K": "V"}}},
			web:  entry{"transport": entry{"type": "streamableHttp", "url": "https://example.com/mcp", "headers": entry{"Authorization": "Bearer x"}}},
			sse:  entry{"transport": entry{"type": "sse", "url": "https://example.com/sse"}},
		},
		{
			id: "commandcode", file: ".commandcode/mcp.json",
			user:  `{"mcpServers": {"mine": {"transport": "stdio", "enabled": false, "command": "uvx", "args": ["mine"]}}}`,
			fs:    entry{"transport": "stdio", "enabled": true, "command": "npx", "args": []any{"-y", "@mcp/fs"}, "env": entry{"K": "V"}},
			web:   entry{"transport": "http", "enabled": true, "url": "https://example.com/mcp", "headers": entry{"Authorization": "Bearer x"}},
			noSSE: true,
		},
		{
			// as WorkBuddy's own add writes them (connectCustomMcpServer)
			id: "workbuddy", file: ".workbuddy/mcp.json",
			user: `{"mcpServers": {"mine": {"command": "uvx", "args": ["mine"], "disabled": false}}}`,
			fs:   entry{"type": "stdio", "command": "npx", "args": []any{"-y", "@mcp/fs"}, "env": entry{"K": "V"}},
			web:  entry{"type": "http", "url": "https://example.com/mcp", "headers": entry{"Authorization": "Bearer x"}},
			sse:  entry{"type": "sse", "url": "https://example.com/sse"},
			// on a Mac WorkBuddy is there by its app, not its folder
			pre: func(t *testing.T, h string) { holdApp(t, h, "WorkBuddy.app", "com.tencent.workbuddy.mac") },
		},
		{
			// CodeBuddy Code reads the first of .mcp.json, mcp.json and
			// ~/.codebuddy.json that is there
			id: "codebuddy", file: ".codebuddy/.mcp.json",
			user: `{"mcpServers": {"mine": {"type": "stdio", "command": "uvx", "args": ["mine"]}}, "disabledMcpServers": []}`,
			fs:   entry{"type": "stdio", "command": "npx", "args": []any{"-y", "@mcp/fs"}, "env": entry{"K": "V"}},
			web:  entry{"type": "http", "url": "https://example.com/mcp", "headers": entry{"Authorization": "Bearer x"}},
			sse:  entry{"type": "sse", "url": "https://example.com/sse"},
		},
		{
			id: "codebuddy", file: ".codebuddy/mcp.json",
			user: `{"mcpServers": {"mine": {"type": "stdio", "command": "uvx", "args": ["mine"], "timeout": 30}}}`,
			fs:   entry{"type": "stdio", "command": "npx", "args": []any{"-y", "@mcp/fs"}, "env": entry{"K": "V"}},
			web:  entry{"type": "http", "url": "https://example.com/mcp", "headers": entry{"Authorization": "Bearer x"}},
			sse:  entry{"type": "sse", "url": "https://example.com/sse"},
		},
		{
			id: "codebuddy", file: "cb/.codebuddy.json", env: map[string]string{"CODEBUDDY_CONFIG_DIR": "cb"},
			user: `{"$schema": "x", "mcpServers": {"mine": {"type": "stdio", "command": "uvx", "args": ["mine"]}}}`,
			fs:   entry{"type": "stdio", "command": "npx", "args": []any{"-y", "@mcp/fs"}, "env": entry{"K": "V"}},
			web:  entry{"type": "http", "url": "https://example.com/mcp", "headers": entry{"Authorization": "Bearer x"}},
			sse:  entry{"type": "sse", "url": "https://example.com/sse"},
		},
		{
			// as Alma's own add writes them, the server it adds itself kept
			// (#1292); Alma is there once it has its data folder
			id: "alma", file: ".config/alma/mcp.json",
			user: `{"mcpServers": {"mine": {"command": "uvx", "args": ["mine"], "env": {"ELECTRON_RUN_AS_NODE": "1"}}}}`,
			fs:   entry{"command": "npx", "args": []any{"-y", "@mcp/fs"}, "env": entry{"K": "V"}},
			web:  entry{"url": "https://example.com/mcp", "headers": entry{"Authorization": "Bearer x"}},
			sse:  entry{"url": "https://example.com/sse", "transport": "sse"},
			pre: func(t *testing.T, h string) {
				t.Setenv("APPDATA", filepath.Join(h, "AppData", "Roaming"))
				cfg, err := os.UserConfigDir()
				if err != nil {
					t.Fatal(err)
				}
				os.MkdirAll(filepath.Join(cfg, "alma"), 0o755)
			},
		},
		{
			// as Juggler's own MCP settings write them, in its config folder
			// (#5897): transport for a url alone, and its user's server kept
			// with the keys only Juggler reads
			id: "juggler", file: "jg/mcp.json", env: map[string]string{"JUGGLER_CONFIG_DIR": "jg"},
			user: `{"mcpServers": {"mine": {"command": "uvx", "args": ["mine"], "enabled": false, "autoApprove": true}}}`,
			fs:   entry{"command": "npx", "args": []any{"-y", "@mcp/fs"}, "env": entry{"K": "V"}},
			web:  entry{"url": "https://example.com/mcp", "transport": "http", "headers": entry{"Authorization": "Bearer x"}},
			sse:  entry{"url": "https://example.com/sse", "transport": "sse"},
		},
		{
			id: "grok", file: ".grok/config.toml", toml: true,
			user:  "# mine\n[models]\ndefault = \"grok-4\"\n\n[mcp_servers.mine]\ncommand = \"uvx\"\nargs = [\"mine\"]\nenabled = true\n\n[mcp_servers.mine.env]\nA = \"b\"\n",
			fs:    entry{"command": "npx", "args": []any{"-y", "@mcp/fs"}, "env": entry{"K": "V"}},
			web:   entry{"url": "https://example.com/mcp", "headers": entry{"Authorization": "Bearer x"}},
			noSSE: true,
		},
		{
			// Grok App's independent home: the same [mcp_servers] tables,
			// and the route and magpie's channel stay
			id: "grok-app", file: "grok-app-data/agent-home/config.toml", toml: true,
			env:   map[string]string{"GROK_APP_HOME": "grok-app-data"},
			user:  "# mine\n[models]\ndefault = \"deepseek\"\n\n[model.magpie]\nmodel = \"grok/grok-4.7\"\nname = \"magpie\"\n\n[mcp_servers.mine]\ncommand = \"uvx\"\nargs = [\"mine\"]\nenabled = true\n",
			fs:    entry{"command": "npx", "args": []any{"-y", "@mcp/fs"}, "env": entry{"K": "V"}},
			web:   entry{"url": "https://example.com/mcp", "headers": entry{"Authorization": "Bearer x"}},
			noSSE: true,
		},
	} {
		t.Run(c.id+" "+c.file, func(t *testing.T) {
			h := sandbox(t)
			for k, v := range c.env {
				t.Setenv(k, filepath.Join(h, v))
			}
			if c.pre != nil {
				c.pre(t, h)
			}
			p := filepath.Join(h, c.file)
			write(t, p, c.user)
			holdCLI(t, h, map[string]string{"omp": "omp", "cline": "cline", "codebuddy": "codebuddy"}[c.id])
			if tg := targetByID(c.id); tg != nil {
				t.Fatalf("retired client detected: %+v", tg)
			}
			if id, err := Takes(c.id, "mcp"); err == nil || id != "" {
				t.Fatalf("retired client accepted: %s, %v", id, err)
			}
			ok(t)(SaveServer("", Server{Name: "stale", Transport: "stdio", Command: "stale-mcp", Agents: []string{c.id}}))
			ok(t)(Sync())
			if got := read(t, p); got != c.user {
				t.Fatalf("retired client's file changed:\n%s", got)
			}
			ok(t)(RemoveServer("stale"))
			format := c.id
			switch c.id {
			case "qoder", "qoder-cn":
				format = "omp"
			case "grok-app":
				format = "grok"
			case "droid", "minimax-code", "codebuddy", "workbuddy", "qwen", "juggler":
				if got := read(t, p); got != c.user {
					t.Fatalf("removing stale entry changed client's file:\n%s", got)
				}
				return
			}
			c.id = plugMCPFixture(t, h, p, format)
			parse := func() map[string]entry {
				t.Helper()
				var doc map[string]any
				var err error
				if c.toml {
					err = toml.Unmarshal([]byte(read(t, p)), &doc)
				} else {
					err = json.Unmarshal([]byte(read(t, p)), &doc)
				}
				if err != nil {
					t.Fatalf("%v:\n%s", err, read(t, p))
				}
				key := "mcpServers"
				if c.toml {
					key = "mcp_servers"
				}
				out := map[string]entry{}
				all, _ := doc[key].(map[string]any)
				for k, v := range all {
					out[k], _ = v.(map[string]any)
				}
				return out
			}

			tg := targetByID(c.id)
			if tg == nil || tg.MCP == nil || tg.MCP.Path != p {
				t.Fatalf("%s has no MCP target at %s: %+v", c.id, p, tg)
			}
			if id, err := Takes(c.id, "mcp"); id != c.id || err != nil {
				t.Errorf("Takes: %q %v", id, err)
			}
			// the user's server is there to bring in
			l, err := load()
			if err != nil {
				t.Fatal(err)
			}
			var found bool
			for _, f := range foundServers(l) {
				found = found || f.Server.Name == "mine" && f.Server.Command == "uvx" && slices.Contains(f.Server.Agents, c.id)
			}
			if !found {
				t.Errorf("the user's server isn't found: %+v", foundServers(l))
			}

			agents := []string{c.id}
			stdio := Server{Name: "fs", Transport: "stdio", Command: "npx", Args: []string{"-y", "@mcp/fs"}, Env: map[string]string{"K": "V"}, Agents: agents}
			web := Server{Name: "web", Transport: "http", URL: "https://example.com/mcp", Headers: map[string]string{"Authorization": "Bearer x"}, Agents: agents}
			sse := Server{Name: "old", Transport: "sse", URL: "https://example.com/sse", Agents: agents}
			ok(t)(SaveServer("", stdio))
			ok(t)(SaveServer("", web))
			res, err := SaveServer("", sse)
			if err != nil {
				t.Fatal(err)
			}
			if c.noSSE {
				if len(res.Problems) != 1 || res.Problems[0].Error != errNoSSE.Error() {
					t.Errorf("an SSE server was given to %s, which can't reach it: %+v", c.id, res.Problems)
				}
				ok(t)(RemoveServer("old"))
			} else if len(res.Problems) > 0 {
				t.Errorf("sse: %+v", res.Problems)
			}

			got := parse()
			for name, want := range map[string]entry{"fs": c.fs, "web": c.web, "old": c.sse} {
				g, _ := json.Marshal(got[name])
				w, _ := json.Marshal(want)
				if want == nil {
					w = []byte("null")
				}
				if string(g) != string(w) {
					t.Errorf("%s:\n got %s\nwant %s", name, g, w)
				}
			}
			if got["mine"]["command"] != "uvx" {
				t.Errorf("the user's server: %v", got["mine"])
			}
			back, err := tg.MCP.read()
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []Server{stdio, web, sse} {
				if want.Transport == "sse" && c.noSSE {
					continue
				}
				if s := back[want.Name]; s == nil || !s.same(&want) {
					t.Errorf("%s read back as %+v", want.Name, s)
				}
			}
			before := read(t, p)
			ok(t)(Sync())
			if read(t, p) != before {
				t.Errorf("a sync rewrote servers that are as the library has them:\n%s", read(t, p))
			}

			for _, s := range []string{"fs", "web", "old"} {
				if s != "old" || !c.noSSE {
					ok(t)(RemoveServer(s))
				}
			}
			got = parse()
			if len(got) != 1 || got["mine"] == nil {
				t.Errorf("after removing:\n%s", read(t, p))
			}
			for _, keep := range []string{`"$schema"`, "timeout", "disabled", "enabled", "autoApprove", "trust", `"qwen3-coder-plus"`, "# mine", `default = "grok-4"`, `default = "deepseek"`, `model = "grok/grok-4.7"`, "A = "} {
				if strings.Contains(c.user, keep) && !strings.Contains(read(t, p), keep) {
					t.Errorf("lost %s:\n%s", keep, read(t, p))
				}
			}
		})
	}
}

// The page asks whether an agent takes a remote server at all with a
// server of no URL; every format answers it as it answers a plain https
// one, so a rule about the URL itself never greys every remote server
// for an agent.
func TestRemoteProbeAsAnHTTPSServer(t *testing.T) {
	for f := range owned {
		file := &mcpFile{Format: f}
		probe := file.supports(&Server{Transport: "http"})
		https := file.supports(&Server{Name: "web", Transport: "http", URL: "https://mcp.example.com/mcp"})
		if (probe == nil) != (https == nil) {
			t.Errorf("format %d: the probe says %v, an https server %v", f, probe, https)
		}
	}
	for name, f := range pluginMCP {
		if _, ok := owned[f]; !ok {
			t.Errorf("pluginMCP[%q] format %d is missing from owned", name, f)
		}
	}
}

// Plugin agents using mcpFormat "antigravity" write remote servers with
// serverUrl (and type: "sse" for SSE) into even an empty mcp_config.json,
// preserving user keys such as disabled: true and unrelated entries.
func TestAntigravityPluginMCP(t *testing.T) {
	h := sandbox(t)
	p := filepath.Join(h, ".agy-plug", "mcp_config.json")
	write(t, p, "")
	id := plugMCPFixture(t, h, p, "antigravity")
	agents := []string{id}
	stdio := Server{Name: "fs", Transport: "stdio", Command: "npx", Args: []string{"-y", "@mcp/fs"}, Env: map[string]string{"K": "V"}, Agents: agents}
	web := Server{Name: "web", Transport: "http", URL: "https://example.com/mcp", Headers: map[string]string{"Authorization": "Bearer x"}, Agents: agents}
	sse := Server{Name: "old", Transport: "sse", URL: "https://example.com/sse", Agents: agents}
	for _, s := range []Server{stdio, web, sse} {
		ok(t)(SaveServer("", s))
	}

	var f struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(read(t, p)), &f); err != nil {
		t.Fatalf("%v:\n%s", err, read(t, p))
	}
	w := f.MCPServers["web"]
	if w["serverUrl"] != "https://example.com/mcp" || w["url"] != nil || w["httpUrl"] != nil || w["type"] != nil {
		t.Errorf("web: %v", w)
	}
	if hdr, _ := w["headers"].(map[string]any); hdr["Authorization"] != "Bearer x" {
		t.Errorf("web headers: %v", w)
	}
	if o := f.MCPServers["old"]; o["serverUrl"] != "https://example.com/sse" || o["type"] != "sse" {
		t.Errorf("sse: %v", o)
	}
	if fs := f.MCPServers["fs"]; fs["command"] != "npx" || fs["serverUrl"] != nil {
		t.Errorf("fs: %v", fs)
	}
	got, err := targetByID(id).MCP.read()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []Server{stdio, web, sse} {
		if s := got[want.Name]; s == nil || !s.same(&want) {
			t.Errorf("%s read back as %+v", want.Name, s)
		}
	}

	write(t, p, `{"mcpServers": {"mine": {"url": "https://mine.example/mcp"},
		"web": {"disabled": true, "headers": {"Authorization": "Bearer x"}, "serverUrl": "https://example.com/mcp"},
		"fs": {"args": ["-y", "@mcp/fs"], "command": "npx", "env": {"K": "V"}},
		"old": {"serverUrl": "https://example.com/sse", "type": "sse"}}}`)
	before := read(t, p)
	ok(t)(Sync())
	if read(t, p) != before {
		t.Errorf("a sync rewrote servers that are as the library has them:\n%s", read(t, p))
	}
	ok(t)(SaveServer("web", Server{Name: "web", Transport: "http", URL: "https://example.com/v2", Agents: agents}))
	if err := json.Unmarshal([]byte(read(t, p)), &f); err != nil {
		t.Fatal(err)
	}
	if w := f.MCPServers["web"]; w["disabled"] != true || w["serverUrl"] != "https://example.com/v2" {
		t.Errorf("web after edit: %v", w)
	}

	for _, s := range []string{"fs", "web", "old"} {
		ok(t)(RemoveServer(s))
	}
	got, _ = targetByID(id).MCP.read()
	if len(got) != 1 || got["mine"] == nil || got["mine"].URL != "https://mine.example/mcp" {
		t.Errorf("after: %+v\n%s", got, read(t, p))
	}
}
