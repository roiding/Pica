package agent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/edit"
)

func ownershipProbe(t *testing.T, dir, endpoint string) *Agent {
	t.Helper()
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

// Magpie owns a client already wired to its endpoint. Pica only tells the
// user to switch by hand and writes nothing.
func TestConnectRefusesMagpieOwnedAgent(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	const magpie = "http://127.0.0.1:3425"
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
	a := ownershipProbe(t, t.TempDir(), "http://foreign-gateway:3425")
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
	config := `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:3425"}}`
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := Find("claude")
	if err != nil {
		t.Fatal(err)
	}
	if owner := foreignOwner(a); owner == nil || owner.Endpoint != "http://127.0.0.1:3425" {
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
	env := "GOOGLE_GEMINI_BASE_URL=http://127.0.0.1:3425\nGEMINI_API_KEY=magpie-gemini\n"
	if err := os.WriteFile(envPath, []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := Find("gemini")
	if err != nil {
		t.Fatal(err)
	}
	if owner := foreignOwner(a); owner == nil || owner.Endpoint != "http://127.0.0.1:3425" {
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

func TestPicaConnectDoesNotMakeOldMagpieEndpointOwned(t *testing.T) {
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
	if err := a.Connect(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(models, []byte(old), 0o600); err != nil {
		t.Fatal(err)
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
	m := ownershipLoad()
	m[a.ID] = agentOwnership{
		Owner: "pica",
		Path:  ownershipAgentPath(a),
		Files: map[string][]byte{a.Path: []byte(foreign)},
		Wired: map[string][]byte{a.Path: []byte(pica)},
	}
	ownershipSave(m)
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
			if err := operation.run(); !foreignOwned(err) {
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
	a.markOwned(snapshotFiles(a.configFiles()))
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
	a.markOwned(map[string][]byte{a.Path: []byte(`{"provider":{"magpie":{"baseUrl":"http://127.0.0.1:4424/v1","apiKey":"magpie"}}}`)})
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
	before := snapshotFiles(a.configFiles())
	finish := a.beginOwnership(before)
	if owner := foreignOwner(a); owner != nil {
		t.Fatalf("Connect's intermediate endpoint was mistaken for a foreign gateway: %v", owner)
	}
	finish(false)
	if entry := ownershipLoad()[a.ID]; entry.Owner != "" {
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

// Pica records its own before/after config instead of treating Magpie's
// shared provider name or stash as proof of ownership.
func TestOwnershipSeparatesMagpieAndPica(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:3425")
	before := snapshotFiles(a.configFiles())
	if owner := foreignOwner(a); owner == nil {
		t.Fatal("Magpie endpoint on a client not owned by Pica read as Pica's")
	}
	if err := os.WriteFile(a.Path, []byte(`{"provider":{"magpie":{"baseUrl":"http://127.0.0.1:4425/v1","apiKey":"magpie"},"other":{"baseUrl":"https://relay.example/v1"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a.markOwned(before)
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

func TestOwnershipRecordDoesNotFollowAgentPathChanges(t *testing.T) {
	t.Setenv("PICA_ADDR", "127.0.0.1:4425")
	a := ownershipProbe(t, t.TempDir(), "http://127.0.0.1:4425")
	a.markOwned(snapshotFiles(a.configFiles()))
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
	a.MarkReady()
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
	a.MarkReady()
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
	restored, ok := mergeOwnedTOML(now, wired, before)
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
	restored, ok := mergeOwnedTOML(now, wired, before)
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
	restored, ok := mergeOwnedCodexTOML(got, wired, before)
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
