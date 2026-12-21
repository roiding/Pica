package agent

// Legacy Codex migration and shared config helpers. The Usage advisor was
// removed; this file keeps only the migration that moves an older
// model_auto_compact_token_limit into Long conversations and the home
// helper shared by the remaining agent readers.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

const (
	TuneCompact     = "compact"
	codexCompactKey = "model_auto_compact_token_limit"
	tuneLongKey     = "tune.long.compact"
)

type tuneLong struct {
	CompactAt int  `json:"compactAt"`
	Full      bool `json:"full"`
	Default   bool `json:"default,omitempty"`
	Set       int  `json:"set"`
}

func longKey(s settings.Settings, agent string) string {
	if _, own := s.AgentCompacts[agent]; own {
		return tuneLongKey + "." + agent
	}
	return tuneLongKey
}

func tuneLongStashed(key string) (tuneLong, bool) {
	raw := stashShared()[key]
	var st tuneLong
	if raw == "" || json.Unmarshal([]byte(raw), &st) != nil {
		return tuneLong{}, false
	}
	return st, true
}

// longApply puts n in Long conversations, keeping what was there for the
// legacy migration. Sync then writes it into every agent magpie routes.
func longApply(agent string, n int) error {
	s := settings.Load()
	key, a := longKey(s, agent), s.ForAgent(agent)
	st, ok := tuneLongStashed(key)
	if !ok {
		st = tuneLong{CompactAt: a.CompactAt, Full: a.FullContext, Default: a.FullContext && a.DefaultWindow}
	}
	st.Set = n
	b, _ := json.Marshal(st)
	stash(map[string]string{key: string(b)})
	if key != tuneLongKey {
		return provider.SetAgentCompact(agent, &settings.AgentCompact{At: n})
	}
	return provider.SetCompactAt(n)
}

// tuneMigrateCodex moves a model_auto_compact_token_limit older Pica
// wrote into Codex's config.toml into Long conversations, and puts back
// what the file had. A limit the user changed after Pica wrote it stays.
func tuneMigrateCodex(home string) {
	st, ok := tuneStashed("codex", TuneCompact, "")
	if !ok {
		return
	}
	p := tunePlace{path: filepath.Join(here(home).codexHome(), "config.toml"), key: codexCompactKey, toml: true}
	v, has := p.get()
	if !has || strings.Trim(v, `"'`) != st.Set {
		forget(tuneKey("codex", TuneCompact, ""))
		return
	}
	if n, err := strconv.Atoi(st.Set); err == nil && n > 0 {
		if err := longApply("codex", codexLongTakes(n)); err != nil {
			return
		}
	}
	var err error
	if st.Had {
		err = edit.SetTOMLTop(p.path, edit.KV{Path: p.key, Value: tomlRaw(st.Raw)})
	} else {
		err = edit.DelTOMLTop(p.path, p.key)
	}
	if err == nil {
		forget(tuneKey("codex", TuneCompact, ""))
	}
}

func codexLongTakes(n int) int {
	s := settings.Load().ForAgent("codex")
	if s.CompactAt == 0 || s.FullContext {
		return n
	}
	return min(n, s.Compact())
}

type tuneStash struct {
	Had bool   `json:"had"`
	Raw string `json:"raw,omitempty"`
	Set string `json:"set"`
}

func tuneKey(agent, knob, model string) string {
	k := "tune." + agent + "." + knob
	if model != "" {
		k += "." + model
	}
	return k
}

func tuneHome(home string) string {
	if home != "" {
		return home
	}
	h, _ := os.UserHomeDir()
	return h
}

type tunePlace struct {
	path   string
	key    string
	toml   bool
	env    []string
	remote bool
	id     string
}

func (p tunePlace) get() (string, bool) {
	if p.toml {
		return edit.GetTOMLTop(p.path, p.key)
	}
	return edit.GetJSON(p.path, p.key)
}

func (p tunePlace) envOf(k string) string {
	if v, _ := edit.GetJSON(p.path, "env."+k); v != "" {
		return v
	}
	if p.remote {
		return ""
	}
	return os.Getenv(k)
}

func (p tunePlace) scope(agent string) string {
	if p.id != "" {
		return p.id
	}
	return agent
}

func tuneStashed(agent, knob, model string) (tuneStash, bool) {
	raw := stashShared()[tuneKey(agent, knob, model)]
	if raw == "" {
		return tuneStash{}, false
	}
	var st tuneStash
	if json.Unmarshal([]byte(raw), &st) != nil {
		return tuneStash{}, false
	}
	return st, true
}

func tomlRaw(raw string) any {
	if n, err := strconv.Atoi(raw); err == nil {
		return n
	}
	return strings.Trim(raw, `"'`)
}
