package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/gui"
)

func TestCodexCatalogFollowsModelsAddedInTheApp(t *testing.T) {
	home := t.TempDir()
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home,
		"APPDATA": filepath.Join(home, "AppData", "Roaming"), "LOCALAPPDATA": filepath.Join(home, "AppData", "Local"),
		"XDG_CONFIG_HOME": filepath.Join(home, ".config"), "XDG_CACHE_HOME": filepath.Join(home, ".cache"),
		"XDG_DATA_HOME": filepath.Join(home, ".local", "share")} {
		t.Setenv(k, v)
	}
	was := catalog.Changed
	catalog.Changed = nil
	t.Cleanup(func() {
		agent.SyncCatalogSettled()
		catalog.Changed = was
	})
	h := gui.Handler(nil, nil)
	post := func(path, body string) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	dir := filepath.Join(home, ".codex")
	t.Setenv("CODEX_HOME", dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("model = \"alpha-one\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	names := func() string {
		raw, err := os.ReadFile(filepath.Join(dir, "magpie-models.json"))
		if err != nil {
			t.Fatal(err)
		}
		var list struct{ Models []struct{ Slug string } }
		if err := json.Unmarshal(raw, &list); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, entry := range list.Models {
			out = append(out, entry.Slug)
		}
		return strings.Join(out, " ")
	}

	syncAgentsOnChange()
	post("/api/provider/save", `{"id":"v","name":"V","chat":"http://127.0.0.1:1/v1","key":"k","models":["alpha-one"],"new":true}`)
	post("/api/agents/connect/codex", `{}`)
	agent.SyncCatalogSettled()
	if n := names(); !strings.Contains(n, "v/alpha-one") {
		t.Fatalf("Codex's initial catalog: %q", n)
	}

	for _, c := range []struct{ name, body, want string }{
		{"model added", `{"id":"v","from":"v","name":"V","chat":"http://127.0.0.1:1/v1","models":["alpha-one","beta-two"]}`, "v/beta-two"},
		{"provider added", `{"id":"w","name":"W","chat":"http://127.0.0.1:1/v1","key":"k2","models":["gamma-three"],"new":true}`, "w/gamma-three"},
	} {
		post("/api/provider/save", c.body)
		// the sync runs behind the save: waited for, up to a bound far
		// past what it takes
		for end := time.Now().Add(20 * time.Second); !strings.Contains(names(), c.want) && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		}
		if n := names(); !strings.Contains(n, c.want) {
			t.Fatalf("%s: the profile lists %q", c.name, n)
		}
	}
}
