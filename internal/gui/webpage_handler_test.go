package gui

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/gateway"
)

// webPageHandler serves magpie web's own page and restores its package-wide
// marker after the test, so later tests don't inherit browser gateway mode.
func webPageHandler(t *testing.T, w Windows, gw *gateway.Server) http.Handler {
	t.Helper()
	was := webPage.Load()
	t.Cleanup(func() {
		webPage.Store(was)
	})
	return Handler(w, gw)
}

// Every test that serves magpie web's page goes through webPageHandler, so
// none leaves the package in magpie web's gateway mode.
func TestWebPageHandlerEveryWhere(t *testing.T) {
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	direct := regexp.MustCompile(`\bHandler\((askingHost\{)?webHost\{`)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if direct.MatchString(line) && !strings.Contains(line, "webPageHandler(") {
				t.Errorf("%s:%d serves magpie web's page without webPageHandler: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
}
