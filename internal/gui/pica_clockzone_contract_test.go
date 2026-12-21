package gui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/testenv"
)

// The Codex warm-up route keeps the zone the page sends with the time;
// setting it without a zone leaves it on this computer's clock.
func TestPicaCodexWarmAtRouteKeepsZone(t *testing.T) {
	sandboxHome(t)
	testenv.Zone(t, time.UTC)
	call := func(path, body string) {
		t.Helper()
		rec := httptest.NewRecorder()
		Handler(nil, nil).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
	}
	call("/api/settings/codex-warm-at", `{"user":"A@example.com","at":"06:00","zone":"Asia/Shanghai"}`)
	s := settings.Load()
	if got, want := s.CodexWarmAtOf["a@example.com"], "06:00"; got != want {
		t.Fatalf("warm-up time: %q, want %q", got, want)
	}
	if got := s.ClockIn(settings.ClockCodexWarmOf("a@example.com"), time.Local).String(); got != "Asia/Shanghai" {
		t.Fatalf("warm-up zone: %q", got)
	}

	call("/api/settings/codex-warm-at", `{"user":"A@example.com","at":"07:00"}`)
	if s := settings.Load(); s.ClockIn(settings.ClockCodexWarmOf("a@example.com"), time.Local) != time.Local {
		t.Fatalf("an older page's zone was kept: %v", s.ClockZones)
	}
}
