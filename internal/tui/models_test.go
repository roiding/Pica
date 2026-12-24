package tui

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// A provider's refreshed model list updates an open picker while preserving
// its filter and current selection.
func TestTUIModelsChangedUpdatesOpenPicker(t *testing.T) {
	for _, view := range []string{"routing", "provider", "classifier", "agent"} {
		t.Run(view, func(t *testing.T) {
			home(t)
			const id = "sub"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/v1/models" {
					http.NotFound(w, r)
					return
				}
				_, _ = w.Write([]byte("{\"object\":\"list\",\"data\":[{\"id\":\"old-model\",\"object\":\"model\"},{\"id\":\"gpt-6-luna\",\"object\":\"model\",\"display_name\":\"GPT-6 Luna\"}]}"))
			}))
			t.Cleanup(srv.Close)
			base := srv.URL + "/v1"
			if err := provider.Save(provider.Provider{
				ID: id, Name: "Sub", Key: "k", Chat: base,
			}); err != nil {
				t.Fatal(err)
			}
			if err := catalog.SaveLive(id, base, []catalog.Model{{ID: "old-model", Name: "Old Model"}}); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = catalog.SaveLive(id, "", nil) })

			m, want := openModelPicker(t, model{w: 120, h: 40}, view)
			m = typeIn(m, "old-model")
			selected, _ := m.pk.choice()
			if selected == "" {
				t.Fatalf("no model on the cursor before the list changed\n%s", m.View())
			}

			next, _ := m.Update(refetchCmd(id)())
			m = next.(model)
			if !m.flashOK {
				t.Fatalf("the provider refresh failed: %s", m.flash)
			}
			if got, _ := m.pk.choice(); got != selected || m.pk.input.Value() != "old-model" || m.mode != modePick {
				t.Fatalf("the list change altered the open picker: choice %q, filter %q, mode %v", got, m.pk.input.Value(), m.mode)
			}

			m.pk.input.SetValue("gpt-6-luna")
			m.pk.refilter()
			if got, _ := m.pk.choice(); got != want || len(m.pk.match) == 0 {
				t.Fatalf("the picker lacks the newly listed model: got %q, want %q\n%s", got, want, m.View())
			}
		})
	}
}

// The timer returned for a missing list runs another fetch command when it
// fires, then sends the resulting models message back through Update.
func TestTUIRetryRunsTheModelFetch(t *testing.T) {
	home(t)
	old := modelsRetry
	modelsRetry = 0
	t.Cleanup(func() { modelsRetry = old })

	m := model{w: 120, h: 40}
	_, retry := m.Update(modelsMsg{missing: true})
	if retry == nil {
		t.Fatal("a missing model list scheduled no retry")
	}
	msg := retry()
	if fetched, ok := msg.(modelsMsg); !ok || fetched.missing {
		t.Fatalf("retry returned %#v, want a completed models message", msg)
	}
}

// openModelPicker opens one of the terminal's model pickers and says what
// the newly listed provider model is called there.
func openModelPicker(t *testing.T, m model, view string) (model, string) {
	t.Helper()
	switch view {
	case "provider":
		m.page = pageProviders
		m.reloadProviders()
		for i, p := range m.provs {
			if p.ID == "sub" {
				m.prow = i
			}
		}
		m.openProviderModels("sub")
		return m, "gpt-6-luna"
	case "classifier":
		m.page = pageGroups
		m.openClassifier(provider.Group{ID: "test", Name: "Test"})
	case "agent":
		a, err := agent.Find("codex")
		if err != nil {
			t.Fatal(err)
		}
		m.agents = []*agent.Agent{a}
		m.reload()
		m.openFieldPicker()
	default:
		m.page = pageGroups
		m.openMemberPicker(pickMsg{newGroup: "Test"})
	}
	return m, "sub/gpt-6-luna"
}
