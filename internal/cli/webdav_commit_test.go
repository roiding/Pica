package cli

import (
	"strings"
	"testing"
)

// Pica's CLI exposes Nutstore WebDAV only; the removed GitHub sync
// command and its commit-as identity settings are not advertised.
func TestWebDAVUsageDescribesCurrentCLI(t *testing.T) {
	if webdavKind.cmd != "webdav" || webdavKind.name != "Nutstore" {
		t.Fatalf("webdav kind %+v", webdavKind)
	}
	for _, want := range []string{
		"pica webdav on",
		"pica webdav set",
		"pica webdav now",
		"pica webdav preview",
		"pica webdav off",
	} {
		if !strings.Contains(webdavUsage, want) {
			t.Errorf("pica webdav help does not mention %q", want)
		}
	}
	for _, gone := range []string{"pica github", "commit-as"} {
		if strings.Contains(webdavUsage, gone) {
			t.Errorf("pica webdav help still advertises removed %q", gone)
		}
	}
}
