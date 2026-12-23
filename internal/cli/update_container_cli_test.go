package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/update"
)

// `pica update` in the Docker image (/magpie, run as nonroot) failed with
// the rename's "permission denied"; it now names the release to download
// and recreate the container from. Outside a container it goes on to the
// download as before.
func TestUpdateInContainerSaysDownloadRelease(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder this user may not write to")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(update.Release{Version: "0.1.11", URL: update.ReleasePage("0.1.11"),
			Assets: map[string]update.Asset{update.BinaryAsset(): {URL: "http://" + r.Host + "/asset", SHA256: strings.Repeat("0", 64)}}})
	}))
	defer srv.Close()
	t.Setenv("MAGPIE_UPDATE_FEED", srv.URL)
	dir := t.TempDir()
	exe := filepath.Join(dir, "magpie")
	if err := os.WriteFile(exe, []byte("magpie"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o755)
	wasV, wasX, wasE, wasC := version, updateExecutable, updateCanElevate, updateInContainer
	t.Cleanup(func() { version, updateExecutable, updateCanElevate, updateInContainer = wasV, wasX, wasE, wasC })
	version = "0.1.10"
	updateExecutable = func() (string, error) { return exe, nil }
	updateCanElevate = func() bool { return false }

	updateInContainer = func() bool { return true }
	err := updateCmd([]string{"update"})
	if err == nil || !strings.Contains(err.Error(), "download release 0.1.11") || !strings.Contains(err.Error(), update.ReleasePage("0.1.11")) {
		t.Fatalf("in a container: %v", err)
	}

	updateInContainer = func() bool { return false }
	if err := updateCmd([]string{"update"}); err == nil || strings.Contains(err.Error(), "download release") {
		t.Fatalf("outside one: %v", err)
	}
}

// With an update webhook set (MAGPIE_UPDATE_HOOK, as a compose file sets
// it; Sunwuyuan on Discord), `pica update` in a container asks it for
// the version out instead of saying to pull the image, with its token, and
// a webhook that refuses is said with its status and without its path or
// token.
func TestUpdateInContainerAsksTheWebhook(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder this user may not write to")
	}
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(update.Release{Version: "0.1.11", URL: update.ReleasePage("0.1.11"),
			Assets: map[string]update.Asset{update.BinaryAsset(): {URL: "http://" + r.Host + "/asset", SHA256: strings.Repeat("0", 64)}}})
	}))
	defer feed.Close()
	t.Setenv("MAGPIE_UPDATE_FEED", feed.URL)
	var mu sync.Mutex
	status := http.StatusOK
	var got []string
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		got = append(got, r.Header.Get("Authorization")+" "+b["version"]+" "+b["current"])
		code := status
		mu.Unlock()
		w.WriteHeader(code)
	}))
	defer hook.Close()
	t.Setenv("MAGPIE_UPDATE_HOOK", hook.URL+"/v1/update/s3cr3t-path")
	t.Setenv("MAGPIE_UPDATE_HOOK_TOKEN", "s3cr3t-token")
	dir := t.TempDir()
	exe := filepath.Join(dir, "magpie")
	if err := os.WriteFile(exe, []byte("magpie"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o755)
	wasV, wasX, wasE, wasC := version, updateExecutable, updateCanElevate, updateInContainer
	t.Cleanup(func() { version, updateExecutable, updateCanElevate, updateInContainer = wasV, wasX, wasE, wasC })
	version = "0.1.10"
	updateExecutable = func() (string, error) { return exe, nil }
	updateCanElevate = func() bool { return false }
	updateInContainer = func() bool { return true }

	if err := updateCmd([]string{"update"}); err != nil {
		t.Fatalf("with a webhook: %v", err)
	}
	mu.Lock()
	if len(got) != 1 || got[0] != "Bearer s3cr3t-token 0.1.11 0.1.10" {
		t.Fatalf("the webhook got %q", got)
	}
	status = http.StatusUnauthorized
	mu.Unlock()
	err := updateCmd([]string{"update"})
	if err == nil || !strings.Contains(err.Error(), "answered 401") || strings.Contains(err.Error(), "s3cr3t") {
		t.Fatalf("a webhook that refuses: %v", err)
	}
}
