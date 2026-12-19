package sessions

import "testing"

func TestAlmaModel(t *testing.T) {
	for _, c := range []struct{ model, provider, want string }{
		{"plugin:openai-codex-auth:openai-codex:gpt-5.4", "plugin", "gpt-5.4"},
		{"claude-subscription:claude-opus-4-6", "claude-subscription", "claude-opus-4-6"},
		{"muqbtywmwhw85ee22l:anthropic/claude-opus-5-5", "muqbtywmwhw85ee22l", "anthropic/claude-opus-5-5"},
		{"gemini:gemini-3.1-pro-preview", "", "gemini-3.1-pro-preview"},
		{"ollama:qwen3:8b", "ollama", "qwen3:8b"},
		{"gemini-2.5-pro", "", "gemini-2.5-pro"},
	} {
		if got := almaModel(c.model, c.provider); got != c.want {
			t.Errorf("almaModel(%q, %q) = %q, want %q", c.model, c.provider, got, c.want)
		}
	}
}
