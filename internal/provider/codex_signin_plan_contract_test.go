package provider

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/magpie/internal/codexcat"
)

// CodexSignInPlan is still live outside the removed built-in provider:
// codexcat.AutoReviewModel uses it for the Free-plan auto-review default,
// which gateway-routing promises. It reads Codex's own sign-in, and an
// absent sign-in is unknown, not a plan.
func TestCodexSignInPlanContract(t *testing.T) {
	home := signIn(t)
	if got := CodexSignInPlan(); got != "pro" {
		t.Fatalf("plan %q", got)
	}
	if codexcat.SignInPlan == nil || codexcat.SignInPlan() != "pro" {
		t.Fatal("codexcat doesn't read the sign-in's plan")
	}
	if err := os.Remove(filepath.Join(home, ".codex", "auth.json")); err != nil {
		t.Fatal(err)
	}
	if got := CodexSignInPlan(); got != "" {
		t.Fatalf("signed out: plan %q", got)
	}
}
