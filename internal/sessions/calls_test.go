package sessions

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/agentenv"
)

var callT0 = time.Date(2026, 9, 20, 10, 0, 0, 0, time.UTC)

// callDirs are the folders a test's calls are read from.
type callDirs struct{ claude, codex, desktop string }

func setupCalls(t testing.TB) callDirs {
	t.Helper()
	dir := t.TempDir()
	d := callDirs{filepath.Join(dir, "claude"), filepath.Join(dir, "codex"), filepath.Join(dir, "desktop")}
	for _, k := range agentenv.Vars {
		t.Setenv(k, "")
	}
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	// the calls of a file a test removes are kept in the config folder
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("CLAUDE_CONFIG_DIR", d.claude)
	t.Setenv("CODEX_HOME", d.codex)

	t.Setenv("HOME", filepath.Join(dir, "home"))
	t.Setenv("USERPROFILE", filepath.Join(dir, "home"))
	callDesktopDirs = func() []string { return []string{d.desktop} }
	Reset()
	t.Cleanup(func() { callDesktopDirs = desktopDataDirs; Reset() })
	return d
}

func writeLines(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func appendText(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
}

// swap changes the first old in a line to new.
func swap(line, old, new string) string { return strings.Replace(line, old, new, 1) }

func stamp(sec int) string {
	return callT0.Add(time.Duration(sec) * time.Second).Format("2006-01-02T15:04:05.000Z")
}

// claudeMsg is one block of a Claude Code reply, sec seconds after callT0.
func claudeMsg(id, model string, in, out, cr, cw, sec int) string {
	return fmt.Sprintf(`{"parentUuid":"p","isSidechain":false,"type":"assistant","uuid":"u-%s-%d","timestamp":"%s","message":{"id":"%s","role":"assistant","model":"%s","content":[{"type":"text","text":"hi"}],"usage":{"input_tokens":%d,"cache_creation_input_tokens":%d,"cache_read_input_tokens":%d,"cache_creation":{"ephemeral_5m_input_tokens":%d,"ephemeral_1h_input_tokens":0},"output_tokens":%d}},"requestId":"req_%s","sessionId":"sess1","cwd":"/work/app","entrypoint":"cli"}`,
		id, sec, stamp(sec), id, model, in, cw, cr, cw, out, id)
}

// cxTurnLines are a Codex turn's opening lines.
func cxTurnLines(sec int, turn, model, effort string) []string {
	return []string{
		fmt.Sprintf(`{"timestamp":"%s","type":"event_msg","payload":{"type":"task_started","turn_id":"%s","model_context_window":258400}}`, stamp(sec), turn),
		fmt.Sprintf(`{"timestamp":"%s","type":"turn_context","payload":{"turn_id":"%s","cwd":"/work/it","model":"%s","effort":"%s"}}`, stamp(sec), turn, model, effort),
	}
}

func tokenCountLine(sec int, total, last string) string {
	info := `null`
	if total != "" {
		info = fmt.Sprintf(`{"total_token_usage":%s,"last_token_usage":%s}`, total, last)
	}
	return fmt.Sprintf(`{"timestamp":"%s","type":"event_msg","payload":{"type":"token_count","info":%s,"rate_limits":{}}}`, stamp(sec), info)
}

func cxUse(in, cached, write, out, reasoning int) string {
	return fmt.Sprintf(`{"input_tokens":%d,"cached_input_tokens":%d,"cache_write_input_tokens":%d,"output_tokens":%d,"reasoning_output_tokens":%d,"total_tokens":%d}`,
		in, cached, write, out, reasoning, in+out)
}

// bare is a call without where it is in its file, which a test of what the
// calls are has no want of.
func bare(c Call) Call {
	c.File, c.From, c.To, c.Msg = "", 0, 0, ""
	return c
}
