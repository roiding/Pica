package tui

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/provider"
)

// fakeProvider adds a provider whose models are listed by a server of the
// test's own. While down is there, the list fails, as with no network.
func fakeProvider(t *testing.T, h string) (down string) {
	t.Helper()
	down = filepath.Join(h, "provider-down")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := os.Stat(down); err == nil || r.URL.Path != "/v1/models" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var data []map[string]any
		for _, id := range []string{"old-model", "gpt-6-luna"} {
			data = append(data, map[string]any{"id": id, "object": "model", "display_name": id})
		}
		json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
	}))
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{
		ID:     "sub",
		Name:   "Sub",
		Key:    "k",
		Chat:   srv.URL + "/v1",
		Models: []string{"old-model"},
	}); err != nil {
		t.Fatal(err)
	}
	// FetchNew's backoff is process-wide, so this home needs its own state too.
	provider.ForgetAccounts()
	// a cold models.dev sync answered here: no test request leaves this
	// process
	client := http.DefaultClient
	http.DefaultClient = &http.Client{Transport: modelsTransport{}}
	t.Cleanup(func() { http.DefaultClient = client })
	return down
}

// A provider's list exists only at its vendor: the terminal asks for it at
// start and fills a model picker opened before it came, keeping the filter
// and the model on its cursor.
func TestTUIFetchesAProvidersModelsIntoOpenPickers(t *testing.T) {
	for _, view := range []string{"routing", "routing with catalog sync", "routing with catalog sync last", "provider", "classifier", "agent"} {
		t.Run(view, func(t *testing.T) {
			h := home(t)
			down := fakeProvider(t, h)
			write(t, down, "")
			m := model{w: 120, h: 40, syncing: strings.Contains(view, "sync")}
			init := m.Init()
			m, want := openModelPicker(t, m, view)
			m = typeIn(m, "old")
			selected, _ := m.pk.choice()
			if selected == "" {
				t.Fatalf("no model on the cursor before the list came\n%s", m.View())
			}
			if err := os.Remove(down); err != nil {
				t.Fatal(err)
			}
			provider.ForgetAccounts() // the minute FetchNew waits after a failure
			m, _ = runModelsCmd(m, init, strings.HasSuffix(view, "last"))
			if got, _ := m.pk.choice(); got != selected || m.pk.input.Value() != "old" || m.mode != modePick {
				t.Fatalf("the list arriving changed the open picker: choice %q, filter %q, mode %v", got, m.pk.input.Value(), m.mode)
			}
			m.pk.input.SetValue("gpt-6-luna")
			m.pk.refilter()
			if got, _ := m.pk.choice(); got != want || len(m.pk.match) == 0 {
				t.Fatalf("the picker hasn't the provider's listed model: got %q, want %q\n%s", got, want, m.View())
			}
		})
	}
}

// A list that couldn't be had at start (no network yet) is asked for again
// while the terminal stays open, not only after a restart.
func TestTUIAsksAgainForAMissingList(t *testing.T) {
	h := home(t)
	down := fakeProvider(t, h)
	write(t, down, "")
	old := modelsRetry
	modelsRetry = 0
	t.Cleanup(func() { modelsRetry = old })

	m, _ := openModelPicker(t, model{w: 120, h: 40}, "routing")
	m, retry := runModelsCmd(m, m.Init(), false)
	if retry == nil {
		t.Fatal("the provider's list failed and nothing asks for it again")
	}
	if err := os.Remove(down); err != nil {
		t.Fatal(err)
	}
	provider.ForgetAccounts() // the minute FetchNew waits after a failure
	m, again := runModelsCmd(m, retry, false)
	m.pk.input.SetValue("gpt-6-luna")
	m.pk.refilter()
	if got, _ := m.pk.choice(); got != "sub/gpt-6-luna" {
		t.Fatalf("asked again, still no gpt-6-luna: %q\n%s", got, m.View())
	}
	if again != nil {
		t.Fatal("asks again with every list there")
	}
}

// openModelPicker opens one of the terminal's four pickers of models, and
// says what the provider's gpt-6-luna is called in it.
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
		return m, "sub/gpt-6-luna"
	default:
		m.page = pageGroups
		m.openMemberPicker(pickMsg{newGroup: "Test"})
	}
	return m, "sub/gpt-6-luna"
}

// runModelsCmd runs what Init or a retry returned and hands its messages to
// the model, as the program would, held until the picker is open to stand
// for a vendor answering late; reverse delivers a batch's last first. It
// returns the command the models' message left, the retry, if any.
func runModelsCmd(m model, cmd tea.Cmd, reverse bool) (model, tea.Cmd) {
	if cmd == nil {
		return m, nil
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		var left tea.Cmd
		for i := range batch {
			j := i
			if reverse {
				j = len(batch) - 1 - i
			}
			var c tea.Cmd
			if m, c = runModelsCmd(m, batch[j], reverse); c != nil {
				left = c
			}
		}
		return m, left
	}
	next, left := m.Update(msg)
	return next.(model), left
}

type modelsTransport struct{}

func (modelsTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Hostname() == "127.0.0.1" {
		return http.DefaultTransport.RoundTrip(r) // the test's own vendor
	}
	if r.URL.String() != "https://models.dev/api.json" {
		return nil, fmt.Errorf("unexpected request to %s", r.URL.Host)
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"openai":{"id":"openai","models":{}}}`)), Request: r}, nil
}
