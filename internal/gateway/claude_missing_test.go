package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/claudecode"
)

// With no Claude Code installed, a Claude account's request is answered
// 503 with Anthropic's install command; Pica downloads nothing and no
// account rests for it.
func TestClaudeRunWithoutClaudeCodeSaysHowToInstall(t *testing.T) {
	fresh(t)
	claudeMadeFirst(t, false)
	t.Setenv("PATH", t.TempDir())
	oldFind := claudeFind
	claudeFind = func() string { return "" }
	t.Cleanup(func() { claudeFind = oldFind })

	srv := New()
	t.Cleanup(srv.subscription.abortAll)
	r := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"claude/claude-sonnet-5","max_tokens":100,"messages":[{"role":"user","content":"hello"}]}`))
	r.Header.Set("x-api-key", Token)
	r.RemoteAddr = "127.0.0.1:12345"
	w := httptest.NewRecorder()
	lanGuard(srv.Handler()).ServeHTTP(w, r)
	body := w.Body.String()
	if w.Code != 503 || !strings.Contains(body, claudeMissingSaid) || !strings.Contains(body, "install it with `"+claudecode.InstallCommand()+"`") {
		t.Fatalf("got %d %s; want 503 with the install command", w.Code, body)
	}
	if strings.Contains(body, "magpie is downloading") || strings.Contains(body, "magpie claude-code install") {
		t.Fatalf("offers a Pica download: %s", body)
	}
	noneRested(t, "claude")
}
