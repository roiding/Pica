package gui

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/gateway"
)

// The Routing page's request list reads the kept routes and names each
// agent as usage.AgentOf names it now, as the Usage page's records are: a
// client it knows keeps its id (kimi-code-desktop), and a name it doesn't
// (Kimi Code's old "kimi-code-cli", Claude Desktop, a script's
// "Python-urllib") stays as it was kept.
func TestKeptRoutesNameTheirAgentAgain(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	mux := keptMux(t)
	traceRoutes(mux)

	dir := gateway.HistoryDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	day := now.Format("2006-01-02")
	var b bytes.Buffer
	for i, agent := range []string{"kimi-code-cli", "kimi", "kimi-code-desktop", "claude-desktop", "Python-urllib"} {
		r := ctxRoute(int64(i+1), agent, "s", 30000, 1000, 200000, 0)
		r.Time = now.Add(-time.Duration(5-i) * time.Minute)
		j, _ := json.Marshal(r)
		b.Write(append(j, '\n'))
	}
	if err := os.WriteFile(filepath.Join(dir, day+".jsonl"), b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	var hist struct {
		Routes []gateway.Route `json:"routes"`
	}
	getJSON(t, mux, "/api/gateway/history?day="+day, &hist)
	var got []string
	for _, r := range hist.Routes {
		got = append(got, r.Agent)
	}
	want := []string{"kimi-code-cli", "kimi", "kimi-code-desktop", "claude-desktop", "Python-urllib"}
	if len(got) != len(want) {
		t.Fatalf("history's agents %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("history's agents %v, want %v", got, want)
		}
	}
}
