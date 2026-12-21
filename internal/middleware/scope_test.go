package middleware

import (
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/gwmw"
)

func TestScopeValuesAcceptsTypedAndJSONLists(t *testing.T) {
	want := []string{"art", "voice"}
	for name, raw := range map[string]any{
		"typed": []string{" Art ", "", "VOICE"},
		"json":  []any{" Art ", "", "VOICE", false},
	} {
		if got := scopeValues(raw); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}

func TestScopeOptionsWatchOneAttempt(t *testing.T) {
	s := scopeFromOptions(map[string]any{"scope": map[string]any{
		"providers": []any{"Art", " voice "},
		"groups":    []any{"g"},
		"models":    []any{"m1"},
		"agents":    []any{"Codex"},
		"keys":      []any{"k1"},
		"protocols": []any{"chat"},
	}})
	in := gwmw.Target{Provider: "aRt", Group: "g", Model: "m1", Agent: "codex", Key: "k1", Protocol: "chat"}
	if !s.watch(in) {
		t.Fatalf("scope didn't watch %+v", in)
	}
	for name, changed := range map[string]gwmw.Target{
		"provider": {Provider: "other", Group: "g", Model: "m1", Agent: "codex", Key: "k1", Protocol: "chat"},
		"group":    {Provider: "art", Group: "other", Model: "m1", Agent: "codex", Key: "k1", Protocol: "chat"},
		"model":    {Provider: "art", Group: "g", Model: "m2", Agent: "codex", Key: "k1", Protocol: "chat"},
		"agent":    {Provider: "art", Group: "g", Model: "m1", Agent: "claude", Key: "k1", Protocol: "chat"},
		"key":      {Provider: "art", Group: "g", Model: "m1", Agent: "codex", Key: "k2", Protocol: "chat"},
		"protocol": {Provider: "art", Group: "g", Model: "m1", Agent: "codex", Key: "k1", Protocol: "responses"},
	} {
		if s.watch(changed) {
			t.Errorf("scope watched %+v after changing %s", changed, name)
		}
	}
}

func TestScopeWildcardAndGlobalReturnEveryAttempt(t *testing.T) {
	targets := []gwmw.Target{
		{},
		{Provider: "art", Group: "g", Model: "m1", Agent: "codex", Key: "k1", Protocol: "chat"},
	}
	for name, options := range map[string]map[string]any{
		"no scope": nil,
		"all":      {"scope": map[string]any{"all": true, "providers": []any{"nobody"}}},
		"global":   {"scope": map[string]any{"global": true, "models": []any{"nobody"}}},
		"wildcard": {"scope": map[string]any{"providers": "*", "models": []any{"nobody"}}},
	} {
		s := scopeFromOptions(options)
		for _, target := range targets {
			if !s.watch(target) {
				t.Errorf("%s didn't watch %+v", name, target)
			}
		}
	}
	if s := scopeFromOptions(map[string]any{"scope": "not an object"}); !s.watch(gwmw.Target{}) {
		t.Fatal("a malformed scope restricted an attempt")
	}
}
