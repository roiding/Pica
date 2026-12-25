package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/agentenv"
	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/filememo"
)
// mythosCatalogs puts models.dev's catalogs as they were on 10-27, cut to
// Claude, where magpie keeps them: Claude Mythos 5.1 is in the anthropic
// lab (models.json) and in no provider's list (api.json).
func mythosCatalogs(t *testing.T) {
	t.Helper()
	for src, dst := range map[string]string{
		"../catalog/testdata/models.dev-2026-10-27-claude.json":         catalog.CachePath(),
		"../catalog/testdata/models.dev-labs-2026-10-27-anthropic.json": catalog.LabsPath(),
	} {
		b, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		os.MkdirAll(filepath.Dir(dst), 0o755)
		if err := os.WriteFile(dst, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	catalog.Reset()
	t.Cleanup(catalog.Reset)
	filememo.Forget()
}

// what Claude Code keeps in .claude.json from Anthropic's answer to its
// bootstrap, in the shape its 2.1.311 reads it
func claudeCodeState(t *testing.T, path, email string, options []map[string]any, access []map[string]any, costs map[string]any) {
	t.Helper()
	writeFile(t, path, map[string]any{
		"oauthAccount":                     map[string]any{"emailAddress": email, "accountUuid": "u-" + email},
		"additionalModelOptionsCache":      options,
		"additionalModelOptionsAnsweredAt": time.Now().UnixMilli(),
		"modelAccessCache":                 access,
		"additionalModelCostsCache":        costs,
	})
}
// alone gets the lab's window, reply limit, name and thinking: an
// Anthropic API key whose /v1/models has Claude Mythos 5.1.
func TestAnthropicKeyGatedModelDescribed(t *testing.T) {
	isolate(t)
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	t.Setenv("PATH", h)
	for _, v := range agentenv.Vars {
		t.Setenv(v, "")
	}
	mythosCatalogs(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"data":[{"type":"model","id":"claude-mythos-5-1","created_at":"2026-09-01T00:00:00Z"},` +
			`{"type":"model","id":"claude-sonnet-5","display_name":"Claude Sonnet 5"}],"has_more":false}`))
	}))
	defer srv.Close()
	if err := Save(Provider{ID: "anth", Name: "Anthropic key", Anthropic: srv.URL + "/v1", Key: "sk-ant-test"}); err != nil {
		t.Fatal(err)
	}
	q, err := Find("anth")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	e, ok := EntryOf("anth/claude-mythos-5-1")
	if !ok {
		t.Fatal("Mythos 5.1 not listed")
	}
	if e.Context != 1_000_000 || e.Output != 128_000 || e.Default != "Claude Mythos 5.1" && e.Name != "Claude Mythos 5.1" || len(e.Efforts) == 0 {
		t.Errorf("entry = id %s name %q default %q context %d output %d efforts %v", e.ID, e.Name, e.Default, e.Context, e.Output, e.Efforts)
	}
}

// #6418's fixture (pwn2ooown): models.dev's anthropic list with Sonnet 5.5
const (
	fableOrg     = "00000000-0000-4000-8000-000000000002"
	fableAccount = "00000000-0000-4000-8000-000000000001"
	fableCatalog = `{"version": 2, "fetchedAt": 1763100000000, "staleAt": 1763103600000,
 "catalog": {"surface": "cc", "config": {"id": "cc", "models": [{
   "id": "claude-fable-5-2", "name": "Fable 5.2", "short_name": "Fable", "section": "main",
   "runtime": {"max_input_tokens": 1000000, "max_output_tokens": 128000,
               "effort_levels": ["low", "medium", "high"], "default_effort": "medium"}
 }], "provider_alias_targets": {}, "settings_vocabulary": {}},
   "state": {"id": "cc", "model": "claude-fable-5-2", "thinking": {"type": "effort", "effort": "medium"}}}}`
)

	t.Helper()
// A model-catalog file of a version or surface not known here is not
// taken as a catalog with no models.
func TestClaudeCatalogUnknownShape(t *testing.T) {
	for _, s := range []string{`{"version":3,"catalog":{"surface":"cc","config":{"models":[]}}}`, `{"version":2,"catalog":{"surface":"web","config":{"models":[]}}}`, `{"version":2}`, `{"version":2,"catalog":`} {
		if _, err := parseClaudeCatalog([]byte(s)); err == nil {
			t.Errorf("%s parsed", s)
		}
	}
	c, err := parseClaudeCatalog([]byte(fableCatalog))
	if err != nil || len(c.models) != 1 || c.models[0].id != "claude-fable-5-2" {
		t.Fatalf("%+v %v", c, err)
	}
}
