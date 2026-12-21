package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// kawa_tsura on X: a group copied from another magpie named a classifier
// this magpie can't ask (its provider switched off here), the preview had no
// way to change it, and Import failed with "magpie knows no model ... to
// classify with". The preview says the classifier magpie picked in its
// place, Import adds the group with it, and the user's own pick
// (use.classifier) goes in its place.
func TestTextImportClassifierItCantAsk(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("APPDATA", t.TempDir())
	for _, p := range []provider.Provider{
		{ID: "a", Name: "a", Key: "sk-k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m1", "m2"}},
		{ID: "offp", Name: "offp", Key: "sk-k", Chat: "http://127.0.0.1:1/v1", Models: []string{"judge"}, Off: true},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := json.Marshal(provider.SharedGroup{Magpie: provider.ShareMark, Version: provider.ShareVersion, Group: provider.Group{
		ID: "smart", Name: "Smart", Members: []string{"a/m1", "a/m2"}, Routing: provider.Ordered, Classifier: "offp/judge",
		Rules: []provider.Rule{{Use: "a/m2", Intent: "a quick question"}, {Use: "a/m1", Intent: "hard work"}},
	}})
	text := string(raw)
	mux := http.NewServeMux()
	groupRoutes(mux)
	do := func(path string, body any) (int, string) {
		raw, _ := json.Marshal(body)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(string(raw))))
		return w.Code, w.Body.String()
	}

	// as the Routing page's Import asks it
	code, body := do("/api/groups/preview", map[string]any{"text": text, "use": map[string]string{}})
	var pv localPreviewJSON
	_ = json.Unmarshal([]byte(body), &pv)
	if code != 200 || pv.Plan.Classifier != "a/m1" || !pv.Plan.ClassifierPicked || pv.Plan.ClassifierShared != "offp/judge" || !pv.Plan.Asks || pv.Plan.Dropped != 0 {
		t.Fatalf("preview: %d %s", code, body)
	}
	code, body = do("/api/groups/import", map[string]any{"text": text, "use": map[string]string{}})
	var st groupsJSON
	_ = json.Unmarshal([]byte(body), &st)
	if code != 200 || st.Imported == nil || st.Imported.Classifier != "a/m1" {
		t.Fatalf("import: %d %s", code, body)
	}
	if g, _, _ := provider.FindGroup(provider.GroupPrefix + st.Imported.ID); g.Classifier != "a/m1" || len(g.Rules) != 2 {
		t.Fatalf("imported %+v", g)
	}

	// the user's own pick
	use := map[string]string{provider.UseClassifier: "a/m2"}
	code, body = do("/api/groups/preview", map[string]any{"text": text, "use": use})
	pv = localPreviewJSON{}
	_ = json.Unmarshal([]byte(body), &pv)
	if code != 200 || pv.Plan.Classifier != "a/m2" || pv.Plan.ClassifierPicked {
		t.Fatalf("preview with the user's pick: %d %s", code, body)
	}
	code, body = do("/api/groups/import", map[string]any{"text": text, "use": use})
	st = groupsJSON{}
	_ = json.Unmarshal([]byte(body), &st)
	if code != 200 || st.Imported == nil {
		t.Fatalf("import with the user's pick: %d %s", code, body)
	}
	if g, _, _ := provider.FindGroup(provider.GroupPrefix + st.Imported.ID); g.Classifier != "a/m2" {
		t.Fatalf("imported with the user's pick %+v", g)
	}
}
