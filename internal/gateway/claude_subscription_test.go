package gateway

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/yetone/magpie/internal/testenv"
)

// fakeClaude answers each line it is given with the process it runs in and
// how many turns that process has had, as Claude Code's stream-json does.
// A test calls it before New(), for runsEndWithTest.
func fakeClaude(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("a shell script stands in for Claude Code")
	}
	dir := t.TempDir()
	script := `#!/bin/sh
n=0
while read -r line; do
  n=$((n+1))
  echo '{"type":"stream_event","event":{"type":"message_start","message":{"id":"m","model":"claude-sonnet-5","usage":{"input_tokens":1}}}}'
  echo '{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"pid '$$' turn '$n'"}}}'
  echo '{"type":"stream_event","event":{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}}'
  echo '{"type":"stream_event","event":{"type":"message_stop"}}'
  echo '{"type":"result","subtype":"success","is_error":false,"result":""}'
done
`
	testenv.Program(t, filepath.Join(dir, "claude"), script)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	runsEndWithTest(t, dir)
}

// runsEndWithTest fails the test, and ends the runs, when a Claude Code run
// of the fake in dir is still going after the test's cleanups.
func runsEndWithTest(t *testing.T, dir string) {
	t.Helper()
	dir = filepath.Clean(dir)
	t.Cleanup(func() {
		t.Helper()
		var left []*subscriptionRun
		bridges.Range(func(key, _ any) bool {
			b := key.(*subscriptionBridge)
			b.mu.Lock()
			for _, run := range b.runs {
				if run.cmd == nil || filepath.Dir(run.cmd.Path) != dir {
					continue
				}
				run.mu.Lock()
				closed := run.closed
				run.mu.Unlock()
				if !closed {
					left = append(left, run)
				}
			}
			b.mu.Unlock()
			return true
		})
		if len(left) > 0 {
			t.Errorf("Claude Code runs the test started, still going after it: %d", len(left))
		}
		for _, run := range left {
			run.abort()
		}
	})
}
