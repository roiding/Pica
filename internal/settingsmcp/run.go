package settingsmcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/gateway"
)

// Run serves the settings MCP server on stdin and stdout until stdin ends.
func Run(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("magpie mcp settings takes no arguments")
	}
	return serveSettings(os.Stdin, os.Stdout, gatewayBase())
}

// serveSettings passes each line to the gateway's settings server.
func serveSettings(in io.Reader, out io.Writer, base string) error {
	return relay(in, &bridge{base: base, path: gateway.SettingsMCPPath, title: "Magpie Settings", client: &http.Client{Timeout: time.Minute}, out: out})
}

func gatewayBase() string {
	base := strings.TrimRight(os.Getenv("MAGPIE_GATEWAY"), "/")
	if base == "" {
		base = gateway.URL()
	}
	return base
}

type message struct {
	ID json.RawMessage `json:"id,omitempty"`
}

func relay(in io.Reader, s *bridge) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	var wg sync.WaitGroup
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var m message
		if json.Unmarshal(line, &m) != nil {
			continue
		}
		body := append([]byte(nil), line...)
		ctx, cancel := context.WithCancel(context.Background())
		wg.Add(1)
		// calls run side by side, as an agent may send the next before the
		// last is answered (a ping during a long wait)
		go func() {
			defer wg.Done()
			defer cancel()
			s.pass(ctx, m, body)
		}()
	}
	wg.Wait()
	return sc.Err()
}

// bridge passes one stdio session's messages to the gateway's settings
// server at path, title naming it when the gateway can't be reached.
type bridge struct {
	base, path, title string
	client            *http.Client
	mu                sync.Mutex
	out               io.Writer
}

func (s *bridge) write(b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.out.Write(append(bytes.TrimSpace(b), '\n'))
}

func (s *bridge) fail(id json.RawMessage, msg string) {
	if len(id) == 0 {
		return
	}
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32603, "message": msg}})
	s.write(b)
}

func (s *bridge) pass(ctx context.Context, m message, body []byte) {
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+s.path, bytes.NewReader(body))
	if err != nil {
		s.fail(m.ID, err.Error())
		return
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json")
	// A non-loopback gateway address requires the LAN sharing key, just like an
	// agent wired to that address. The built-in token is accepted only on
	// loopback and made every stdio MCP call fail with 401 otherwise. Only
	// this computer's own gateway gets the key: MAGPIE_GATEWAY naming
	// another computer is never handed it (agent.ClientKeyAt)
	r.Header.Set("Authorization", "Bearer "+agent.ClientKeyAt(s.base))
	resp, err := s.client.Do(r)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		s.fail(m.ID, "magpie isn't running, so "+s.title+" can't be reached: start magpie ("+err.Error()+")")
		return
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 128<<20))
	if len(m.ID) == 0 || resp.StatusCode == http.StatusAccepted {
		return
	}
	if resp.StatusCode != http.StatusOK {
		s.fail(m.ID, fmt.Sprintf("magpie answered %d: %s", resp.StatusCode, strings.TrimSpace(string(b))))
		return
	}
	s.write(b)
}
