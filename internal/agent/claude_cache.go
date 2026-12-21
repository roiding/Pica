package agent

import (
	"fmt"
	"strings"

	"github.com/yetone/magpie/internal/edit"
)

// Claude Code's prompt-cache lifetimes, as its settings.json and the
// variables that take precedence over it have them.
const (
	ClaudeCacheKnob          = "cache_ttl"
	ClaudeSubagentCacheKnob  = "subagent_cache_ttl"
)

// ClaudeCacheSetting is one prompt-cache lifetime as Claude Code reads it.
type ClaudeCacheSetting struct {
	Value  string `json:"value,omitempty"`
	Source string `json:"source,omitempty"`
	Locked string `json:"locked,omitempty"`
}

func (settings ClaudeSettings) cachePlace(knob string) (tunePlace, error) {
	p := tunePlace{path: settings.path, remote: settings.distro != nil, id: settings.id}
	switch knob {
	case ClaudeCacheKnob:
		p.key = "promptCacheTtl"
		p.env = []string{"FORCE_PROMPT_CACHING_5M", "CLAUDE_CODE_PROMPT_CACHE_TTL"}
	case ClaudeSubagentCacheKnob:
		p.key = "subagentPromptCacheTtl"
		p.env = []string{"FORCE_PROMPT_CACHING_5M", "CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL"}
	default:
		return tunePlace{}, fmt.Errorf("Claude Code has no prompt cache %q", knob)
	}
	return p, nil
}

func claudeCacheReadAt(p tunePlace) (ClaudeCacheSetting, error) {
	var s ClaudeCacheSetting
	for _, k := range p.env {
		if v := p.envOf(k); v != "" && v != "0" && v != "false" {
			s.Locked = k
			s.Value, s.Source = v, "env"
			if k == "FORCE_PROMPT_CACHING_5M" {
				s.Value = "5m"
			}
			break
		}
	}
	if s.Locked == "" {
		if v, ok := p.get(); ok && v != "auto" {
			s.Value, s.Source = strings.Trim(v, `"'`), "settings"
		}
	}
	return s, nil
}

// ClaudeCacheRead reads one of Claude Code's prompt-cache lifetimes on
// this computer, under home ("" for the user's).
func ClaudeCacheRead(home, knob string) (ClaudeCacheSetting, error) {
	return localClaudeSettings(home).Cache(knob)
}

// ClaudeCacheSet writes one of Claude Code's prompt-cache lifetimes:
// "5m", "1h", or "" taking the key out for Claude Code's own default.
func ClaudeCacheSet(home, knob, value string) error {
	return localClaudeSettings(home).SetCache(knob, value)
}

func (settings ClaudeSettings) Cache(knob string) (ClaudeCacheSetting, error) {
	p, err := settings.cachePlace(knob)
	if err != nil {
		return ClaudeCacheSetting{}, err
	}
	return claudeCacheReadAt(p)
}

func (settings ClaudeSettings) SetCache(knob, value string) error {
	if knob != ClaudeCacheKnob && knob != ClaudeSubagentCacheKnob {
		return fmt.Errorf("Claude Code has no prompt cache %q", knob)
	}
	if value != "" && value != "5m" && value != "1h" {
		return fmt.Errorf("the cache is kept 5m or 1h, not %q", value)
	}
	p, err := settings.cachePlace(knob)
	if err != nil {
		return err
	}
	if cur, _ := claudeCacheReadAt(p); cur.Locked != "" {
		return fmt.Errorf("%s=%s is set and comes before the setting: take it out first", cur.Locked, cur.Value)
	}
	forget(tuneKey(p.scope("claude"), knob, ""))
	if value == "" {
		if _, ok := p.get(); !ok {
			return nil
		}
		return edit.DelJSON(p.path, p.key)
	}
	return edit.SetJSON(p.path, edit.KV{Path: p.key, Value: value})
}
