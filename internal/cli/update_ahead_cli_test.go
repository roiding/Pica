package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/update"
)

// Pica publishes one release stream, so a feed behind the installed build
// is still named instead of claiming it is up to date.
func TestUpdateAheadOfChannelSaysSo(t *testing.T) {
	groupsHome(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(update.Release{Version: "0.1.4395", Assets: map[string]update.Asset{
			update.BinaryAsset(): {URL: "https://example.invalid/asset", SHA256: strings.Repeat("0", 64)},
		}})
	}))
	defer srv.Close()
	t.Setenv("MAGPIE_UPDATE_FEED", srv.URL)
	if err := settings.Save(settings.Settings{UpdateChannel: settings.UpdateDaily}); err != nil {
		t.Fatal(err)
	}
	was := version
	t.Cleanup(func() { version = was })

	version = "0.1.4445"
	out, err := stdoutOf(t, func() error { return updateCmd([]string{"update", "check"}) })
	if err != nil || !strings.Contains(out, "is newer than the daily channel's 0.1.4395") || !strings.Contains(out, "pica update channel every") || strings.Contains(out, "up to date") {
		t.Fatalf("ahead of daily: %v %q", err, out)
	}
	version = "0.1.4395"
	out, err = stdoutOf(t, func() error { return updateCmd([]string{"update", "check"}) })
	if err != nil || !strings.Contains(out, "is up to date on the daily channel") {
		t.Fatalf("daily's own version: %v %q", err, out)
	}
}
