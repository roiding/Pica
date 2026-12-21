package middleware

import (
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/gwmw"
)

// scope is a middleware's production range. An empty scope is global,
// which is what an old plugin gets: it is asked on every hook.
type scope struct {
	providers []string
	groups    []string
	models    []string
	agents    []string
	keys      []string
	protocols []string
}

// watch says whether one hook call is in this middleware's range. Values
// in one dimension are alternatives; dimensions are all required. The
// target is the candidate actually tried, so after failover a middleware
// follows the provider that answered rather than the one first chosen.
func (s scope) watch(target gwmw.Target) bool {
	return s.has(s.providers, target.Provider) &&
		s.has(s.groups, target.Group) &&
		s.has(s.models, target.Model) &&
		s.has(s.agents, target.Agent) &&
		s.has(s.keys, target.Key) &&
		s.has(s.protocols, target.Protocol)
}

// candidateOnly says a scope names a dimension that routing settles only
// once a candidate is known: the provider, the group a member belongs to,
// or the model it is sent under. onRequest runs before any of them is
// known, so those hooks wait for Candidate instead of being run against
// an empty target: that would let one scoped to a provider
// change every request before the gateway picked one.
func (s scope) candidateOnly() bool {
	return len(s.providers) > 0 || len(s.groups) > 0 || len(s.models) > 0
}

func (s scope) has(values []string, want string) bool {
	want = strings.ToLower(strings.TrimSpace(want))
	if len(values) == 0 {
		return true
	}
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// scopeFromOptions reads an installed middleware's configured range.
// Values are exact ids or names compared without case; a wildcard (*)
// means every value in that dimension and an empty list means no filter.
func scopeFromOptions(options map[string]any) scope {
	raw, ok := options["scope"]
	if !ok {
		return scope{}
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return scope{}
	}
	for _, key := range []string{"all", "global"} {
		if set, ok := obj[key].(bool); ok && set {
			return scope{}
		}
	}
	s := scope{
		providers: scopeValues(obj["providers"]),
		groups:    scopeValues(obj["groups"]),
		models:    scopeValues(obj["models"]),
		agents:    scopeValues(obj["agents"]),
		keys:      scopeValues(obj["keys"]),
		protocols: scopeValues(obj["protocols"]),
	}
	for _, values := range [][]string{s.providers, s.groups, s.models, s.agents, s.keys, s.protocols} {
		if slices.Contains(values, "*") {
			return scope{}
		}
	}
	return s
}

func scopeValues(raw any) []string {
	list, ok := raw.([]any)
	if !ok {
		switch values := raw.(type) {
		case []string:
			out := make([]string, 0, len(values))
			for _, text := range values {
				text = strings.ToLower(strings.TrimSpace(text))
				if text != "" {
					out = append(out, text)
				}
			}
			return out
		case string:
			list = []any{values}
		default:
			return nil
		}
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		text, ok := item.(string)
		if !ok {
			continue
		}
		text = strings.ToLower(strings.TrimSpace(text))
		if text == "" {
			continue
		}
		out = append(out, text)
	}
	return out
}
