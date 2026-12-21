package gateway

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/usage"
)

type mcpReply struct {
	ID     json.RawMessage `json:"id"`
	Result struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct{ Name string }
		Tools           []struct {
			Name        string
			InputSchema struct {
				Required []string
			}
		}
		Content []struct{ Type, Text string }
		IsError bool
	}
	Error *struct {
		Code    int
		Message string
	}
}

func readMCP(t *testing.T, w *httptest.ResponseRecorder) mcpReply {
	t.Helper()
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("%d %s: %s", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
	var m mcpReply
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("%v: %s", err, w.Body.String())
	}
	return m
}

// loggedRows is every row of usage.jsonl, the MCP ones included, which
// usage.Load leaves out (they ride the probe lane), and the file's text.
func loggedRows(t *testing.T) ([]usage.Record, string) {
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

func mcpRows(t *testing.T) []usage.Record {
	t.Helper()
	all, _ := loggedRows(t)
	var out []usage.Record
	for _, r := range all {
		if r.Source == usage.SourceMCP {
			out = append(out, r)
		}
	}
	return out
}

// keyHeldToMCP is a gateway key (and its secret) held to the MCP servers
// and tools in mcp.
func keyHeldToMCP(t *testing.T, name string, mcp ...string) string {
	t.Helper()
	keys, secrets := newCaller(t, name)
	if _, err := access.Update("mcp-key", access.Change{Key: keys[0].ID, MCP: mcp}); err != nil {
		t.Fatal(err)
	}
	return secrets[0]
}

// ownMCPNames asks the gateway for magpie's own MCP servers and gives each
// one's name and path.
func ownMCPNames(t *testing.T, s *Server) map[string]string {
	t.Helper()
	r := httptest.NewRequest("GET", OwnMCPPath, nil)
	r.RemoteAddr = "127.0.0.1:50000"
	w := httptest.NewRecorder()
	lanGuard(s.Handler()).ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("%s: %d %s", OwnMCPPath, w.Code, w.Body)
	}
	var got struct {
		Servers []OwnMCP `json:"servers"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Servers == nil {
		t.Fatalf("%s: %v %s", OwnMCPPath, err, w.Body)
	}
	out := map[string]string{}
	for _, m := range got.Servers {
		out[m.Name] = m.Path
	}
	return out
}

func listedNames(t *testing.T, m mcpReply) []string {
	t.Helper()
	var out []string
	for _, x := range m.Result.Tools {
		out = append(out, x.Name)
	}
	return out
}

func initInstructions(t *testing.T, body string) string {
	t.Helper()
	var m struct {
		Result struct{ Instructions string }
	}
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return m.Result.Instructions
}

const hubInit = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`

// mcpPostTo sends body to an MCP route from addr, with hdr as name, value
// pairs. It is shared by the retained MCP tests.
func mcpPostTo(h http.Handler, path, addr, body string, hdr ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	r.RemoteAddr = addr
	r.Host = "127.0.0.1:3425"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// pngFile is a file whose bytes read as a PNG, in a test's folder.
func pngFile(t *testing.T) (string, string) {
	t.Helper()
	b := append([]byte("\x89PNG\r\n\x1a\n"), "pixels"...)
	p := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p, base64.StdEncoding.EncodeToString(b)
}
