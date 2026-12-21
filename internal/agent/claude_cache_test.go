package agent

import (
	"path/filepath"
	"strings"
	"testing"
)

// Claude Code's prompt cache is picked in its settings: the user's other
// settings stay, Claude Code's default takes the key out, a legacy tune
// stash is forgotten, and a variable Claude Code reads first leaves the
// file alone.
func TestClaudeCacheSet(t *testing.T) {
	home := tuneSandbox(t)
	path := filepath.Join(home, ".claude", "settings.json")
	flat := func() string { return strings.Join(strings.Fields(tuneFile(t, path)), "") }
	tuneWrite(t, path, `{"theme": "dark", "promptCacheTtl": "1h"}`)
	if s, _ := ClaudeCacheRead(home, ClaudeCacheKnob); s.Value != "1h" || s.Source != "settings" {
		t.Fatalf("read %+v; want the user's own 1h", s)
	}
	if err := ClaudeCacheSet(home, ClaudeCacheKnob, "5m"); err != nil {
		t.Fatal(err)
	}
	if got := flat(); got != `{"theme":"dark","promptCacheTtl":"5m"}` {
		t.Fatalf("after 5m: %s", got)
	}
	if err := ClaudeCacheSet(home, ClaudeSubagentCacheKnob, "1h"); err != nil {
		t.Fatal(err)
	}
	if s, _ := ClaudeCacheRead(home, ClaudeSubagentCacheKnob); s.Value != "1h" {
		t.Fatalf("subagents %+v; want 1h", s)
	}
	for _, knob := range []string{ClaudeCacheKnob, ClaudeSubagentCacheKnob} {
		if err := ClaudeCacheSet(home, knob, ""); err != nil {
			t.Fatal(err)
		}
	}
	if got := flat(); got != `{"theme":"dark"}` {
		t.Fatalf("Claude Code's default left a key: %s", got)
	}
	if err := ClaudeCacheSet(home, ClaudeCacheKnob, ""); err != nil {
		t.Fatalf("default again: %v", err)
	}

	// A pick replaces an old tune stash, so nothing can put an older value
	// back over the user's choice.
	tuneWrite(t, path, `{"promptCacheTtl": "5m"}`)
	stash(map[string]string{tuneKey("claude", ClaudeCacheKnob, ""): `{"set":"5m"}`})
	if err := ClaudeCacheSet(home, ClaudeCacheKnob, "1h"); err != nil {
		t.Fatal(err)
	}
	if got := flat(); got != `{"promptCacheTtl":"1h"}` {
		t.Fatalf("after pick: %s", got)
	}
	if _, ok := tuneStashed("claude", ClaudeCacheKnob, ""); ok {
		t.Fatal("the legacy tune stash stayed after the user's pick")
	}

	for _, bad := range [][2]string{{ClaudeCacheKnob, "2h"}, {"compact", "5m"}, {"cache", "5m"}} {
		if err := ClaudeCacheSet(home, bad[0], bad[1]); err == nil {
			t.Errorf("took %s=%q", bad[0], bad[1])
		}
	}

	// A variable Claude Code reads before the setting: nothing written.
	tuneWrite(t, path, `{"env": {"CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL": "1h"}}`)
	if err := ClaudeCacheSet(home, ClaudeSubagentCacheKnob, "5m"); err == nil {
		t.Fatal("set under CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL")
	}
	if err := ClaudeCacheSet(home, ClaudeSubagentCacheKnob, ""); err == nil {
		t.Fatal("cleared under CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL")
	}
	t.Setenv("FORCE_PROMPT_CACHING_5M", "1")
	if err := ClaudeCacheSet(home, ClaudeCacheKnob, "1h"); err == nil {
		t.Fatal("set under FORCE_PROMPT_CACHING_5M")
	}
	if got := flat(); got != `{"env":{"CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL":"1h"}}` {
		t.Fatalf("wrote under a variable: %s", got)
	}
}
