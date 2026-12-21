package update

import "testing"

func TestSourceIsPicaGitHubReleases(t *testing.T) {
	if got := Source(); got != "github" {
		t.Fatalf("source %q, want github", got)
	}
}
