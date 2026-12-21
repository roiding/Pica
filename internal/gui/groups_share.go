package gui

import (
	"encoding/json"
	"net/http"

	"github.com/yetone/magpie/internal/provider"
)

// A routing group copied as text (provider.ShareGroup): the preview of
// what importing it would make here, and the import itself, as actions of
// POST /api/groups/{action}. A link to a group shared elsewhere is not
// read: only the text a magpie copies is taken.

// localPreviewJSON is preview's answer: the text read, and what importing
// it would make here.
type localPreviewJSON struct {
	Text   string                `json:"text"`
	Plan   provider.ImportPlan   `json:"plan"`
	Shared *provider.SharedGroup `json:"shared"`
}

// groupImportAction answers preview and import for a group as text.
func groupImportAction(rw http.ResponseWriter, text string, replace bool, use map[string]string, action string) {
	s, err := provider.ReadShared(text)
	if err != nil {
		fail(rw, err)
		return
	}
	if action == "preview" {
		shared := s
		writeJSON(rw, localPreviewJSON{Text: mustJSONText(s), Plan: provider.PlanImport(shared, provider.WithNear(shared, use), replace), Shared: &shared})
		return
	}
	res, err := provider.ImportShared(s, provider.WithNear(s, use), replace)
	if err != nil {
		fail(rw, err)
		return
	}
	st := groupsState()
	st.Imported = &res
	writeJSON(rw, st)
}

func mustJSONText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
