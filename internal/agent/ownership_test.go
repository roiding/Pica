package agent

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/filelock"
	"gopkg.in/yaml.v3"
)

func ownershipProbe(t *testing.T, dir, endpoint string) *Agent {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	path := filepath.Join(home, "probe.json")
	os.WriteFile(path, []byte(`{"provider":{"magpie":{"baseUrl":"`+endpoint+`/v1","apiKey":"magpie"}}}`), 0o600)
	was := ownershipDir
	ownershipDir = func() string { return dir }
	t.Cleanup(func() { ownershipDir = was })
	return &Agent{
		ID: "probe", Name: "Probe", Path: path,
		Fields: []Field{{Key: "model", Get: func() string { return "magpie/relay/model" }}},
	}
}

func sandboxOwnership(t *testing.T) string {
	t.Helper()
	if d := appdir.Config(); d != "" {
		_ = os.MkdirAll(d, 0o755)
		return d
	}
	return t.TempDir()
}

func saveTestOwnership(t *testing.T, a *Agent, entry agentOwnership) {
	t.Helper()
	m, err := ownershipLoad()
	if err != nil {
		t.Fatal(err)
	}
	m[a.ID] = entry
	if err := ownershipSave(m); err != nil {
		t.Fatal(err)
	}
}

// Magpie owns a client already wired to its endpoint. Pica only tells the
// user to switch by hand and writes nothing.
func TestConnectRefusesMagpieOwnedAgent(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	const magpie = "http://127.0.0.1:4410"
	a := ownershipProbe(t, sandboxOwnership(t), magpie)
	before, _ := os.ReadFile(a.Path)
	_, err := a.ConnectHow()
	if err == nil {
		t.Fatal("Connect took over a Magpie-owned agent")
	}
	var foreign *ForeignOwnedError
	if !errors.As(err, &foreign) {
		t.Fatalf("want ForeignOwnedError, got %T: %v", err, err)
	}
	if !strings.Contains(strings.ToLower(err.Error()), "pica") {
		t.Fatalf("error doesn't direct the user to Pica: %v", err)
	}
	after, _ := os.ReadFile(a.Path)
	if string(after) != string(before) {
		t.Fatalf("refused Connect wrote the config:\n%s\n%s", before, after)
	}
}

// The same loopback port written another way is this instance, not a
// second gateway.
func TestOwnershipAcceptsItsOwnLoopbackEndpoint(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, sandboxOwnership(t), "http://localhost:4425")
	if owner := foreignOwner(a); owner != nil {
		t.Fatalf("own loopback endpoint read as another's: %v", owner)
	}
}

func TestOwnershipAcceptsItsOwnBiliEndpoint(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, sandboxOwnership(t), "http://127.0.0.1:8787/bili/http://127.0.0.1:4425")
	if owner := foreignOwner(a); owner != nil {
		t.Fatalf("own gateway behind bili read as foreign: %v", owner)
	}
}

func TestOwnershipAcceptsItsOwnCodexEndpoint(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, sandboxOwnership(t), "http://127.0.0.1:4425")
	if err := os.WriteFile(a.Path, []byte(`{"provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/backend-api/codex","apiKey":"magpie"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if owner := foreignOwner(a); owner != nil {
		t.Fatalf("own Codex endpoint read as foreign: %v", owner)
	}
}

func TestOwnershipRejectsAnotherCodexEndpoint(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://foreign-gateway:4410")
	if err := os.WriteFile(a.Path, []byte(`{"provider":{"magpie":{"baseUrl":"http://foreign-gateway:3425/backend-api/codex","apiKey":"magpie"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if owner := foreignOwner(a); owner == nil {
		t.Fatal("another gateway's Codex endpoint was treated as this Pica")
	}
}

func TestForeignEndpointDoesNotExposeCredentials(t *testing.T) {
	a := ownershipProbe(t, t.TempDir(), "http://u:p@foreign.example:3425")
	owner := foreignOwner(a)
	if owner == nil {
		t.Fatal("foreign gateway was not detected")
	}
	if owner.Endpoint != "http://foreign.example:3425" {
		t.Fatalf("foreign endpoint exposed credentials or path: %q", owner.Endpoint)
	}
}

func TestForeignOwnerSeesClaudeEnvMagpieEndpoint(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	home := syncHome(t)
	ownership := filepath.Join(home, ".config", "pica")
	os.MkdirAll(ownership, 0o755)
	was := ownershipDir
	ownershipDir = func() string { return ownership }
	t.Cleanup(func() { ownershipDir = was })
	dir := filepath.Join(home, ".claude")
	os.MkdirAll(dir, 0o755)
	path := filepath.Join(dir, "settings.json")
	config := `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:4410"}}`
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := Find("claude")
	if err != nil {
		t.Fatal(err)
	}
	if owner := foreignOwner(a); owner == nil || owner.Endpoint != "http://127.0.0.1:4410" {
		t.Fatalf("Claude Code's env Magpie endpoint was not detected: %+v", owner)
	}
	if _, err := a.ConnectHow(); !foreignOwned(err) {
		t.Fatalf("ConnectHow error = %v, want foreign-owner refusal", err)
	}
	if got := readFile(path); got != config {
		t.Fatalf("refused Connect wrote Claude Code's config:\n%s", got)
	}
	own := `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:4425"}}`
	if err := os.WriteFile(path, []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	if owner := foreignOwner(a); owner != nil {
		t.Fatalf("Pica's own endpoint in Claude Code's env was read as foreign: %+v", owner)
	}
}

func TestForeignOwnerSeesGeminiEnvMagpieEndpoint(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	home := syncHome(t)
	ownership := filepath.Join(home, ".config", "pica")
	os.MkdirAll(ownership, 0o755)
	was := ownershipDir
	ownershipDir = func() string { return ownership }
	t.Cleanup(func() { ownershipDir = was })
	dir := filepath.Join(home, ".gemini")
	os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"security":{"auth":{"selectedType":"gemini-api-key"}},"model":{"name":"magpie/relay/glm-4.6"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	envPath := filepath.Join(dir, ".env")
	env := "GOOGLE_GEMINI_BASE_URL=http://127.0.0.1:4410\nGEMINI_API_KEY=magpie-gemini\n"
	if err := os.WriteFile(envPath, []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := Find("gemini")
	if err != nil {
		t.Fatal(err)
	}
	if owner := foreignOwner(a); owner == nil || owner.Endpoint != "http://127.0.0.1:4410" {
		t.Fatalf("Gemini CLI's .env Magpie endpoint was not detected: %+v", owner)
	}
	if _, err := a.ConnectHow(); !foreignOwned(err) {
		t.Fatalf("ConnectHow error = %v, want foreign-owner refusal", err)
	}
	if got := readFile(envPath); got != env {
		t.Fatalf("refused Connect wrote Gemini CLI's .env:\n%s", got)
	}
	own := "GOOGLE_GEMINI_BASE_URL=http://127.0.0.1:4425\nGEMINI_API_KEY=magpie-gemini\n"
	if err := os.WriteFile(envPath, []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	if owner := foreignOwner(a); owner != nil {
		t.Fatalf("Pica's own endpoint in Gemini CLI's .env was read as foreign: %+v", owner)
	}
}

func TestPicaConnectRefusesOldMagpieEndpoint(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	home := syncHome(t)
	ownership := filepath.Join(home, ".config", "pica")
	os.MkdirAll(ownership, 0o755)
	was := ownershipDir
	ownershipDir = func() string { return ownership }
	t.Cleanup(func() { ownershipDir = was })
	a, err := Find("pi")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(a.Path)
	os.MkdirAll(dir, 0o755)
	old := `{"providers":{"magpie":{"baseUrl":"http://127.0.0.1:3425/v1","apiKey":"magpie","models":[]}}}`
	models := filepath.Join(dir, "models.json")
	if err := os.WriteFile(models, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.Path, []byte(`{"defaultProvider":"custom","defaultModel":"own-model"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	before := readFile(models)
	if err := a.Connect(); !foreignOwned(err) {
		t.Fatalf("Connect error = %v, want foreign-owner refusal", err)
	}
	if got := readFile(models); got != before {
		t.Fatalf("refused Connect changed the old Magpie models: %s", got)
	}
	if owner := foreignOwner(a); owner == nil {
		t.Fatal("old Magpie endpoint from the pre-Pica snapshot was treated as Pica-owned")
	}
}

func TestDisconnectRestoredForeignEndpointIsNotPicaOwned(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	home, _ := codexHome(t, "", "model = \"gpt-own\"\n")
	ownership := filepath.Join(home, ".config", "pica")
	os.MkdirAll(ownership, 0o755)
	was := ownershipDir
	ownershipDir = func() string { return ownership }
	t.Cleanup(func() { ownershipDir = was })
	a, err := Find("codex")
	if err != nil {
		t.Fatal(err)
	}
	foreign := "model = \"old-magpie\"\nmodel_provider = \"magpie\"\n\n[model_providers.magpie]\nbase_url = \"http://127.0.0.1:3425/v1\"\nname = \"magpie\"\n"
	pica := "model = \"magpie/relay/glm-4.6\"\nmodel_provider = \"magpie\"\n\n[model_providers.magpie]\nbase_url = \"http://127.0.0.1:4425/v1\"\nname = \"magpie\"\n"
	if err := os.WriteFile(a.Path, []byte(pica), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := ownershipLoad()
	if err != nil {
		t.Fatal(err)
	}
	m[a.ID] = agentOwnership{
		Owner: "pica",
		Path:  ownershipAgentPath(a),
		Files: map[string][]byte{a.Path: []byte(foreign)},
		Wired: map[string][]byte{a.Path: []byte(pica)},
	}
	if err := ownershipSave(m); err != nil {
		t.Fatal(err)
	}
	if err := a.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if got := readFile(a.Path); !strings.Contains(got, "http://127.0.0.1:3425/v1") {
		t.Fatalf("Disconnect did not restore the foreign endpoint:\n%s", got)
	}
	if owner := foreignOwner(a); owner == nil {
		t.Fatal("foreign endpoint restored by Disconnect was treated as Pica-owned")
	}
}

func TestApplyReapplyAndDisconnectRefuseForeignAgent(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:3425")
	setCalls := 0
	a.Fields = []Field{{
		Key: "model",
		Get: func() string { return "magpie/relay/model" },
		Set: func(string) error { setCalls++; return nil },
	}}
	before, err := os.ReadFile(a.Path)
	if err != nil {
		t.Fatal(err)
	}
	operations := []struct {
		name string
		run  func() error
	}{
		{name: "Apply", run: func() error { return a.Apply("model", "relay/model") }},
		{name: "Reapply", run: a.Reapply},
		{name: "Disconnect", run: a.Disconnect},
	}
	for _, operation := range operations {
		t.Run(operation.name, func(t *testing.T) {
			err := operation.run()
			if operation.name == "Disconnect" {
				if err != nil {
					t.Fatalf("Disconnect error = %v, want a safe no-op", err)
				}
			} else if !foreignOwned(err) {
				t.Fatalf("%s error = %v, want foreign-owner refusal", operation.name, err)
			}
			if setCalls != 0 {
				t.Fatalf("%s wrote the agent field %d times", operation.name, setCalls)
			}
			if after := readFile(a.Path); after != string(before) {
				t.Fatalf("%s changed foreign config:\n%s\nwant\n%s", operation.name, after, before)
			}
		})
	}
}

func TestReapplyRefusesForeignRetargetingAfterPicaConnect(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	snapshot, err := a.configSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.markOwned(snapshot); err != nil {
		t.Fatal(err)
	}
	before := readFile(a.Path)
	foreign := strings.ReplaceAll(before, "127.0.0.1:4425", "foreign-gateway.example")
	if err := os.WriteFile(a.Path, []byte(foreign), 0o600); err != nil {
		t.Fatal(err)
	}
	setCalls := 0
	a.Fields = []Field{{Key: "model", Get: func() string { return "magpie/relay/model" }, Set: func(string) error { setCalls++; return nil }}}
	if err := a.Reapply(); !foreignOwned(err) {
		t.Fatalf("Reapply error = %v, want foreign-owner refusal", err)
	}
	if setCalls != 0 || readFile(a.Path) != foreign {
		t.Fatal("Reapply overwrote the foreign gateway endpoint")
	}
}

// A provider named magpie written by hand is still another gateway's when
// it points at one: Pica must neither take it over nor disconnect it, and
// leaves its config bytes alone.
func TestHandWrittenMagpieProviderAtForeignEndpointIsRefused(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	const foreign = "http://127.0.0.1:4410/v1"
	operations := []struct {
		name string
		run  func(*Agent) error
	}{
		{name: "Connect", run: func(a *Agent) error { return a.Connect() }},
		{name: "Disconnect", run: func(a *Agent) error { return a.Disconnect() }},
	}
	for _, operation := range operations {
		t.Run(operation.name, func(t *testing.T) {
			a := ownershipProbe(t, t.TempDir(), foreign)
			a.ID = "handwired-" + strings.ToLower(operation.name)
			a.Spelled = prefixed
			if !a.handWired() {
				t.Fatal("precondition: config is not a hand-written magpie provider")
			}
			before := readFile(a.Path)
			if err := operation.run(a); !foreignOwned(err) {
				t.Fatalf("%s error = %v, want foreign-owner refusal", operation.name, err)
			}
			if got := readFile(a.Path); got != before {
				t.Fatalf("%s changed foreign config:\n%s\nwant\n%s", operation.name, got, before)
			}
		})
	}
}

// A host a WSL distro reaches Windows at is only this gateway on its own
// port: another gateway on the same host is still foreign.
func TestWSLKnownHostAtAnotherPortIsForeign(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	config := `model = "magpie/relay/m1"
model_provider = "magpie"

[model_providers.magpie]
name = "magpie"
base_url = "http://172.20.0.1:4410/v1"
`
	home, _ := codexHome(t, "", config)
	ownership := t.TempDir()
	wasOwnership := ownershipDir
	ownershipDir = func() string { return ownership }
	t.Cleanup(func() { ownershipDir = wasOwnership })
	d := fakeDistro(home, false)
	a := wslCodex(d)
	wsl.Lock()
	seen := wsl.seen
	wsl.seen = map[string]*distro{d.Name: &d}
	wsl.Unlock()
	t.Cleanup(func() {
		wsl.Lock()
		wsl.seen = seen
		wsl.Unlock()
	})
	owner := foreignOwner(a)
	if owner == nil {
		t.Fatal("another gateway on a known WSL host was treated as this Pica")
	}
	if owner.Endpoint != "http://172.20.0.1:4410" {
		t.Fatalf("foreign endpoint = %q, want http://172.20.0.1:4410", owner.Endpoint)
	}
}

// A Pica ownership record does not excuse a config the user retargeted to
// another gateway, even after its model stopped reading as wired.
func TestDisconnectRefusesPicaOwnedConfigRetargetedToForeignWhenUnwired(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	path := a.Path
	original := `{"model":"own-model","provider":{"magpie":{"baseUrl":"http://127.0.0.1:3425/v1","apiKey":"magpie"}}}`
	wired := `{"model":"magpie/relay/model","provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1","apiKey":"magpie"}}}`
	foreign := `{"model":"own-model","provider":{"magpie":{"baseUrl":"http://127.0.0.1:4410/v1","apiKey":"magpie"}}}`
	if err := os.WriteFile(path, []byte(foreign), 0o600); err != nil {
		t.Fatal(err)
	}
	a.Fields = []Field{{Key: "model", Get: func() string { return "own-model" }}}
	saveTestOwnership(t, a, agentOwnership{
		Owner:          "pica",
		Path:           ownershipAgentPath(a),
		Files:          map[string][]byte{path: []byte(original)},
		Wired:          map[string][]byte{path: []byte(wired)},
		EndpointBefore: "http://127.0.0.1:3425",
		EndpointWired:  "http://127.0.0.1:4425",
		Ready:          true,
	})
	if a.Wired() {
		t.Fatal("precondition: model still reads as wired")
	}
	if err := a.Disconnect(); !foreignOwned(err) {
		t.Fatalf("Disconnect error = %v, want foreign-owner refusal", err)
	}
	if got := readFile(path); got != foreign {
		t.Fatalf("refused Disconnect changed config:\n%s\nwant\n%s", got, foreign)
	}
}

// Codex's own URL path does not prove that a Pica-owned client still points
// at this gateway: a current URL outside the saved wiring and not proven by
// a probe must stay foreign on Reapply.
func TestReapplyDoesNotTreatPicaOwnedCodexForeignURLAsLocalGateway(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	wired := `model = "magpie/relay/m1"
model_provider = "magpie"

[model_providers.magpie]
name = "magpie"
base_url = "http://127.0.0.1:4425/v1"
experimental_bearer_token = "magpie"
`
	foreign := `model = "magpie/relay/m1"
model_provider = "magpie"
openai_base_url = "https://foreign-gateway.example/backend-api/codex"

[model_providers.magpie]
name = "magpie"
base_url = "https://foreign-gateway.example/v1"
experimental_bearer_token = "magpie"
`
	home, _ := codexHome(t, "", wired)
	ownership := filepath.Join(home, ".config", "pica")
	if err := os.MkdirAll(ownership, 0o755); err != nil {
		t.Fatal(err)
	}
	was := ownershipDir
	ownershipDir = func() string { return ownership }
	t.Cleanup(func() { ownershipDir = was })
	a, err := Find("codex")
	if err != nil {
		t.Fatal(err)
	}
	original := `model = "gpt-5.5"
`
	saveTestOwnership(t, a, agentOwnership{
		Owner:          "pica",
		Path:           ownershipAgentPath(a),
		Files:          map[string][]byte{a.Path: []byte(original)},
		Wired:          map[string][]byte{a.Path: []byte(wired)},
		EndpointBefore: "http://127.0.0.1:3425",
		EndpointWired:  "http://127.0.0.1:4425",
		Ready:          true,
	})
	if err := os.WriteFile(a.Path, []byte(foreign), 0o600); err != nil {
		t.Fatal(err)
	}
	fakeMagpieAt(t, nil)
	if err := a.Reapply(); !foreignOwned(err) {
		t.Fatalf("Reapply error = %v, want foreign-owner refusal", err)
	}
	if got := readFile(a.Path); got != foreign {
		t.Fatalf("Reapply changed foreign Codex config:\n%s\nwant\n%s", got, foreign)
	}
}

// Pica's ownership record does not make a client retargeted to another
// gateway Pica's to sync: a remote endpoint or another loopback port stays
// untouched even when the model is the user's own.
func TestSyncCatalogLeavesRetargetedPicaOwnedConfigAlone(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	for _, c := range []struct{ name, endpoint string }{
		{name: "remote", endpoint: "https://foreign.example/v1"},
		{name: "another loopback", endpoint: "http://127.0.0.1:9999/v1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			syncHome(t)
			ownership := t.TempDir()
			wasOwnership := ownershipDir
			ownershipDir = func() string { return ownership }
			t.Cleanup(func() { ownershipDir = wasOwnership })
			path := filepath.Join(t.TempDir(), "probe.json")
			original := `{"model":"own-model","provider":{"magpie":{"baseUrl":"http://127.0.0.1:3425/v1","apiKey":"magpie"}}}`
			wired := `{"model":"magpie/relay/model","provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1","apiKey":"magpie"}}}`
			retargeted := `{"model":"own-model","provider":{"magpie":{"baseUrl":"` + c.endpoint + `","apiKey":"magpie"}}}`
			writeFile(t, path, retargeted)
			syncCalls := 0
			a := &Agent{
				ID:     "retargeted-" + strings.ReplaceAll(c.name, " ", "-"),
				Name:   "Retargeted",
				Path:   path,
				Fields: []Field{{Key: "model", Get: func() string { return "own-model" }}},
				Sync: func() error {
					syncCalls++
					return os.WriteFile(path, []byte(wired), 0o600)
				},
			}
			saveTestOwnership(t, a, agentOwnership{
				Owner:          "pica",
				Path:           ownershipAgentPath(a),
				Files:          map[string][]byte{path: []byte(original)},
				Wired:          map[string][]byte{path: []byte(wired)},
				EndpointBefore: "http://127.0.0.1:3425",
				EndpointWired:  "http://127.0.0.1:4425",
				Ready:          true,
			})
			if a.Wired() {
				t.Fatal("precondition: model still reads as wired")
			}
			previous := syncAgents
			syncAgents = func() []*Agent { return []*Agent{a} }
			t.Cleanup(func() { syncAgents = previous })
			SyncCatalog()
			if syncCalls != 0 {
				t.Fatalf("retargeted Pica-owned config synced %d times", syncCalls)
			}
			if got := readFile(path); got != retargeted {
				t.Fatalf("SyncCatalog changed retargeted config:\n%s\nwant\n%s", got, retargeted)
			}
		})
	}
}

// Hermes's model.provider names which provider a model picks; the user's
// own model.base_url beside model.provider = magpie is not another
// Magpie gateway.
func TestHermesUserModelBaseURLIsNotForeign(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	home := syncHome(t)
	ownership := t.TempDir()
	was := ownershipDir
	ownershipDir = func() string { return ownership }
	t.Cleanup(func() { ownershipDir = was })
	a := hermes(home)
	config := `model:
  default: kimi-k3
  provider: magpie
  base_url: https://openrouter.ai/api/v1
providers:
  mine:
    base_url: https://api.moonshot.ai/v1
    api_key: sk-mine
`
	writeFile(t, a.Path, config)
	if owner := foreignOwner(a); owner != nil {
		t.Fatalf("Hermes's own model.base_url was read as another gateway: %+v", owner)
	}
	if got := readFile(a.Path); got != config {
		t.Fatalf("reading Hermes's config changed it:\n%s\nwant\n%s", got, config)
	}
}

func TestSetAgainRefusesForeignAgent(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:3425")
	setCalls := 0
	a.Fields = []Field{{
		Key: "model",
		Get: func() string { return "magpie/relay/model" },
		Set: func(string) error { setCalls++; return nil },
	}}
	moved, err := setAgain([]*Agent{a})
	foreign := false
	for _, item := range err {
		foreign = foreign || foreignOwned(item)
	}
	if !foreign || len(moved) != 0 || setCalls != 0 {
		t.Fatalf("setAgain = %v, %v, writes=%d; want foreign-owner refusal without writes", moved, err, setCalls)
	}
}

func TestApplyRefusesForeignNativeAgent(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:3425")
	applyCalls := 0
	a.Native = &NativeConnection{Apply: func(string, string) error { applyCalls++; return nil }}
	if err := a.Apply("model", "relay/model"); !foreignOwned(err) {
		t.Fatalf("Apply error = %v, want foreign-owner refusal", err)
	}
	if applyCalls != 0 {
		t.Fatalf("native Apply ran %d times", applyCalls)
	}
}

func TestOwnershipAcceptsPicaPortMoveBehindBili(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4424")
	if err := a.markOwned(map[string][]byte{a.Path: []byte(`{"provider":{"magpie":{"baseUrl":"http://127.0.0.1:4424/v1","apiKey":"magpie"}}}`)}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.Path, []byte(`{"provider":{"magpie":{"baseUrl":"http://127.0.0.1:18787/bili/http://127.0.0.1:4424/v1","apiKey":"magpie"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if owner := foreignOwner(a); owner != nil {
		t.Fatalf("Pica gateway behind its existing Bili lane read as foreign: %v", owner)
	}
}

func TestConnectTemporarilyOwnsHandWiredMagpieConfig(t *testing.T) {
	a := ownershipProbe(t, t.TempDir(), "https://their.example")
	a.Spelled = func(value string) bool { return strings.HasPrefix(value, "magpie/") }
	before, err := a.configSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	finish, err := a.beginOwnership(before)
	if err != nil {
		t.Fatal(err)
	}
	if owner := foreignOwner(a); owner != nil {
		t.Fatalf("Connect's intermediate endpoint was mistaken for a foreign gateway: %v", owner)
	}
	if err := finish(false); err != nil {
		t.Fatal(err)
	}
	m, err := ownershipLoad()
	if err != nil {
		t.Fatal(err)
	}
	if entry := m[a.ID]; entry.Owner != "" {
		t.Fatalf("temporary ownership record remained after refused connect: %+v", entry)
	}
}

func TestBackgroundWritesRefuseForeignAgent(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, sandboxOwnership(t), "http://127.0.0.1:3425")
	before := readFile(a.Path)
	syncCalls := 0
	a.Sync = func() error {
		syncCalls++
		return nil
	}
	if err := a.syncOwned(); err == nil {
		t.Fatal("catalog sync took over a foreign-owned agent")
	}
	if _, err := setAgain([]*Agent{a}); err == nil {
		t.Fatal("rewire took over a foreign-owned agent")
	}
	if got := readFile(a.Path); got != before {
		t.Fatalf("background writes changed foreign config:\n%s\nwant\n%s", got, before)
	}
	if syncCalls != 0 {
		t.Fatalf("foreign catalog sync ran %d times", syncCalls)
	}
}

// A user's own ANTHROPIC_BASE_URL -- a relay, a vendor's own endpoint, or
// this machine's custom one -- is not a Magpie gateway, so connecting the
// client is not a takeover (#AliasSaysItTookMagpieOut,
// AgentModelDefaultKeepsTheEndpointBefore).
func TestForeignOwnerAcceptsTheUsersOwnClaudeEndpoint(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	home := syncHome(t)
	ownership := filepath.Join(home, ".config", "pica")
	os.MkdirAll(ownership, 0o755)
	was := ownershipDir
	ownershipDir = func() string { return ownership }
	t.Cleanup(func() { ownershipDir = was })
	dir := filepath.Join(home, ".claude")
	os.MkdirAll(dir, 0o755)
	path := filepath.Join(dir, "settings.json")
	for _, c := range []struct{ name, settings, endpoint string }{
		{"relay", `{"model":"opus","env":{"ANTHROPIC_BASE_URL":"https://relay.example.com","ANTHROPIC_AUTH_TOKEN":"sk-mine"}}`, "https://relay.example.com"},
		{"deepseek", `{"model":"deepseek-chat","env":{"ANTHROPIC_BASE_URL":"https://deepseek.invalid/anthropic","ANTHROPIC_AUTH_TOKEN":"sk-own"}}`, "https://deepseek.invalid/anthropic"},
		{"official", `{"env":{"ANTHROPIC_BASE_URL":"https://api.anthropic.com","ANTHROPIC_API_KEY":"sk-ant-mine"}}`, "https://api.anthropic.com"},
		{"custom here", `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:8080/v1","ANTHROPIC_AUTH_TOKEN":"sk-mine"}}`, "http://127.0.0.1:8080/v1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(c.settings), 0o600); err != nil {
				t.Fatal(err)
			}
			a, err := Find("claude")
			if err != nil {
				t.Fatal(err)
			}
			if owner := foreignOwner(a); owner != nil {
				t.Fatalf("the user's own endpoint %s was read as another gateway: %+v", c.endpoint, owner)
			}
			if got := readFile(path); got != c.settings {
				t.Fatalf("reading the config wrote it:\n%s", got)
			}
		})
	}
}

// The same variable naming Magpie's own gateway is still another's: its
// default address, or any address beside a key Magpie gives.
func TestForeignOwnerSeesMagpieBesideAUserRelay(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	home := syncHome(t)
	ownership := filepath.Join(home, ".config", "pica")
	os.MkdirAll(ownership, 0o755)
	was := ownershipDir
	ownershipDir = func() string { return ownership }
	t.Cleanup(func() { ownershipDir = was })
	dir := filepath.Join(home, ".claude")
	os.MkdirAll(dir, 0o755)
	path := filepath.Join(dir, "settings.json")
	for _, c := range []struct{ name, endpoint, token string }{
		{"default address", "http://127.0.0.1:4410", "sk-mine"},
		{"magpie key", "http://127.0.0.1:9000", "magpie-claude"},
		{"gateway token", "https://gw.example", "magpie"},
	} {
		t.Run(c.name, func(t *testing.T) {
			settings := `{"env":{"ANTHROPIC_BASE_URL":"` + c.endpoint + `","ANTHROPIC_AUTH_TOKEN":"` + c.token + `"}}`
			if err := os.WriteFile(path, []byte(settings), 0o600); err != nil {
				t.Fatal(err)
			}
			a, err := Find("claude")
			if err != nil {
				t.Fatal(err)
			}
			if owner := foreignOwner(a); owner == nil {
				t.Fatalf("Magpie's %s was not detected", c.endpoint)
			}
		})
	}
}

// The same .env naming a user's own Gemini-compatible endpoint is the
// user's: only Magpie's default address, or a key Magpie gives, is one.
func TestForeignOwnerAcceptsTheUsersOwnGeminiEndpoint(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	home := syncHome(t)
	ownership := filepath.Join(home, ".config", "pica")
	os.MkdirAll(ownership, 0o755)
	was := ownershipDir
	ownershipDir = func() string { return ownership }
	t.Cleanup(func() { ownershipDir = was })
	dir := filepath.Join(home, ".gemini")
	os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"security":{"auth":{"selectedType":"gemini-api-key"}},"model":{"name":"gemini-3-pro"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	envPath := filepath.Join(dir, ".env")
	env := "GOOGLE_GEMINI_BASE_URL=https://gemini-relay.example/v1\nGEMINI_API_KEY=user-own-key\n"
	if err := os.WriteFile(envPath, []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := Find("gemini")
	if err != nil {
		t.Fatal(err)
	}
	if owner := foreignOwner(a); owner != nil {
		t.Fatalf("the user's own Gemini endpoint was read as another gateway: %+v", owner)
	}
	if got := readFile(envPath); got != env {
		t.Fatalf("reading the config wrote it:\n%s", got)
	}
}

// Pica's own Craft Agents address is this gateway's, with or without the
// local key in its path; another Magpie's stays foreign.
func TestOwnershipAcceptsItsOwnCraftEndpoint(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	for _, endpoint := range []string{
		"http://127.0.0.1:4425/agent/craft-agents/v1",
		"http://localhost:4425/agent/craft-agents/v1",
	} {
		if !ownsGatewayEndpoint(endpoint) {
			t.Errorf("own Craft address %s read as foreign", endpoint)
		}
	}
	if ownsGatewayEndpoint("http://127.0.0.1:4410/agent/craft-agents/v1") {
		t.Error("another gateway's Craft address read as this Pica's")
	}
	openbot := "http://127.0.0.1:4425/agent/openbot/v1"
	if !ownsGatewayEndpoint(openbot) {
		t.Error("this gateway's OpenBot address read as foreign")
	}
	if craftAtGateway(openbot) {
		t.Error("another agent's path read as Craft's")
	}
}

// Craft Agents names its connection by its slug, not by a provider key, so
// a config on another Magpie is still found: its address beside the slug.
func TestForeignOwnerSeesAnotherMagpiesCraft(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	home, path := craftHome(t)
	was := ownershipDir
	ownershipDir = func() string { return t.TempDir() }
	t.Cleanup(func() { ownershipDir = was })
	craft := `{"workspaces":[{"id":"ws1","name":"Mine","rootPath":"/Users/me/craft","createdAt":1}],
  "llmConnections":[{"slug":"magpie","name":"magpie","providerType":"pi_compat","authType":"none",
    "baseUrl":"http://127.0.0.1:4410/agent/craft-agents/v1","defaultModel":"deepseek/pro",
    "models":[{"id":"deepseek/pro"}],"createdAt":1}],
  "defaultLlmConnection":"magpie"}`
	writeFile(t, path, craft)
	a := craftAgents(home)
	if owner := foreignOwner(a); owner == nil {
		t.Fatal("another Magpie's Craft Agents connection was treated as this Pica's")
	}
}

// Pica records its own before/after config instead of treating Magpie's
// shared provider name or stash as proof of ownership.
func TestOwnershipSeparatesMagpieAndPica(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:3425")
	before, err := a.configSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if owner := foreignOwner(a); owner == nil {
		t.Fatal("Magpie endpoint on a client not owned by Pica read as Pica's")
	}
	if err := os.WriteFile(a.Path, []byte(`{"provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1","apiKey":"magpie"},"other":{"baseUrl":"https://relay.example/v1"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.markOwned(before); err != nil {
		t.Fatal(err)
	}
	if owner := foreignOwner(a); owner != nil {
		t.Fatalf("Pica-owned client still read as foreign: %v", owner)
	}
	if err := os.WriteFile(a.Path, []byte(`{"provider":{"magpie":{"baseUrl":"http://127.0.0.1:8442/v1","apiKey":"magpie"},"other":{"baseUrl":"https://relay.example/v1"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if owner := foreignOwner(a); owner == nil {
		t.Fatal("Pica ownership record allowed retargeting to another gateway")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(a.Path), ".config", "pica", ownershipFile)); err == nil {
		t.Fatal("Pica ownership leaked into the agent's home")
	}
}

func TestOwnershipRecordIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not expose POSIX file permission bits")
	}
	dir := filepath.Join(t.TempDir(), "pica")
	was := ownershipDir
	ownershipDir = func() string { return dir }
	t.Cleanup(func() { ownershipDir = was })
	clientConfig := filepath.Join(t.TempDir(), "agent.json")
	if err := ownershipSave(map[string]agentOwnership{
		"probe": {Owner: "pica", Path: clientConfig, Files: map[string][]byte{clientConfig: []byte(`{"apiKey":"secret"}`)}},
	}); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{dir: 0o700, ownershipPath(): 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s mode = %04o, want %04o", path, got, want)
		}
	}
}

// An ownership record written by an older build at 0644 holds client
// snapshots with keys in them. The next save must leave it 0600, not keep
// the mode the temp-and-rename write found.
func TestOwnershipRecordTightensExistingMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not expose POSIX file permission bits")
	}
	dir := filepath.Join(t.TempDir(), "pica")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	was := ownershipDir
	ownershipDir = func() string { return dir }
	t.Cleanup(func() { ownershipDir = was })
	if err := os.WriteFile(ownershipPath(), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(ownershipPath(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ownershipSave(map[string]agentOwnership{"probe": {Owner: "pica"}}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(ownershipPath())
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("existing ownership record mode = %04o, want 0600", got)
	}
}

func TestOwnershipLoadRefusesUnreadableRecord(t *testing.T) {
	dir := t.TempDir()
	was := ownershipDir
	ownershipDir = func() string { return dir }
	t.Cleanup(func() { ownershipDir = was })
	if err := os.Mkdir(ownershipPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := ownershipLoad(); err == nil {
		t.Fatal("an ownership record that can't be read was taken as empty")
	}
}

func TestOwnershipChangesWaitForAnotherProcess(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pica")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	wasDir, wasWait := ownershipDir, ownershipLockWait
	ownershipDir = func() string { return dir }
	ownershipLockWait = 20 * time.Millisecond
	t.Cleanup(func() {
		ownershipDir, ownershipLockWait = wasDir, wasWait
	})
	unlock, held := filelock.Lock(ownershipPath()+".lock", 0)
	if !held {
		t.Fatal("couldn't take the ownership lock for the test")
	}
	defer unlock()
	a := ownershipProbe(t, dir, "http://127.0.0.1:4425")
	before, err := a.configSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	err = a.markOwned(before)
	if err == nil {
		t.Fatal("markOwned wrote without the cross-process ownership lock")
	}
	if _, statErr := os.Stat(ownershipPath()); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("failed markOwned left an ownership record: %v", statErr)
	}
}

func TestOwnershipOperationLockScopesByAgent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pica")
	a := ownershipProbe(t, dir, "http://127.0.0.1:4425")
	b := &Agent{ID: "other", Name: "Other", Path: filepath.Join(t.TempDir(), "other.json")}
	wasWait := ownershipLockWait
	ownershipLockWait = 0
	t.Cleanup(func() { ownershipLockWait = wasWait })
	first, err := ownershipOperationLock(a)
	if err != nil {
		t.Fatal(err)
	}
	second, err := ownershipOperationLock(b)
	if err != nil {
		first()
		t.Fatalf("different agents shared an operation lock: %v", err)
	}
	second()
	first()
	if unlock, err := ownershipOperationLock(a); err != nil {
		t.Fatalf("same agent did not reacquire after release: %v", err)
	} else {
		unlock()
	}

	path := ownershipOperationLockFile(dir, a.ID)
	external, held := filelock.Lock(path, 0)
	if !held {
		t.Fatal("couldn't take the agent operation lock for the test")
	}
	defer external()
	if _, err := ownershipOperationLock(a); err == nil || !strings.Contains(err.Error(), "another Pica held it") {
		t.Fatalf("operation lock ignored another holder: %v", err)
	}
}

func ownershipOperationLockFile(dir, lockID string) string {
	dirSum := sha256.Sum256([]byte(filepath.Clean(dir)))
	agentSum := sha256.Sum256([]byte(lockID))
	lockDir := filepath.Join(appdir.Cache(), "agent-locks", hex.EncodeToString(dirSum[:8]))
	return filepath.Join(lockDir, "agent-"+hex.EncodeToString(agentSum[:8])+".lock")
}

func TestOwnershipOperationLockSharesExplicitLockID(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pica")
	a := ownershipProbe(t, dir, "http://127.0.0.1:4425")
	a.ID = "hermes"
	a.LockID = "hermes:" + filepath.Join(t.TempDir(), "root")
	b := &Agent{ID: "hermes#coder", Name: "Hermes profile", LockID: a.LockID, Path: filepath.Join(t.TempDir(), "config.yaml")}
	other := &Agent{ID: "other", Name: "Other", LockID: a.LockID + "-other", Path: filepath.Join(t.TempDir(), "other.yaml")}
	wasWait := ownershipLockWait
	ownershipLockWait = 0
	t.Cleanup(func() { ownershipLockWait = wasWait })

	path := ownershipOperationLockFile(dir, a.LockID)
	external, held := filelock.Lock(path, 0)
	if !held {
		t.Fatal("couldn't take the shared operation lock for the test")
	}
	for _, agent := range []*Agent{a, b} {
		if _, err := ownershipOperationLock(agent); err == nil || !strings.Contains(err.Error(), "another Pica held it") {
			t.Fatalf("%s ignored the shared operation lock: %v", agent.ID, err)
		}
	}
	unlock, err := ownershipOperationLock(other)
	if err != nil {
		external()
		t.Fatalf("a different LockID was blocked by the shared lock: %v", err)
	}
	unlock()
	external()

	wasDir := ownershipDir
	ownershipDir = func() string { return "" }
	t.Cleanup(func() { ownershipDir = wasDir })
	noRecordPath := ownershipOperationLockFile("", a.LockID)
	external, held = filelock.Lock(noRecordPath, 0)
	if !held {
		t.Fatal("couldn't take the no-record operation lock for the test")
	}
	defer external()
	if _, err := ownershipOperationLock(a); err == nil || !strings.Contains(err.Error(), "another Pica held it") {
		t.Fatalf("explicit LockID skipped the file lock without an ownership record: %v", err)
	}
}

func TestDisconnectFastPathRunsRestoreWithoutUnwire(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	a.ID = "fast-path"
	a.Fields = []Field{{
		Key: "model", Label: "model",
		Get: func() string { return "own-model" },
		Set: func(string) error {
			t.Fatal("fast-path Disconnect set a field")
			return nil
		},
	}}
	restores, unwires := 0, 0
	a.Restore = func() error { restores++; return nil }
	a.Unwire = func() error { unwires++; return nil }
	before := readFile(a.Path)
	if err := a.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if restores != 1 || unwires != 0 {
		t.Fatalf("fast-path Disconnect restores=%d unwires=%d, want 1/0", restores, unwires)
	}
	if got := readFile(a.Path); got != before {
		t.Fatalf("fast-path Disconnect changed the config:\n%s\nwant\n%s", got, before)
	}
}

func TestDisconnectRestoresConnectValueWhenNoLongerWired(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	a.ID = "connect-history"
	model := ""
	a.Fields = []Field{{
		Key: "model", Label: "model",
		Get: func() string { return model },
		Set: func(value string) error { model = value; return nil },
	}}
	stash(map[string]string{a.ID + ".connect.was": `{"model":"own-model"}`})
	if !a.setUp() || a.Wired() {
		t.Fatalf("precondition: setUp=%v wired=%v", a.setUp(), a.Wired())
	}
	if err := a.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if model != "own-model" {
		t.Fatalf("Disconnect restored model %q, want own-model", model)
	}
	if got := stashShared()[a.ID+".connect.was"]; got != "" {
		t.Fatalf("Disconnect kept connect.was %q", got)
	}
	if a.setUp() {
		t.Fatal("Disconnect left the agent set up")
	}
}

func TestDisconnectAdapterRestoreIsNotRewrittenByGenericMerge(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	a.ID = "adapter"
	a.Path = filepath.Join(t.TempDir(), "config.toml")
	before := []byte("models = [\"own\"]\n")
	wired := []byte("models = [\"own\", \"magpie/relay/m1\"]\n")
	adapterNow := []byte("models = [\"own\", \"user-added\"]\n")
	if err := os.WriteFile(a.Path, wired, 0o600); err != nil {
		t.Fatal(err)
	}
	a.Joined = func() bool { return true }
	a.Fields = nil
	a.Unwire = func() error { return os.WriteFile(a.Path, adapterNow, 0o600) }
	a.DisconnectRestores = func() []string { return []string{a.Path} }
	saveTestOwnership(t, a, agentOwnership{
		Owner: "pica",
		Path:  ownershipAgentPath(a),
		Files: map[string][]byte{a.Path: before},
		Wired: map[string][]byte{a.Path: wired},
	})
	if err := a.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if got := readFile(a.Path); got != string(adapterNow) {
		t.Fatalf("generic restore rewrote the adapter's result:\n%s\nwant\n%s", got, adapterNow)
	}
}

func TestDisconnectRestoresOwnershipRequiresEveryChangedPath(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	path := a.Path
	second := filepath.Join(filepath.Dir(path), "models.json")
	saveTestOwnership(t, a, agentOwnership{
		Owner: "pica",
		Path:  ownershipAgentPath(a),
		Files: map[string][]byte{path: []byte("first=old\n"), second: []byte("second=old\n")},
		Wired: map[string][]byte{path: []byte("first=pica\n"), second: []byte("second=pica\n")},
	})
	a.DisconnectRestores = func() []string { return []string{path} }
	if ok, err := a.disconnectRestoresOwnership(); err != nil || ok {
		t.Fatalf("partial adapter coverage accepted: ok=%v err=%v", ok, err)
	}
	a.DisconnectRestores = func() []string { return []string{path, second} }
	if ok, err := a.disconnectRestoresOwnership(); err != nil || !ok {
		t.Fatalf("full adapter coverage refused: ok=%v err=%v", ok, err)
	}
}

func TestHandWiredApplyToOwnModelSkipsForeignGuard(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://foreign-gateway:4410/v1")
	a.ID = "handwired-apply"
	a.Spelled = prefixed
	a.Fields = []Field{{
		Key: "model", Label: "model",
		Get: func() string { return "magpie/relay/model" },
		Set: func(string) error { return nil },
	}}
	if !a.handWired() {
		t.Fatal("precondition: config is not a hand-written provider")
	}
	if err := a.Apply("model", "own-model"); err != nil {
		t.Fatalf("Apply of the user's own model was refused: %v", err)
	}
	if err := a.Apply("model", magpieID); !foreignOwned(err) {
		t.Fatalf("Apply of a magpie model error = %v, want foreign-owner refusal", err)
	}
}

func TestHandWiredOwnPickRefusesPendingDisconnect(t *testing.T) {
	for _, ownField := range []bool{false, true} {
		t.Run(fmt.Sprintf("own-field-%v", ownField), func(t *testing.T) {
			t.Setenv("PICA_ADDR", "127.0.0.1:4425")
			probe := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
			probe.Spelled = prefixed
			setCalls := 0
			probe.Fields = []Field{{
				Key: "model", Label: "model", Own: ownField,
				Get: func() string { return "own-model" },
				Set: func(string) error { setCalls++; return nil },
			}}
			before := []byte(readFile(probe.Path))
			saveTestOwnership(t, probe, agentOwnership{
				Owner:            "pica",
				Path:             ownershipAgentPath(probe),
				Files:            map[string][]byte{probe.Path: before},
				Wired:            map[string][]byte{probe.Path: before},
				Disconnecting:    true,
				DisconnectBefore: map[string][]byte{probe.Path: before},
			})
			if !probe.handWired() {
				t.Fatal("precondition: no longer set up after Disconnect's completed field phase")
			}
			if err := probe.Apply("model", "own-model"); err == nil || !strings.Contains(err.Error(), "unfinished disconnect") {
				t.Fatalf("own pick during pending Disconnect: %v", err)
			}
			if setCalls != 0 {
				t.Fatalf("own pick wrote %d field(s) during pending Disconnect", setCalls)
			}
			entry, err := ownershipEntry(probe)
			if err != nil || !entry.Disconnecting || !bytes.Equal(entry.DisconnectBefore[probe.Path], before) {
				t.Fatalf("own pick changed the recovery point: entry=%+v err=%v", entry, err)
			}
		})
	}
}

func TestHandWiredOwnPickRefusesUnreadableOwnership(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	dir := t.TempDir()
	probe := ownershipProbe(t, dir, "http://127.0.0.1:4410")
	probe.Spelled = prefixed
	setCalls := 0
	probe.Fields = []Field{{
		Key: "model", Label: "model",
		Get: func() string { return "own-model" },
		Set: func(string) error { setCalls++; return nil },
	}}
	config := readFile(probe.Path)
	if err := os.WriteFile(filepath.Join(dir, ownershipFile), []byte(`{"probe":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := probe.Apply("model", "own-model"); err == nil || !strings.Contains(err.Error(), "ownership") {
		t.Fatalf("own pick with unreadable ownership = %v, want fail-closed error", err)
	}
	if setCalls != 0 || readFile(probe.Path) != config {
		t.Fatalf("own pick changed a client with unreadable ownership: setCalls=%d config=%q", setCalls, readFile(probe.Path))
	}
}

func TestHandWiredResetRefusesForeignGateway(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	probe := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4410")
	probe.Spelled = prefixed
	setCalls := 0
	probe.Fields = []Field{{
		Key: "model", Label: "model",
		Get: func() string { return magpieID + "/relay/model" },
		Set: func(string) error { setCalls++; return nil },
	}}
	if err := probe.Apply("model", ""); !foreignOwned(err) {
		t.Fatalf("reset of a hand-wired foreign model = %v, want foreign-owner refusal", err)
	}
	if setCalls != 0 {
		t.Fatalf("reset wrote the field %d time(s) before refusal", setCalls)
	}
}

// Two agents record their ownership in one file. Each change must read the
// other's record again after taking the lock; a change made from a copy
// read before the lock loses one of them.
func TestOwnershipConcurrentAgentsKeepBothRecords(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pica")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	was := ownershipDir
	ownershipDir = func() string { return dir }
	t.Cleanup(func() { ownershipDir = was })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	agents := make([]*Agent, 2)
	for i := range agents {
		path := filepath.Join(home, fmt.Sprintf("agent-%d.json", i))
		if err := os.WriteFile(path, []byte(`{"provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1","apiKey":"magpie"}}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		agents[i] = &Agent{ID: fmt.Sprintf("agent-%d", i), Name: fmt.Sprintf("Agent %d", i), Path: path}
	}
	var wg sync.WaitGroup
	errs := make(chan error, len(agents))
	for _, a := range agents {
		wg.Add(1)
		go func(a *Agent) {
			defer wg.Done()
			before, err := a.configSnapshot()
			if err == nil {
				err = a.markOwned(before)
			}
			errs <- err
		}(a)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	m, err := ownershipLoad()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range agents {
		if m[a.ID].Owner != "pica" {
			t.Fatalf("%s lost from concurrent ownership records: %+v", a.ID, m)
		}
	}
}

func TestOwnershipSaveRefusesToOverwriteBadRecord(t *testing.T) {
	dir := t.TempDir()
	was := ownershipDir
	ownershipDir = func() string { return dir }
	t.Cleanup(func() { ownershipDir = was })
	bad := []byte(`{"probe":`)
	if err := os.WriteFile(ownershipPath(), bad, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ownershipSave(map[string]agentOwnership{"probe": {Owner: "pica"}}); err == nil {
		t.Fatal("a bad ownership record was written over")
	}
	got, err := os.ReadFile(ownershipPath())
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(bad) {
		t.Fatalf("bad ownership record changed:\n%s\nwant\n%s", got, bad)
	}
}

func TestOwnershipWriteFailureIsReturned(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a read-only folder is not enforced by the Windows test user")
	}
	dir := filepath.Join(t.TempDir(), "pica")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	was := ownershipDir
	ownershipDir = func() string { return dir }
	t.Cleanup(func() {
		ownershipDir = was
		_ = os.Chmod(dir, 0o700)
	})
	clientConfig := filepath.Join(t.TempDir(), "agent.json")
	a := &Agent{ID: "probe", Name: "Probe", Path: clientConfig, Fields: []Field{{Key: "model", Get: func() string { return "magpie/relay/model" }}}}
	if err := os.WriteFile(clientConfig, []byte(`{"provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1","apiKey":"magpie"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	before, err := a.configSnapshot()
	if err == nil {
		err = a.markOwned(before)
	}
	if err == nil {
		t.Fatal("markOwned ignored a write failure")
	}
}

// A bad record is not an empty one. Connect has to refuse before its field
// writer changes the client's file.
func TestConnectRefusesUnreadableOwnershipRecord(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	dir := filepath.Join(t.TempDir(), "pica")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	bad := []byte(`{"probe":`)
	if err := os.WriteFile(filepath.Join(dir, ownershipFile), bad, 0o600); err != nil {
		t.Fatal(err)
	}
	a := ownershipProbe(t, dir, "http://127.0.0.1:4425")
	setCalls := 0
	a.Fields = []Field{{Key: "model", Get: func() string { return "magpie/relay/model" }, Set: func(string) error { setCalls++; return nil }}}
	before := readFile(a.Path)
	if _, err := a.ConnectHow(); err == nil {
		t.Fatal("Connect continued with an unreadable ownership record")
	}
	if setCalls != 0 || readFile(a.Path) != before {
		t.Fatal("Connect wrote the agent's config before refusing the bad ownership record")
	}
	got, err := os.ReadFile(filepath.Join(dir, ownershipFile))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(bad) {
		t.Fatalf("the bad ownership record was overwritten:\n%s\nwant\n%s", got, bad)
	}
}

func TestMarkReadyRefusesUnreadableOwnershipRecord(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pica")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	bad := []byte(`{"probe":`)
	if err := os.WriteFile(filepath.Join(dir, ownershipFile), bad, 0o600); err != nil {
		t.Fatal(err)
	}
	a := ownershipProbe(t, dir, "http://127.0.0.1:4425")
	if err := a.MarkReady(); err == nil {
		t.Fatal("MarkReady took an unreadable ownership record as empty")
	}
	got, err := os.ReadFile(filepath.Join(dir, ownershipFile))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(bad) {
		t.Fatalf("MarkReady overwrote the bad ownership record:\n%s\nwant\n%s", got, bad)
	}
}

// Disconnect must return an unreadable record's error and leave the client
// config alone, not treat the record as if Pica owned nothing.
func TestDisconnectRefusesUnreadableOwnershipRecord(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	dir := filepath.Join(t.TempDir(), "pica")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	bad := []byte(`{"probe":`)
	if err := os.WriteFile(filepath.Join(dir, ownershipFile), bad, 0o600); err != nil {
		t.Fatal(err)
	}
	a := ownershipProbe(t, dir, "http://127.0.0.1:4425")
	before := readFile(a.Path)
	if err := a.Disconnect(); err == nil {
		t.Fatal("Disconnect continued with an unreadable ownership record")
	}
	if readFile(a.Path) != before {
		t.Fatal("Disconnect changed the agent's config before refusing the bad ownership record")
	}
}

func TestOwnershipRecordDoesNotFollowAgentPathChanges(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	before, err := a.configSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.markOwned(before); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "other.json")
	if err := os.WriteFile(other, []byte(`{"provider":{"magpie":{"baseUrl":"https://foreign.example/v1","apiKey":"magpie"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	retargeted := *a
	retargeted.Path = other
	if owner := foreignOwner(&retargeted); owner == nil {
		t.Fatal("ownership recorded for another config path was reused")
	}
}

// A provider object names itself in OpenCode's shape, with its endpoint in
// options: the walker must carry that identity down to the endpoint, or an
// OpenCode on another gateway is silently taken over.
func TestOwnershipFindsNestedProviderObjects(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	for _, c := range []struct {
		name, config string
		foreign      bool
	}{
		{
			name:    "providers map",
			config:  `{"providers":{"magpie":{"baseUrl":"http://127.0.0.1:4410/v1"}}}`,
			foreign: true,
		},
		{
			name:    "provider object with options",
			config:  `{"provider":{"id":"magpie","options":{"baseURL":"http://127.0.0.1:4410/v1"}}}`,
			foreign: true,
		},
		{
			name:    "provider string with baseUrl",
			config:  `{"provider":"magpie","baseUrl":"https://foreign.example/v1"}`,
			foreign: true,
		},
		{
			name:    "provider object on Pica",
			config:  `{"provider":{"id":"magpie","options":{"baseURL":"http://127.0.0.1:4425/v1"}}}`,
			foreign: false,
		},
		{
			name:    "unrelated provider container",
			config:  `{"providers":{"someone":{"id":"relay","options":{"baseURL":"https://relay.example/v1"}}}}`,
			foreign: false,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
			if err := os.WriteFile(a.Path, []byte(c.config), 0o600); err != nil {
				t.Fatal(err)
			}
			owner := foreignOwner(a)
			if c.foreign && owner == nil {
				t.Fatalf("another gateway in %s was not found", c.config)
			}
			if !c.foreign && owner != nil {
				t.Fatalf("the user's own endpoint was read as foreign: %+v", owner)
			}
		})
	}
}

// A settings.json the client created after Pica connected is not in the
// ownership record's before snapshot. If it appears in the Disconnect
// snapshot, restore must not treat it as a file Pica made: it may be the
// user's or another writer's, so leave its bytes where they are.
func TestDisconnectRestoreLeavesAFileOwnershipDoesNotKnow(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	path := a.Path
	settings := filepath.Join(filepath.Dir(path), "settings.json")
	original := []byte(`{"model":"old-model"}`)
	now := []byte(`{"theme":"dark","user":"kept"}`)
	if err := a.markOwned(map[string][]byte{
		path: original,
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, now, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.restoreBeforePicaFrom(map[string][]byte{settings: now}); err != nil {
		t.Fatalf("restore refused an unknown snapshot file: %v", err)
	}
	if got, err := os.ReadFile(settings); err != nil || !bytes.Equal(got, now) {
		t.Fatalf("restore changed an unknown file: %q %v, want %q", got, err, now)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, original) {
		t.Fatalf("restore of the known file: %q %v, want %q", got, err, original)
	}
}

// Disconnect takes the snapshot before the adapter runs. If the adapter
// removes the config and a later snapshot is empty, the first snapshot must
// still be there: it is the only copy of what Disconnect began with.
func TestBeginOwnershipDisconnectKeepsFirstSnapshot(t *testing.T) {
	original := []byte(`{"model":"old-model"}`)
	wired := []byte(`{"model":"magpie/relay/m1"}`)
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	path := a.Path
	if err := os.WriteFile(path, wired, 0o600); err != nil {
		t.Fatal(err)
	}
	saveTestOwnership(t, a, agentOwnership{
		Owner: "pica",
		Path:  ownershipAgentPath(a),
		Files: map[string][]byte{path: original},
		Wired: map[string][]byte{path: wired},
	})

	first, err := a.beginOwnershipDisconnect(map[string][]byte{path: wired})
	if err != nil {
		t.Fatal(err)
	}
	if got := first[path]; !bytes.Equal(got, wired) {
		t.Fatalf("first Disconnect snapshot is %q, want %q", got, wired)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	second, err := a.beginOwnershipDisconnect(map[string][]byte{})
	if err != nil {
		t.Fatal(err)
	}
	if got := second[path]; !bytes.Equal(got, first[path]) {
		t.Fatalf("second Disconnect snapshot lost the first: %q, want %q", got, first[path])
	}
	m, err := ownershipLoad()
	if err != nil {
		t.Fatal(err)
	}
	persisted := m[a.ID]
	if !persisted.Disconnecting {
		t.Fatal("the first Disconnect did not mark the ownership record as disconnecting")
	}
	if got := persisted.DisconnectBefore[path]; !bytes.Equal(got, first[path]) {
		t.Fatalf("first snapshot was not persisted: disconnectBefore %q, want %q", got, first[path])
	}
	first[path][0] = '['
	m, err = ownershipLoad()
	if err != nil {
		t.Fatal(err)
	}
	if got := m[a.ID].DisconnectBefore[path]; !bytes.Equal(got, persisted.DisconnectBefore[path]) {
		t.Fatalf("a caller's edit changed the persisted first snapshot: %q", got)
	}
}

func TestDisconnectRetryCompletesAfterRestoringForeignEndpoint(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	path := a.Path
	before := []byte(`{"model":"old-model","provider":{"magpie":{"baseUrl":"http://127.0.0.1:4410/v1","apiKey":"magpie"}}}`)
	wired := []byte(`{"model":"magpie/relay/m1","provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1","apiKey":"magpie"}}}`)
	if err := os.WriteFile(path, wired, 0o600); err != nil {
		t.Fatal(err)
	}
	setCalls := 0
	unwireCalls := 0
	a.Fields = []Field{{
		Key:   "model",
		Label: "Model",
		Get:   func() string { return magpieID },
		Set: func(value string) error {
			if value == "" {
				setCalls++
				if setCalls == 1 {
					return errors.New("injected field failure")
				}
			}
			return nil
		},
	}}
	a.Unwire = func() error {
		unwireCalls++
		return os.WriteFile(path, before, 0o600)
	}
	saveTestOwnership(t, a, agentOwnership{
		Owner:          "pica",
		PreviousOwner:  "foreign",
		Path:           ownershipAgentPath(a),
		Files:          map[string][]byte{path: before},
		Wired:          map[string][]byte{path: wired},
		EndpointBefore: "http://127.0.0.1:4410",
		EndpointWired:  "http://127.0.0.1:4425",
	})

	if err := a.Disconnect(); err == nil {
		t.Fatal("first Disconnect succeeded despite the injected field failure")
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, before) {
		t.Fatalf("first Disconnect did not restore the foreign endpoint before failing: %q %v", got, err)
	}
	if _, err := a.ConnectHow(); err == nil || !strings.Contains(err.Error(), "unfinished disconnect") {
		t.Fatalf("Connect error = %v, want pending-Disconnect refusal", err)
	}
	m, err := ownershipLoad()
	if err != nil {
		t.Fatal(err)
	}
	if !m[a.ID].Disconnecting || !bytes.Equal(m[a.ID].DisconnectBefore[path], wired) {
		t.Fatal("Connect discarded the pending Disconnect recovery point")
	}
	if err := a.Disconnect(); err != nil {
		t.Fatalf("retry Disconnect: %v", err)
	}
	if unwireCalls != 1 {
		t.Fatalf("retry reran Unwire %d times, want once", unwireCalls)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Contains(got, []byte("127.0.0.1:4410")) {
		t.Fatalf("retry did not preserve the original foreign endpoint: %s %v", got, err)
	}
	m, err = ownershipLoad()
	if err != nil {
		t.Fatal(err)
	}
	if m[a.ID].Disconnecting || m[a.ID].Owner != "foreign" {
		t.Fatalf("retry left an incomplete ownership record: %+v", m[a.ID])
	}
}

func TestDisconnectRetryKeepsOwnershipAfterUnwireRemovesSymlink(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.json")
	target := filepath.Join(dir, "agent-target.json")
	before := []byte(`{"model":"old-model","provider":{"magpie":{"baseUrl":"http://127.0.0.1:4410/v1"}}}`)
	wired := []byte(`{"model":"magpie/relay/m1","provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1"}}}`)
	if err := os.WriteFile(target, wired, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	a.Path = path
	setCalls := 0
	unwireCalls := 0
	a.Fields = []Field{{
		Key:   "model",
		Label: "Model",
		Get:   func() string { return magpieID },
		Set: func(value string) error {
			if value == "" {
				setCalls++
				if setCalls == 1 {
					return errors.New("injected field failure")
				}
			}
			return nil
		},
	}}
	a.Unwire = func() error {
		unwireCalls++
		return os.Remove(path)
	}
	saveTestOwnership(t, a, agentOwnership{
		Owner:          "pica",
		PreviousOwner:  "foreign",
		Path:           ownershipAgentPath(a),
		Files:          map[string][]byte{path: before},
		Wired:          map[string][]byte{path: wired},
		EndpointBefore: "http://127.0.0.1:4410",
		EndpointWired:  "http://127.0.0.1:4425",
	})

	if err := a.Disconnect(); err == nil {
		t.Fatal("first Disconnect succeeded despite the injected field failure")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("Unwire left the symlink: %v", err)
	}
	snapshot, pending, unwired, err := a.pendingOwnershipDisconnect()
	if err != nil {
		t.Fatal(err)
	}
	if !pending || !unwired || !bytes.Equal(snapshot[path], wired) {
		t.Fatalf("pending recovery after Unwire: pending=%v unwired=%v snapshot=%q", pending, unwired, snapshot[path])
	}
	if err := a.Disconnect(); err != nil {
		t.Fatalf("retry Disconnect: %v", err)
	}
	if unwireCalls != 1 {
		t.Fatalf("retry reran Unwire %d times, want once", unwireCalls)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(got, []byte("127.0.0.1:4410")) {
		t.Fatalf("retry lost the original endpoint after removing the symlink: %s %v", got, err)
	}
	m, err := ownershipLoad()
	if err != nil {
		t.Fatal(err)
	}
	if m[a.ID].Disconnecting || m[a.ID].Owner != "foreign" {
		t.Fatalf("retry left an incomplete ownership record: %+v", m[a.ID])
	}
}

// The adapter may delete the config. Changes the user made after Pica's
// wiring are still in the pre-Disconnect snapshot and must be put back with
// the original model, not discarded with the file.
func TestDisconnectDeletedFileKeepsTheUsersJSONFields(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	original := []byte(`{
  "defaultProvider": "custom",
  "defaultModel": "old-model",
  "provider": {"magpie": {"baseUrl": "http://127.0.0.1:3425/v1", "apiKey": "magpie"}},
  "theme": "dark"
}`)
	wired := []byte(`{
  "defaultProvider": "magpie",
  "defaultModel": "magpie/relay/m1",
  "provider": {"magpie": {"baseUrl": "http://127.0.0.1:4425/v1", "apiKey": "magpie"}},
  "theme": "dark"
}`)
	previous := []byte(`{
  "defaultProvider": "magpie",
  "defaultModel": "magpie/relay/m1",
  "provider": {"magpie": {"baseUrl": "http://127.0.0.1:4425/v1", "apiKey": "magpie"}},
  "theme": "dark",
  "userTheme": "blue"
}`)
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	path := a.Path
	if err := os.WriteFile(path, wired, 0o600); err != nil {
		t.Fatal(err)
	}
	saveTestOwnership(t, a, agentOwnership{
		Owner: "pica",
		Path:  ownershipAgentPath(a),
		Files: map[string][]byte{path: original},
		Wired: map[string][]byte{path: wired},
	})
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := a.restoreBeforePicaFrom(map[string][]byte{path: previous}); err != nil {
		t.Fatal(err)
	}
	var got struct {
		DefaultModel string `json:"defaultModel"`
		UserTheme    string `json:"userTheme"`
		Provider     map[string]struct {
			BaseURL string `json:"baseUrl"`
		} `json:"provider"`
	}
	if err := json.Unmarshal([]byte(readFile(path)), &got); err != nil {
		t.Fatal(err)
	}
	if got.DefaultModel != "old-model" || got.UserTheme != "blue" {
		t.Fatalf("restored model/theme = %q/%q, want old-model/blue: %s", got.DefaultModel, got.UserTheme, readFile(path))
	}
	if got.Provider["magpie"].BaseURL != "http://127.0.0.1:3425/v1" {
		t.Fatalf("Pica's endpoint was restored instead of the original: %s", readFile(path))
	}
}

// A file absent before Pica was Pica's only while it still holds exactly the
// wiring Pica wrote. An empty object or a user edit is not that wiring, and
// restore must refuse rather than remove or rewrite it.
func TestRestoreRefusesToRemoveAChangedPicaMadeFile(t *testing.T) {
	wired := []byte(`{"provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1"}}}`)
	for _, c := range []struct {
		name    string
		now     []byte
		refused bool
	}{
		{name: "empty object", now: []byte(`{}`), refused: true},
		{name: "user edit", now: []byte(`{"provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1"}},"user":true}`), refused: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("PICA_ADDR", "127.0.0.1:4425")
			a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
			path := filepath.Join(filepath.Dir(a.Path), "settings.json")
			if err := os.WriteFile(path, c.now, 0o600); err != nil {
				t.Fatal(err)
			}
			saveTestOwnership(t, a, agentOwnership{
				Owner:  "pica",
				Path:   ownershipAgentPath(a),
				Files:  map[string][]byte{a.Path: []byte(`{}`)},
				Wired:  map[string][]byte{path: wired},
				Absent: map[string]bool{path: true},
			})
			err := a.restoreBeforePicaFrom(nil)
			if c.refused != (err != nil) {
				t.Fatalf("restore error = %v, want refused %v", err, c.refused)
			}
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, c.now) {
				t.Fatalf("restore changed the file: %q %v, want %q", got, err, c.now)
			}
		})
	}
}

func TestRestoreRecoversUserEditToPicaCreatedFileDeletedByDisconnect(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	path := filepath.Join(filepath.Dir(a.Path), "settings.json")
	wired := []byte(`{"provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1"}}}`)
	userEdit := []byte(`{"provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1"}},"user":true}`)
	if err := os.WriteFile(path, userEdit, 0o600); err != nil {
		t.Fatal(err)
	}
	saveTestOwnership(t, a, agentOwnership{
		Owner:  "pica",
		Path:   ownershipAgentPath(a),
		Files:  map[string][]byte{a.Path: []byte(`{}`)},
		Absent: map[string]bool{path: true},
		Wired:  map[string][]byte{path: wired},
	})
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	err := a.restoreBeforePicaFrom(map[string][]byte{path: userEdit})
	if err == nil || !strings.Contains(err.Error(), "pre-disconnect file was restored") {
		t.Fatalf("restore error = %v, want restored user-edit conflict", err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, userEdit) {
		t.Fatalf("restore lost the user's pre-disconnect edit: %q %v", got, err)
	}
}

func TestRestoreKeepsUneditedPicaCreatedFileDeletedByDisconnect(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	path := filepath.Join(filepath.Dir(a.Path), "settings.json")
	wired := []byte(`{"provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1"}}}`)
	if err := os.WriteFile(path, wired, 0o600); err != nil {
		t.Fatal(err)
	}
	saveTestOwnership(t, a, agentOwnership{
		Owner:  "pica",
		Path:   ownershipAgentPath(a),
		Files:  map[string][]byte{a.Path: []byte(`{}`)},
		Absent: map[string]bool{path: true},
		Wired:  map[string][]byte{path: wired},
	})
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := a.restoreBeforePicaFrom(map[string][]byte{path: wired}); err != nil {
		t.Fatalf("restore of an unedited Pica-created file: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("restore recreated an unedited Pica-created file: %v", err)
	}
}

func TestRestoreDistinguishesEmptyFilesFromMissingFiles(t *testing.T) {
	for _, c := range []struct {
		ext   string
		wired []byte
		want  []byte
	}{
		{ext: ".toml", wired: []byte("model = \"magpie/relay/m1\"\n"), want: []byte{}},
		{ext: ".yaml", wired: []byte("model: magpie/relay/m1\n"), want: []byte{}},
		{ext: ".json", wired: []byte(`{"model":"magpie/relay/m1"}`)},
	} {
		t.Run(c.ext, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config"+c.ext)
			if err := os.WriteFile(path, c.wired, 0o600); err != nil {
				t.Fatal(err)
			}
			a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
			a.Path = path
			saveTestOwnership(t, a, agentOwnership{
				Owner: "pica",
				Path:  ownershipAgentPath(a),
				Files: map[string][]byte{path: []byte{}},
				Wired: map[string][]byte{path: c.wired},
			})
			err := a.restoreBeforePica()
			if c.want == nil {
				if err == nil {
					t.Fatal("restore treated an empty JSON file as a missing one")
				}
			} else if err != nil {
				t.Fatalf("restore refused an existing empty file: %v", err)
			}
			got, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatalf("restore removed an existing empty file: %v", readErr)
			}
			if c.want == nil {
				if !bytes.Equal(got, c.wired) {
					t.Fatalf("refused restore changed the file: %q", got)
				}
			} else if !bytes.Equal(got, c.want) {
				t.Fatalf("restore did not return the file to its original empty contents: %q", got)
			}
		})
	}
}

func TestNormalizeOwnershipMigratesLegacyNilFiles(t *testing.T) {
	entry := normalizeOwnership(agentOwnership{
		Files: map[string][]byte{
			"/absent.json":  nil,
			"/present.json": []byte(`{"present":true}`),
		},
		Wired: map[string][]byte{
			"/wired-absent.json":  nil,
			"/wired-present.json": []byte(`{"wired":true}`),
		},
	})
	if !entry.Absent["/absent.json"] || !entry.WiredAbsent["/wired-absent.json"] {
		t.Fatalf("legacy nils were not migrated: absent %v, wiredAbsent %v", entry.Absent, entry.WiredAbsent)
	}
	if _, ok := entry.Files["/absent.json"]; ok {
		t.Fatal("the legacy Files nil remained after migration")
	}
	if _, ok := entry.Wired["/wired-absent.json"]; ok {
		t.Fatal("the legacy Wired nil remained after migration")
	}
	if !bytes.Equal(entry.Files["/present.json"], []byte(`{"present":true}`)) {
		t.Fatal("migration changed a present Files value")
	}
	if !bytes.Equal(entry.Wired["/wired-present.json"], []byte(`{"wired":true}`)) {
		t.Fatal("migration changed a present Wired value")
	}
}

func TestOwnershipMigratesLegacyResolvedPath(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	dir := t.TempDir()
	target := filepath.Join(dir, "config-target.yaml")
	link := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(target, []byte("model: magpie/relay/m1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(link)
	if err != nil {
		t.Fatal(err)
	}
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	a.Path = link
	saveTestOwnership(t, a, agentOwnership{
		Owner: "pica",
		Path:  resolved,
		Files: map[string][]byte{link: []byte("model: own\n")},
		Wired: map[string][]byte{link: []byte("model: magpie/relay/m1\n")},
	})
	entry, err := ownershipEntry(a)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Path != ownershipAgentPath(a) {
		t.Fatalf("legacy path was not migrated: %q, want %q", entry.Path, ownershipAgentPath(a))
	}
	m, err := ownershipLoad()
	if err != nil {
		t.Fatal(err)
	}
	if m[a.ID].Path != ownershipAgentPath(a) {
		t.Fatalf("saved path = %q, want %q", m[a.ID].Path, ownershipAgentPath(a))
	}
	if m[a.ID].Target != filepath.Clean(resolved) {
		t.Fatalf("saved target = %q, want %q", m[a.ID].Target, filepath.Clean(resolved))
	}
	otherTarget := filepath.Join(dir, "other-target.yaml")
	otherContents := []byte("model: user-target\n")
	if err := os.WriteFile(otherTarget, otherContents, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(otherTarget, link); err != nil {
		t.Fatal(err)
	}
	if err := a.restoreBeforePica(); err != nil {
		t.Fatalf("restore after symlink retarget: %v", err)
	}
	if got, err := os.ReadFile(otherTarget); err != nil || !bytes.Equal(got, otherContents) {
		t.Fatalf("restore changed the symlink's new target: %q %v", got, err)
	}
}

func TestOwnershipRefusesABrokenLegacyPath(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	dir := t.TempDir()
	target := filepath.Join(dir, "gone.yaml")
	link := filepath.Join(dir, "config.yaml")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	a.Path = link
	saveTestOwnership(t, a, agentOwnership{
		Owner: "pica",
		Path:  target,
		Files: map[string][]byte{link: []byte("model: own\n")},
		Wired: map[string][]byte{link: []byte("model: magpie/relay/m1\n")},
	})
	if _, err := ownershipEntry(a); err == nil || !strings.Contains(err.Error(), "verify ownership record path") {
		t.Fatalf("a broken legacy path was silently ignored: %v", err)
	}
	if _, _, _, err := a.pendingOwnershipDisconnect(); err == nil || !strings.Contains(err.Error(), "verify ownership record path") {
		t.Fatalf("pending Disconnect ignored a broken legacy path: %v", err)
	}
}

func TestPendingDisconnectRefusesSync(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	path := a.Path
	wired := []byte(`{"model":"magpie/relay/m1","provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1"}}}`)
	if err := os.WriteFile(path, wired, 0o600); err != nil {
		t.Fatal(err)
	}
	saveTestOwnership(t, a, agentOwnership{
		Owner:            "pica",
		Path:             ownershipAgentPath(a),
		Files:            map[string][]byte{path: []byte(`{"model":"old-model"}`)},
		Wired:            map[string][]byte{path: wired},
		Disconnecting:    true,
		DisconnectBefore: map[string][]byte{path: wired},
	})
	syncCalls := 0
	a.Sync = func() error {
		syncCalls++
		return nil
	}
	if err := a.syncAsOwner(); err == nil || !strings.Contains(err.Error(), "unfinished disconnect") {
		t.Fatalf("sync during a pending Disconnect: %v", err)
	}
	if syncCalls != 0 {
		t.Fatalf("pending Disconnect allowed %d sync write(s)", syncCalls)
	}
	if err := a.refreshOwned(map[string][]byte{path: wired}, map[string][]byte{path: wired}); err != nil {
		t.Fatal(err)
	}
	m, err := ownershipLoad()
	if err != nil {
		t.Fatal(err)
	}
	if !m[a.ID].Disconnecting || !bytes.Equal(m[a.ID].DisconnectBefore[path], wired) {
		t.Fatalf("refresh changed a pending Disconnect record: %+v", m[a.ID])
	}
}

func TestApplyFailureRefreshesWhatPicaActuallyWrote(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	a.ID = "partial-apply"
	before := []byte(`{"model":"old-model","theme":"light"}`)
	wired := []byte(`{"model":"magpie/relay/one","theme":"light"}`)
	userEdit := []byte(`{"model":"magpie/relay/one","theme":"dark"}`)
	if err := os.WriteFile(a.Path, userEdit, 0o600); err != nil {
		t.Fatal(err)
	}
	a.Fields = []Field{{
		Key: "model", Label: "model",
		Get: func() string {
			value, _ := edit.GetJSON(a.Path, "model")
			return value
		},
		Set: func(value string) error {
			if err := edit.SetJSON(a.Path, edit.KV{Path: "model", Value: value}); err != nil {
				return err
			}
			return errors.New("injected failure after writing the model")
		},
	}}
	saveTestOwnership(t, a, agentOwnership{
		Owner: "pica", Path: ownershipAgentPath(a),
		Files: map[string][]byte{a.Path: before},
		Wired: map[string][]byte{a.Path: wired},
	})
	if err := a.Apply("model", "magpie/relay/two"); err == nil || !strings.Contains(err.Error(), "injected failure") {
		t.Fatalf("Apply error = %v, want injected field-write failure", err)
	}
	entry, err := ownershipEntry(a)
	if err != nil {
		t.Fatal(err)
	}
	current := []byte(readFile(a.Path))
	wiredPath := filepath.Join(t.TempDir(), "wired.json")
	if err := os.WriteFile(wiredPath, entry.Wired[a.Path], 0o600); err != nil {
		t.Fatal(err)
	}
	if got, want := edit.GetJSON(a.Path, "model"); got != "magpie/relay/two" || !want {
		t.Fatalf("model after partial Apply = %q, exists %v", got, want)
	}
	if got, ok := edit.GetJSON(a.Path, "theme"); got != "dark" || !ok {
		t.Fatalf("user edit after Apply = %q, exists %v; file %s", got, ok, current)
	}
	if got, ok := edit.GetJSON(wiredPath, "model"); got != "magpie/relay/two" || !ok {
		t.Fatalf("failed Apply did not refresh the actual Pica write: %q exists %v", got, ok)
	}
	if got, ok := edit.GetJSON(wiredPath, "theme"); got != "light" || !ok {
		t.Fatalf("failed Apply folded the user's edit into Pica's wiring: %q exists %v", got, ok)
	}
	if !bytes.Equal(entry.Files[a.Path], before) {
		t.Fatalf("failed Apply changed the user's original snapshot: %s", entry.Files[a.Path])
	}
}

func TestSyncFailureRefreshesWhatPicaActuallyWrote(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	a.ID = "partial-sync"
	before := []byte(`{"provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1"}},"theme":"light"}`)
	wired := []byte(`{"provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1","models":["one"]}},"theme":"light"}`)
	userEdit := []byte(`{"provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1","models":["one"]}},"theme":"dark"}`)
	if err := os.WriteFile(a.Path, userEdit, 0o600); err != nil {
		t.Fatal(err)
	}
	saveTestOwnership(t, a, agentOwnership{
		Owner: "pica", Path: ownershipAgentPath(a),
		Files: map[string][]byte{a.Path: before},
		Wired: map[string][]byte{a.Path: wired},
	})
	a.Joined = func() bool { return true }
	a.Sync = func() error {
		if err := edit.SetJSON(a.Path, edit.KV{Path: "provider.magpie.models", Value: []string{"one", "two"}}); err != nil {
			return err
		}
		return errors.New("injected failure after syncing models")
	}
	if err := a.syncAsOwner(); err == nil || !strings.Contains(err.Error(), "injected failure") {
		t.Fatalf("Sync error = %v, want injected sync failure", err)
	}
	entry, err := ownershipEntry(a)
	if err != nil {
		t.Fatal(err)
	}
	current := []byte(readFile(a.Path))
	wiredPath := filepath.Join(t.TempDir(), "wired.json")
	if err := os.WriteFile(wiredPath, entry.Wired[a.Path], 0o600); err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct{ path, value string }{
		{"provider.magpie.models.1", "two"},
		{"theme", "dark"},
	} {
		got, ok := edit.GetJSON(a.Path, check.path)
		if !ok || got != check.value {
			t.Fatalf("failed Sync lost %s=%q: got %q exists %v; file %s", check.path, check.value, got, ok, current)
		}
	}
	if got, ok := edit.GetJSON(wiredPath, "provider.magpie.models.1"); !ok || got != "two" {
		t.Fatalf("failed Sync did not refresh the actual Pica write: %q exists %v", got, ok)
	}
	if got, ok := edit.GetJSON(wiredPath, "theme"); !ok || got != "light" {
		t.Fatalf("failed Sync folded the user's edit into Pica's wiring: %q exists %v", got, ok)
	}
	if !bytes.Equal(entry.Files[a.Path], before) {
		t.Fatalf("failed Sync changed the user's original snapshot: %s", entry.Files[a.Path])
	}
}

// A field change must not re-enter a client halfway through a Disconnect.
// The pending marker is checked before the field's Set writes anything.
func TestPendingDisconnectRefusesApply(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	path := a.Path
	wired := []byte(`{"model":"magpie/relay/m1","provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1"}}}`)
	if err := os.WriteFile(path, wired, 0o600); err != nil {
		t.Fatal(err)
	}
	setCalls := 0
	a.Fields = []Field{{
		Key:   "model",
		Label: "Model",
		Get:   func() string { return "magpie/relay/model" },
		Set: func(string) error {
			setCalls++
			return nil
		},
	}}
	saveTestOwnership(t, a, agentOwnership{
		Owner:            "pica",
		Path:             ownershipAgentPath(a),
		Files:            map[string][]byte{path: []byte(`{"model":"old-model"}`)},
		Wired:            map[string][]byte{path: wired},
		Disconnecting:    true,
		DisconnectBefore: map[string][]byte{path: wired},
	})
	if err := a.Apply("model", "magpie/relay/m1"); err == nil || !strings.Contains(err.Error(), "unfinished disconnect") {
		t.Fatalf("Apply during a pending Disconnect: %v", err)
	}
	if setCalls != 0 {
		t.Fatalf("Apply wrote the field %d time(s) during a pending Disconnect", setCalls)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, wired) {
		t.Fatalf("Apply changed the client during a pending Disconnect: %q %v", got, err)
	}
}

func TestDisconnectRetryRunsUnwireWhenConfigIsAlreadyUnwired(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	path := a.Path
	before := []byte(`{"model":"old-model","provider":{"magpie":{"baseUrl":"http://127.0.0.1:4410/v1"}}}`)
	wired := []byte(`{"model":"magpie/relay/m1","provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1"}}}`)
	if err := os.WriteFile(path, before, 0o600); err != nil {
		t.Fatal(err)
	}
	unwireCalls := 0
	a.Fields = nil
	a.Unwire = func() error {
		unwireCalls++
		return errors.New("injected unlink failure after the config was written")
	}
	saveTestOwnership(t, a, agentOwnership{
		Owner:             "pica",
		Path:              ownershipAgentPath(a),
		Files:             map[string][]byte{path: before},
		Wired:             map[string][]byte{path: wired},
		Disconnecting:     true,
		DisconnectUnwired: false,
		DisconnectBefore:  map[string][]byte{path: wired},
	})
	if err := a.Disconnect(); err == nil {
		t.Fatal("Disconnect succeeded despite the injected Unwire failure")
	}
	if unwireCalls != 1 {
		t.Fatalf("Unwire ran %d times before failing, want once", unwireCalls)
	}
	a.Unwire = func() error {
		unwireCalls++
		return nil
	}
	if err := a.Disconnect(); err != nil {
		t.Fatalf("retry Disconnect: %v", err)
	}
	if unwireCalls != 2 {
		t.Fatalf("retry did not rerun an unfinished Unwire: %d calls", unwireCalls)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, before) {
		t.Fatalf("retry restored %q, want %q: %v", got, before, err)
	}
}

func TestGatewayOwnPathBoundaries(t *testing.T) {
	const base = "http://127.0.0.1:4425"
	for _, path := range []string{
		"/agent/probe",
		"/agent/probe/v1",
		"/agent/agent-1/v1",
		"/v1/agent/probe",
	} {
		if !gatewayOwnPath(base+path, base) {
			t.Errorf("gatewayOwnPath(%q) = false, want true", base+path)
		}
	}
	for _, path := range []string{
		"",
		"/agent/",
		"/agent/probe/",
		"/agent/probe/v2",
		"/agent/probe/extra",
		"/agent/probe/v1/extra",
		"/agent/probe%20x",
		"/agent/probe?x=1",
		"/magpie/agent/probe",
		"/v1/agent/",
		"/v1/agent/probe/extra",
	} {
		if gatewayOwnPath(base+path, base) {
			t.Errorf("gatewayOwnPath(%q) = true, want false", base+path)
		}
	}
	if gatewayOwnPath("http://127.0.0.1:4426/agent/probe", base) {
		t.Error("another gateway's agent path was accepted")
	}
}

func TestOwnershipIgnoresUnrelatedSavedURLs(t *testing.T) {
	saved := map[string][]byte{"client.json": []byte(`{"provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1"}},"homepage":"https://foreign.example"}`)}
	if endpointOwnedBy("https://foreign.example", saved) {
		t.Fatal("unrelated URL was accepted as an owned gateway endpoint")
	}
}

func TestMergeForeignSwitchKeepsUnchangedFields(t *testing.T) {
	before := []byte(`{"defaultProvider":"magpie","defaultModel":"old-model","provider":{"magpie":{"baseUrl":"http://127.0.0.1:3425/v1"}},"theme":"dark"}`)
	switched := []byte(`{"defaultProvider":"custom","defaultModel":"own-model","theme":"dark"}`)
	merged := mergeForeignSwitch(before, switched, "settings.json")
	var got struct {
		DefaultProvider string `json:"defaultProvider"`
		Provider        map[string]struct {
			BaseURL string `json:"baseUrl"`
		} `json:"provider"`
	}
	if err := json.Unmarshal(merged, &got); err != nil {
		t.Fatal(err)
	}
	if got.Provider["magpie"].BaseURL != "http://127.0.0.1:3425/v1" {
		t.Fatalf("unchanged Magpie provider field was not retained: %s", merged)
	}
	if got.DefaultProvider != "custom" {
		t.Fatalf("manual provider choice was lost: %s", merged)
	}
}

// Disconnect puts back the exact Magpie config that preceded Pica's first
// connect, including settings Pica did not touch.
func TestDisconnectRestoresMagpieConnectionBeforePica(t *testing.T) {
	home := syncHome(t)
	magpieConfig := []byte(`{
  "defaultProvider": "magpie",
  "defaultModel": "old-model",
  "provider": {
    "magpie": {
      "baseUrl": "http://127.0.0.1:3425/v1",
      "apiKey": "magpie",
      "models": [{"id": "old-model"}]
    }
  },
  "theme": "dark"
}`)
	os.MkdirAll(filepath.Join(home, ".config", "pica"), 0o755)
	was := ownershipDir
	ownershipDir = func() string { return filepath.Join(home, ".config", "pica") }
	t.Cleanup(func() { ownershipDir = was })
	a, err := Find("pi")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(a.Path)
	models := filepath.Join(dir, "models.json")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(a.Path, magpieConfig, 0o600)
	os.WriteFile(models, []byte(`{"providers":{"magpie":{"baseUrl":"http://127.0.0.1:3425/v1","apiKey":"magpie","models":[]}}}`), 0o600)
	if _, err := a.ConnectHow(); err == nil {
		t.Fatal("connected a client already on Magpie")
	}
	modelsBefore, _ := os.ReadFile(models)
	// The refused connect kept the exact Magpie config in Pica's own
	// folder. After the user switches it by hand, Pica can wire it and
	// still knows what to restore.
	if err := a.MarkReady(); err != nil {
		t.Fatal(err)
	}
	switched := []byte(`{
  "defaultProvider": "custom",
  "defaultModel": "own-model",
  "theme": "dark"
}`)
	if err := os.WriteFile(a.Path, switched, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.Connect(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(a.Path); string(b) == string(magpieConfig) {
		t.Fatal("Connect didn't change the client config")
	}
	if err := a.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(a.Path); !strings.Contains(string(b), `"defaultProvider": "custom"`) || !strings.Contains(string(b), `"baseUrl": "http://127.0.0.1:3425/v1"`) {
		t.Fatalf("Disconnect didn't restore the Magpie config behind the user's switch:\n%s", b)
	}
	if b, _ := os.ReadFile(models); string(b) != string(modelsBefore) {
		t.Fatalf("sibling model file not restored:\n%s\nwant\n%s", b, modelsBefore)
	}
}

// Pica's ownership of a TOML config is per key. A change the user made in
// the same file after Pica connected must not keep Pica's own endpoint and
// model from being put back.
func TestDisconnectRestoresCodexTOMLBesideUserEdits(t *testing.T) {
	home := syncHome(t)
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	ownership := filepath.Join(home, ".config", "pica")
	os.MkdirAll(ownership, 0o755)
	was := ownershipDir
	ownershipDir = func() string { return ownership }
	t.Cleanup(func() { ownershipDir = was })
	_, _ = codexHome(t, "", "model = \"gpt-own\"\n")
	a, err := Find("codex")
	if err != nil {
		t.Fatal(err)
	}
	path := a.Path
	// Magpie is on another port, as when Pica runs beside Magpie. Pica
	// refuses the takeover until the user switches the file by hand.
	magpie := "model = \"old-magpie\"\nmodel_provider = \"magpie\"\n\n[model_providers.magpie]\nbase_url = \"http://127.0.0.1:3425/v1\"\nname = \"magpie\"\n"
	if err := os.WriteFile(path, []byte(magpie), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ConnectHow(); err == nil {
		t.Fatal("connected a Magpie-owned Codex")
	}
	if err := a.MarkReady(); err != nil {
		t.Fatal(err)
	}
	if err := a.Connect(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) == magpie {
		t.Fatal("Connect didn't change Codex's config")
	}
	if err := edit.SetTOMLTop(path, edit.KV{Path: "user_theme", Value: "dark"}); err != nil {
		t.Fatal(err)
	}
	userEdit, _ := os.ReadFile(path)
	if err := a.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); strings.Contains(string(b), magpieID+"/") || strings.Contains(string(b), "http://127.0.0.1:4425") {
		t.Fatalf("Disconnect left Pica's own endpoint in Codex's config:\n%s", b)
	}
	v, ok := edit.GetTOMLTop(path, "user_theme")
	if !ok || v != "dark" {
		t.Fatalf("Disconnect lost the user's change:\nwant %s\ngot\n%s", userEdit, readFile(path))
	}
}

func TestMergeOwnedTOMLKeepsConcurrentUserChanges(t *testing.T) {
	before := []byte("model = \"own\"\n\n[model_providers.magpie]\nname = \"magpie\"\nbase_url = \"http://127.0.0.1:3425/v1\"\n")
	wired := []byte("model_provider = \"magpie\"\nmodel = \"magpie/fast\"\n\n[model_providers.magpie]\nname = \"丁然\"\nbase_url = \"http://127.0.0.1:4425/v1\"\nwire_api = \"responses\"\n")
	now := []byte("user_theme = \"dark\"\nmodel_provider = \"magpie\"\nmodel = \"magpie/fast\"\n\n[model_providers.magpie]\nname = \"丁然\"\nbase_url = \"http://127.0.0.1:4425/v1\"\nwire_api = \"responses\"\n")
	restored, ok := mergeOwnedTOML(now, wired, before, true)
	if !ok {
		t.Fatal("TOML merge refused")
	}
	text := string(restored)
	if strings.Contains(text, "4425") || strings.Contains(text, "magpie/") || strings.Contains(text, "wire_api") {
		t.Fatalf("Pica's wiring remains:\n%s", text)
	}
	if !strings.Contains(text, "user_theme = \"dark\"") {
		t.Fatalf("the user's key was lost:\n%s", text)
	}
	if !strings.Contains(text, "model = \"own\"") {
		t.Fatalf("the user's model was not restored:\n%s", text)
	}
}

func TestMergeOwnedTOMLKeepsUserTable(t *testing.T) {
	before := []byte("model = \"own\"\n\n[settings]\nkeep = true\n")
	wired := []byte("model = \"magpie/fast\"\n\n[settings]\nkeep = true\n")
	now := []byte("model = \"magpie/fast\"\n\n[settings]\nkeep = true\nuser = \"kept\"\n")
	restored, ok := mergeOwnedTOML(now, wired, before, true)
	if !ok {
		t.Fatal("TOML merge refused")
	}
	text := string(restored)
	if !strings.Contains(text, "model = \"own\"") {
		t.Fatalf("the user's model was not restored:\n%s", text)
	}
	if !strings.Contains(text, "user = \"kept\"") {
		t.Fatalf("the user's table key was lost:\n%s", text)
	}
}

func TestMergeOwnedCodexTOMLKeepsThreadProviderFields(t *testing.T) {
	before := []byte("model = \"gpt-5.5\"\n")
	wired := []byte("model = \"magpie/fast\"\nmodel_provider = \"magpie\"\n\n[model_providers.magpie]\nbase_url = \"http://127.0.0.1:4425/v1\"\nhttp_headers = { \"x-openai-actor-authorization\" = \"magpie\" }\n")
	got := []byte("model = \"gpt-5.5\"\nmodel_reasoning_effort = \"high\"\n\n[model_providers.magpie]\nhttp_headers = { \"x-openai-actor-authorization\" = \"magpie\" }\n")
	restored, ok := mergeOwnedCodexTOML(got, wired, before, true)
	if !ok {
		t.Fatal("Codex TOML merge refused")
	}
	text := string(restored)
	for _, retained := range []string{`model = "gpt-5.5"`, `model_reasoning_effort = "high"`, `http_headers = { "x-openai-actor-authorization" = "magpie" }`} {
		if !strings.Contains(text, retained) {
			t.Fatalf("Codex thread state %q was lost:\n%s", retained, text)
		}
	}
	if strings.Contains(text, "4425") || strings.Contains(text, `model_provider = "magpie"`) {
		t.Fatalf("Codex still routes through Pica after Disconnect:\n%s", text)
	}
}

func TestMergeOwnedJSONCRestoresBesideUserEdits(t *testing.T) {
	before := []byte(`{
  // the user's own comment
  "theme": "dark",
  "provider": {"magpie": {"baseUrl": "http://127.0.0.1:3425/v1"}},
}`)
	wired := []byte(`{
  "theme": "dark",
  "provider": {"magpie": {"baseUrl": "http://127.0.0.1:4425/v1"}},
}`)
	now := []byte(`{
  "theme": "light",
  "provider": {"magpie": {"baseUrl": "http://127.0.0.1:4425/v1"}},
  "userKey": true,
}`)
	restored, ok := mergeOwnedJSON(now, wired, before, true)
	if !ok {
		t.Fatal("JSONC merge refused a user-edited file")
	}
	var got struct {
		Theme    string `json:"theme"`
		UserKey  bool   `json:"userKey"`
		Provider map[string]struct {
			BaseURL string `json:"baseUrl"`
		} `json:"provider"`
	}
	if err := json.Unmarshal(restored, &got); err != nil {
		t.Fatalf("restored JSONC does not parse: %v\n%s", err, restored)
	}
	if got.Provider["magpie"].BaseURL != "http://127.0.0.1:3425/v1" {
		t.Fatalf("Pica's endpoint was not replaced by the original: %s", restored)
	}
	if got.Theme != "light" || !got.UserKey {
		t.Fatalf("the user's later changes were lost: %s", restored)
	}
}

// The merge itself is structural and writes plain JSON. Only a
// whole-document restore gives the original JSONC bytes back, so comments
// can be lost on a partial merge.
func TestMergeOwnedJSONCPartialMergeKeepsUserKey(t *testing.T) {
	before := []byte(`{
  // kept only on a whole-document restore
  "provider": {"magpie": {"baseUrl": "http://127.0.0.1:3425/v1"}},
}`)
	wired := []byte(`{
  "provider": {"magpie": {"baseUrl": "http://127.0.0.1:4425/v1"}},
}`)
	now := []byte(`{
  "provider": {"magpie": {"baseUrl": "http://127.0.0.1:4425/v1"}},
  "userKey": true,
}`)
	restored, ok := mergeOwnedJSON(now, wired, before, true)
	if !ok {
		t.Fatal("JSONC merge refused")
	}
	if !json.Valid(restored) {
		t.Fatalf("partial JSONC merge is not JSON: %s", restored)
	}
	if !bytes.Contains(restored, []byte(`"userKey": true`)) {
		t.Fatalf("the user's key was lost: %s", restored)
	}
}

func TestMergeOwnedJSONCTrailingContentIsRefused(t *testing.T) {
	wired := []byte(`{"provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1"}}}`)
	now := []byte(`{"provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1"}}} {}`)
	if _, ok := mergeOwnedJSON(now, wired, wired, true); ok {
		t.Fatal("JSONC merge accepted trailing content as one document")
	}
}

func TestMergeOwnedYAMLKeepsUserKeysAndRestoresPica(t *testing.T) {
	before := []byte("model: own-model\nprovider:\n  magpie:\n    base_url: http://127.0.0.1:3425/v1\n")
	wired := []byte("model: magpie/relay/m1\nprovider:\n  magpie:\n    base_url: http://127.0.0.1:4425/v1\n")
	now := []byte("model: magpie/relay/m1\nprovider:\n  magpie:\n    base_url: http://127.0.0.1:4425/v1\nuser:\n  theme: dark\n")
	restored, ok := mergeOwnedYAML(now, wired, before, true)
	if !ok {
		t.Fatal("YAML merge refused")
	}
	var got struct {
		Model    string `yaml:"model"`
		Provider struct {
			Magpie struct {
				BaseURL string `yaml:"base_url"`
			} `yaml:"magpie"`
		} `yaml:"provider"`
		User struct {
			Theme string `yaml:"theme"`
		} `yaml:"user"`
	}
	if err := yaml.Unmarshal(restored, &got); err != nil {
		t.Fatalf("restored YAML does not parse: %v\n%s", err, restored)
	}
	if got.Model != "own-model" || got.Provider.Magpie.BaseURL != "http://127.0.0.1:3425/v1" {
		t.Fatalf("Pica's YAML wiring was not put back: %s", restored)
	}
	if got.User.Theme != "dark" {
		t.Fatalf("the user's YAML key was lost: %s", restored)
	}
}

// A YAML sequence has no keys to merge by. If the user edited the list,
// Disconnect must refuse rather than replace their list with Pica's.
func TestMergeOwnedYAMLRefusesEditedSequence(t *testing.T) {
	before := []byte("models: [own]\n")
	wired := []byte("models: [magpie/relay/m1]\n")
	now := []byte("models: [magpie/relay/m1, user-model]\n")
	if _, ok := mergeOwnedYAML(now, wired, before, true); ok {
		t.Fatal("YAML merge rewrote a user-edited sequence")
	}
}

func TestMergeOwnedYAMLRestoresWholeSequence(t *testing.T) {
	before := []byte("models: [own]\n")
	wired := []byte("models: [magpie/relay/m1]\n")
	restored, ok := mergeOwnedYAML(wired, wired, before, true)
	if !ok {
		t.Fatal("YAML merge refused its own unchanged sequence")
	}
	if string(restored) != string(before) {
		t.Fatalf("the original sequence was not restored:\n%s\nwant\n%s", restored, before)
	}
}

func TestRestoreDoesNotDeleteAUserFileWithNoOriginal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.yaml")
	wired := []byte("model: magpie/relay/m1\n")
	now := []byte("model: magpie/relay/m1\nuser: mine\n")
	if err := os.WriteFile(path, now, 0o600); err != nil {
		t.Fatal(err)
	}
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	a.Path = path
	if err := a.markOwned(map[string][]byte{path: nil}); err != nil {
		t.Fatal(err)
	}
	m, err := ownershipLoad()
	if err != nil {
		t.Fatal(err)
	}
	entry := m[a.ID]
	entry.Files[path] = nil
	entry.Wired[path] = wired
	m[a.ID] = entry
	if err := ownershipSave(m); err != nil {
		t.Fatal(err)
	}
	if err := a.restoreBeforePica(); err == nil {
		t.Fatal("restore deleted a user-edited file that did not exist before Pica")
	}
	if got := readFile(path); got != string(now) {
		t.Fatalf("restore changed a user-edited file:\n%s\nwant\n%s", got, now)
	}
}

func TestRestoreFailureIsVisible(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.yaml")
	before := []byte("models: [own]\n")
	wired := []byte("models: [magpie/relay/m1]\n")
	now := []byte("models: [magpie/relay/m1, user-model]\n")
	if err := os.WriteFile(path, now, 0o600); err != nil {
		t.Fatal(err)
	}
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	a.Path = path
	if err := a.markOwned(map[string][]byte{path: before}); err != nil {
		t.Fatal(err)
	}
	m, err := ownershipLoad()
	if err != nil {
		t.Fatal(err)
	}
	entry := m[a.ID]
	entry.Files[path] = before
	entry.Wired[path] = wired
	m[a.ID] = entry
	if err := ownershipSave(m); err != nil {
		t.Fatal(err)
	}
	if err := a.restoreBeforePica(); err == nil {
		t.Fatal("restore silently skipped a user-edited sequence")
	}
	if got := readFile(path); got != string(now) {
		t.Fatalf("restore changed a user-edited sequence:\n%s\nwant\n%s", got, now)
	}
}

// A config that may name a gateway but doesn't parse is unknown, never one
// that names none. Connect must refuse before it writes the client.
func TestConnectRefusesUnparseableClientConfig(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	broken := []byte(`{"provider":{"magpie":{"baseUrl":`)
	if err := os.WriteFile(a.Path, broken, 0o600); err != nil {
		t.Fatal(err)
	}
	setCalls := 0
	a.Fields = []Field{{Key: "model", Get: func() string { return "magpie/relay/model" }, Set: func(string) error { setCalls++; return nil }}}
	if _, err := a.ConnectHow(); err == nil {
		t.Fatal("Connect continued with a client config it could not parse")
	}
	if setCalls != 0 || !bytes.Equal([]byte(readFile(a.Path)), broken) {
		t.Fatal("Connect wrote a client config it could not read")
	}
}

// A snapshot that cannot read one of the client's files is unknown: the
// connect refuses rather than recording the unreadable file as absent.
func TestConnectRefusesUnreadableClientFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not enforce a file's read permission this way")
	}
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	if err := os.Chmod(a.Path, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(a.Path, 0o600) })
	if _, err := os.ReadFile(a.Path); err == nil {
		t.Skip("the filesystem does not enforce the read permission")
	}
	if _, err := a.ConnectHow(); err == nil {
		t.Fatal("Connect recorded an unreadable client file as absent")
	}
	if _, err := os.Stat(ownershipPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a failed snapshot wrote an ownership record: %v", err)
	}
}

// A sibling the snapshot cannot parse is unknown too: it may be the file
// that holds another gateway's endpoint.
func TestConnectRefusesUnparseableSiblingConfig(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	broken := []byte(`{"providers":{"magpie":{"baseUrl":`)
	sibling := filepath.Join(filepath.Dir(a.Path), "models.json")
	if err := os.WriteFile(sibling, broken, 0o600); err != nil {
		t.Fatal(err)
	}
	setCalls := 0
	a.Fields = []Field{{Key: "model", Get: func() string { return "magpie/relay/model" }, Set: func(string) error { setCalls++; return nil }}}
	if _, err := a.ConnectHow(); err == nil {
		t.Fatal("Connect continued with an unparseable sibling config")
	}
	if setCalls != 0 || !bytes.Equal([]byte(readFile(sibling)), broken) {
		t.Fatal("Connect wrote beside an unparseable sibling config")
	}
}

func TestMergeWiredYAMLLeavesUserEditsOutOfWiredSnapshot(t *testing.T) {
	base := []byte("model: magpie/relay/m1\ntheme: light\nprovider:\n  magpie:\n    base_url: http://127.0.0.1:4425/v1\n")
	pre := []byte("model: magpie/relay/m1\ntheme: dark\nprovider:\n  magpie:\n    base_url: http://127.0.0.1:4425/v1\n")
	post := []byte("model: magpie/relay/m2\ntheme: dark\nprovider:\n  magpie:\n    base_url: http://127.0.0.1:4425/v1\n")
	merged, ok := mergeWiredYAML(base, pre, post)
	if !ok {
		t.Fatal("YAML merge refused")
	}
	var got struct {
		Model    string `yaml:"model"`
		Theme    string `yaml:"theme"`
		Provider struct {
			Magpie struct {
				BaseURL string `yaml:"base_url"`
			} `yaml:"magpie"`
		} `yaml:"provider"`
	}
	if err := yaml.Unmarshal(merged, &got); err != nil {
		t.Fatalf("merged YAML does not parse: %v\n%s", err, merged)
	}
	if got.Model != "magpie/relay/m2" || got.Provider.Magpie.BaseURL != "http://127.0.0.1:4425/v1" {
		t.Fatalf("Pica's YAML change was not recorded: %s", merged)
	}
	if got.Theme != "light" {
		t.Fatalf("user's YAML edit was folded into the wired snapshot: theme=%q\n%s", got.Theme, merged)
	}
	if _, ok := mergeWiredYAML(base, []byte("model: [\n"), post); ok {
		t.Fatal("YAML merge accepted a malformed pre-change document")
	}
	if _, ok := mergeWiredYAML([]byte("model: [\n"), pre, post); ok {
		t.Fatal("YAML merge treated a malformed original document as empty")
	}
}

func TestMergeWiredEnvLeavesUserEditsOutOfWiredSnapshot(t *testing.T) {
	base := []byte("GEMINI_API_KEY=magpie\nUSER=old\n")
	pre := []byte("GEMINI_API_KEY=magpie\nUSER=edited\n")
	post := []byte("GEMINI_API_KEY=magpie-2\nUSER=edited\n")
	merged, ok := mergeWiredEnv(base, pre, post)
	if !ok {
		t.Fatal(".env merge refused")
	}
	if got, ok := ownershipEnvValue(merged, "GEMINI_API_KEY"); !ok || got != "magpie-2" {
		t.Fatalf("Pica's .env change was not recorded: %q ok=%v\n%s", got, ok, merged)
	}
	if got, ok := ownershipEnvValue(merged, "USER"); !ok || got != "old" {
		t.Fatalf("user's .env edit was folded into the wired snapshot: %q ok=%v\n%s", got, ok, merged)
	}
	if got, ok := mergeWiredEnv(base, []byte("K=one\nK=two\n"), post); ok || !bytes.Equal(got, base) {
		t.Fatalf("duplicate-key .env merge = %q ok=%v, want base unchanged", got, ok)
	}
}

func TestMergeOwnedEnvRestoresPicaAndKeepsUserLines(t *testing.T) {
	before := []byte("# user\r\nexport KEEP=\"mine\" # keep\r\nGEMINI_API_KEY=user-key\r\n")
	wired := []byte("# user\r\nexport KEEP=\"mine\" # keep\r\nGOOGLE_GEMINI_BASE_URL=http://127.0.0.1:4425\r\nGEMINI_API_KEY=magpie\r\n")
	now := []byte("# user changed after connect\r\nexport KEEP=\"mine\" # keep\r\nGOOGLE_GEMINI_BASE_URL=http://127.0.0.1:4425\r\nGEMINI_API_KEY=magpie\r\n# added\r\nUSER_ADDED='new' # keep\r\n")
	restored, ok := mergeOwnedEnv(now, wired, before, true)
	if !ok {
		t.Fatal(".env restore refused")
	}
	if got, ok := ownershipEnvValue(restored, "KEEP"); !ok || got != "mine" {
		t.Fatalf("user's quoted export lost: %q ok=%v\n%s", got, ok, restored)
	}
	if got, ok := ownershipEnvValue(restored, "GEMINI_API_KEY"); !ok || got != "user-key" {
		t.Fatalf("Pica's .env value not restored: %q ok=%v\n%s", got, ok, restored)
	}
	if got, ok := ownershipEnvValue(restored, "USER_ADDED"); !ok || got != "new" {
		t.Fatalf("user's added .env line lost: %q ok=%v\n%s", got, ok, restored)
	}
	if _, ok := ownershipEnvValue(restored, "GOOGLE_GEMINI_BASE_URL"); ok {
		t.Fatalf("Pica's added .env key remained:\n%s", restored)
	}
	text := string(restored)
	for _, want := range []string{"# user changed after connect", `export KEEP="mine" # keep`, "# added", `USER_ADDED='new' # keep`, "\r\n"} {
		if !strings.Contains(text, want) {
			t.Fatalf(".env restore lost %q:\n%q", want, text)
		}
	}
}

func TestMergeOwnedEnvKeepsUserAddedFileWhenBeforeAbsent(t *testing.T) {
	wired := []byte("GEMINI_API_KEY=magpie\n")
	restored, ok := mergeOwnedEnv([]byte("GEMINI_API_KEY=magpie\nUSER=kept\n"), wired, nil, false)
	if !ok {
		t.Fatal(".env restore refused a user-added line")
	}
	if _, ok := ownershipEnvValue(restored, "GEMINI_API_KEY"); ok {
		t.Fatalf("Pica's key remained in a file it created:\n%s", restored)
	}
	if got, ok := ownershipEnvValue(restored, "USER"); !ok || got != "kept" {
		t.Fatalf("user's added line lost: %q ok=%v\n%s", got, ok, restored)
	}
	commented, ok := mergeOwnedEnv([]byte("# user's note\nGEMINI_API_KEY=magpie\n"), wired, nil, false)
	if !ok || !bytes.Contains(commented, []byte("# user's note")) {
		t.Fatalf("user's comment was lost when removing Pica's key: %q ok=%v", commented, ok)
	}
	removed, ok := mergeOwnedEnv(wired, wired, nil, false)
	if !ok || removed != nil {
		t.Fatalf("Pica-only .env file = %q ok=%v, want removal", removed, ok)
	}
}

func TestMergeOwnedEnvRefusesDuplicateKey(t *testing.T) {
	now := []byte("GEMINI_API_KEY=one\nGEMINI_API_KEY=two\nUSER=kept\n")
	wired := []byte("GEMINI_API_KEY=magpie\nUSER=kept\n")
	before := []byte("GEMINI_API_KEY=user\nUSER=kept\n")
	restored, ok := mergeOwnedEnv(now, wired, before, true)
	if ok || restored != nil {
		t.Fatalf("duplicate-key .env merge = %q ok=%v, want refusal", restored, ok)
	}
}

func TestRestoreOwnedEnvKeepsUserLines(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	envPath := filepath.Join(filepath.Dir(a.Path), ".env")
	before := []byte("KEEP=mine\nGEMINI_API_KEY=user-key\n")
	wired := []byte("KEEP=mine\nGOOGLE_GEMINI_BASE_URL=http://127.0.0.1:4425\nGEMINI_API_KEY=magpie\n")
	now := []byte("KEEP=mine\nGOOGLE_GEMINI_BASE_URL=http://127.0.0.1:4425\nGEMINI_API_KEY=magpie\nUSER_ADDED=kept\n")
	if err := os.WriteFile(envPath, now, 0o600); err != nil {
		t.Fatal(err)
	}
	configNow := []byte(readFile(a.Path))
	saveTestOwnership(t, a, agentOwnership{
		Owner: "pica",
		Path:  ownershipAgentPath(a),
		Files: map[string][]byte{a.Path: configNow, envPath: before},
		Wired: map[string][]byte{a.Path: configNow, envPath: wired},
	})
	if err := a.restoreBeforePicaFrom(nil); err != nil {
		t.Fatal(err)
	}
	got := readFile(envPath)
	if strings.Contains(got, "4425") || strings.Contains(got, "magpie") {
		t.Fatalf("restore left Pica's .env wiring:\n%s", got)
	}
	for _, want := range []string{"KEEP=mine", "GEMINI_API_KEY=user-key", "USER_ADDED=kept"} {
		if !strings.Contains(got, want) {
			t.Fatalf("restore lost %q:\n%s", want, got)
		}
	}
}
