package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/agent"
)

// Pica reads an agent's CLI and looks for the agents again; it never
// installs, updates or uninstalls one (the user's package manager or the
// vendor's own updater does). The two routes that stay are the page's
// reads, and the ones that ran an install or an update are gone.
func TestAgentCLIRoutesAreReadOnly(t *testing.T) {
	sandboxHome(t)
	h := Handler(nil, nil)
	ask := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		var r *http.Request
		if body == "" {
			r = httptest.NewRequest(method, path, nil)
		} else {
			r = httptest.NewRequest(method, path, strings.NewReader(body))
		}
		h.ServeHTTP(rec, r)
		return rec
	}

	// the reads the Agents page makes
	if rec := ask("GET", "/api/agents/cli", ""); rec.Code != http.StatusOK {
		t.Fatalf("GET /api/agents/cli: %d %s", rec.Code, rec.Body)
	} else {
		var out struct {
			Agents  map[string]agent.CLI `json:"agents"`
			Pending bool                 `json:"pending"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("GET /api/agents/cli: %v %s", err, rec.Body)
		}
	}
	if rec := ask("POST", "/api/agents/rescan", `{}`); rec.Code != http.StatusOK {
		t.Fatalf("POST /api/agents/rescan: %d %s", rec.Code, rec.Body)
	}

	// the installs and the updates are no longer routes at all: a page
	// that posts one gets the mux's own 404, and nothing runs
	for _, c := range []struct {
		method, path string
	}{
		{"GET", "/api/agents/install"},
		{"POST", "/api/agents/cli/gemini"},
		{"POST", "/api/agents/uninstall/gemini"},
	} {
		if rec := ask(c.method, c.path, `{}`); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d, want 404: Pica installs and updates no agent", c.method, c.path, rec.Code)
		}
	}
}
