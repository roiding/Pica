package agent

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func museHome(t *testing.T) (home, path string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	if err := provider.Save(provider.Provider{ID: "deepseek", Name: "DeepSeek", Chat: "https://api.deepseek.com/v1", Key: "k", Models: []string{"pro", "flash"}}); err != nil {
		t.Fatal(err)
	}
	return home, filepath.Join(home, ".config", "muse", "settings.json")
}

func grokSandbox(t *testing.T) (string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("GROK_HOME", filepath.Join(home, "grok"))
	if err := provider.Save(provider.Provider{ID: "deepseek", Name: "DeepSeek", Chat: "http://127.0.0.1:1/v1", Key: "k", Models: []string{"pro", "flash"},
		Contexts: map[string]int{"pro": 1000000, "flash": 200000}}); err != nil {
		t.Fatal(err)
	}
	return home, filepath.Join(home, "grok", "config.toml")
}

func grokPercents(t *testing.T, path string) (int, int) {
	t.Helper()
	had, err := grokHadIn(path)
	if err != nil {
		t.Fatal(err)
	}
	get := func(id string) int {
		if n, ok := had.percents[id]; ok {
			return n
		}
		return -1
	}
	return get("deepseek/pro"), get("deepseek/flash")
}

func ompProfileAt(t *testing.T, home, name, model string) string {
	t.Helper()
	dir := filepath.Join(home, ".omp", "profiles", name, "agent")
	writeFile(t, filepath.Join(dir, "config.yml"), "modelRoles:\n  default: "+model+"\n")
	return dir
}

func antigravityWSLMode(t *testing.T, probe string) (state, cfg string) {
	t.Helper()
	fakeWSLNet(t, "172.20.0.1/20")
	root := t.TempDir()
	t.Cleanup(FakeWSL(map[string]string{"Ubuntu": "home:/home/me\n" + probe + "route:default via 172.20.0.1 dev eth0\n"},
		map[string]string{"Ubuntu": root}))
	state = filepath.Join(t.TempDir(), "Antigravity", "wsl_state.json")
	was := antigravityWSLStates
	antigravityWSLStates = func() []string { return []string{state} }
	t.Cleanup(func() { antigravityWSLStates = was })
	t.Setenv("ANTIGRAVITY_WSL_DISTRO", "")
	fakeAgyRelay(t, "")
	return state, filepath.Join(root, "home", "me", ".gemini", "config", "config.json")
}

type ombEngine struct {
	Driver      string            `json:"driver"`
	DisplayName string            `json:"displayName"`
	Access      string            `json:"access"`
	Environment map[string]string `json:"environment"`
	Config      struct {
		CLI            string   `json:"cli"`
		ConfigDir      string   `json:"configDir"`
		RequireAPIKey  bool     `json:"requireApiKey"`
		EndpointModels []string `json:"endpointModels"`
	} `json:"config"`
}

func ombFormat(t *testing.T, raw []byte) ombEngine {
	t.Helper()
	var engine ombEngine
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&engine); err != nil {
		t.Fatalf("not OpenMausBot's engine: %v\n%s", err, raw)
	}
	if !regexp.MustCompile(`^[\w.-]+$`).MatchString(magpieID) {
		t.Errorf("instance id %q", magpieID)
	}
	if engine.Driver != "claudeAgent" || engine.Access != "custom" || !engine.Config.RequireAPIKey || !filepath.IsAbs(engine.Config.ConfigDir) {
		t.Errorf("envelope: %s", raw)
	}
	if len(engine.Config.EndpointModels) == 0 {
		t.Errorf("no models: %s", raw)
	}
	for _, model := range engine.Config.EndpointModels {
		if !regexp.MustCompile(`(?i)^[a-z0-9][a-z0-9._:/-]*(?:\[1m\])?$`).MatchString(model) {
			t.Errorf("a model OpenMausBot refuses the engine for: %q", model)
		}
	}
	for _, key := range []string{"ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_MODEL"} {
		if engine.Environment[key] == "" {
			t.Errorf("%s not set: %s", key, raw)
		}
	}
	return engine
}

func ombRead(t *testing.T, path string) map[string]json.RawMessage {
	t.Helper()
	var file struct {
		Instances map[string]json.RawMessage `json:"instances"`
	}
	if err := json.Unmarshal([]byte(readFile(path)), &file); err != nil {
		t.Fatalf("%v\n%s", err, readFile(path))
	}
	return file.Instances
}

type fakeMem struct {
	dir string

	mu   sync.Mutex
	ops  []string
	keys map[string]string
}

type fakeMemProvider struct {
	Type        string  `json:"type"`
	Model       string  `json:"model"`
	APIBase     string  `json:"api_base,omitempty"`
	Temperature float64 `json:"temperature"`
	MaxTokens   int     `json:"max_tokens"`
	Timeout     float64 `json:"timeout"`
	KeyEnc      string  `json:"api_key_enc,omitempty"`
}

type fakeMemDoc struct {
	Enabled   bool                        `json:"enabled"`
	Active    string                      `json:"active_provider"`
	Providers map[string]*fakeMemProvider `json:"providers"`
}

func (f *fakeMem) read() fakeMemDoc {
	d := fakeMemDoc{}
	if b, err := os.ReadFile(filepath.Join(f.dir, "remote_llm.json")); err == nil {
		json.Unmarshal(b, &d)
	}
	if d.Providers == nil {
		d.Providers = map[string]*fakeMemProvider{}
	}
	return d
}

func (f *fakeMem) write(d fakeMemDoc) {
	os.MkdirAll(f.dir, 0o700)
	b, _ := json.MarshalIndent(d, "", "  ")
	os.WriteFile(filepath.Join(f.dir, "remote_llm.json"), b, 0o600)
}

func (f *fakeMem) add(id, kind, model, base string, temp float64) {
	d := f.read()
	d.Providers[id] = &fakeMemProvider{Type: kind, Model: model, APIBase: base, Temperature: temp, MaxTokens: 4096, Timeout: 120, KeyEnc: "enc"}
	d.Enabled, d.Active = true, id
	f.write(d)
}

func (f *fakeMem) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.keys == nil {
			f.keys = map[string]string{}
		}
		fail := func(code int, msg string) {
			w.WriteHeader(code)
			json.NewEncoder(w).Encode(map[string]any{"detail": msg})
		}
		var body map[string]any
		if r.Body != nil {
			json.NewDecoder(r.Body).Decode(&body)
		}
		d := f.read()
		f.ops = append(f.ops, r.Method+" "+r.URL.Path)
		switch r.Method + " " + r.URL.Path {
		case "GET /remote-llm/status":
			json.NewEncoder(w).Encode(map[string]any{"configured": d.Active != ""})
			return
		case "GET /remote-llm/config":
			ps := map[string]any{}
			for id, p := range d.Providers {
				ps[id] = map[string]any{"provider": id, "provider_type": p.Type, "model": p.Model, "api_base": p.APIBase, "has_api_key": p.KeyEnc != "", "temperature": p.Temperature, "max_tokens": p.MaxTokens, "timeout": p.Timeout}
			}
			json.NewEncoder(w).Encode(map[string]any{"enabled": d.Enabled, "active_provider": d.Active, "providers": ps})
			return
		case "POST /remote-llm/config":
			id, _ := body["provider"].(string)
			if id == "" {
				fail(422, "provider is required")
				return
			}
			p := d.Providers[id]
			if p == nil {
				p = &fakeMemProvider{}
				d.Providers[id] = p
			}
			p.Type, _ = body["provider_type"].(string)
			p.Model, _ = body["model"].(string)
			if b, ok := body["api_base"].(string); ok {
				p.APIBase = b
			}
			if k, ok := body["api_key"].(string); ok {
				p.KeyEnc = "enc"
				f.keys[id] = k
			}
			p.Temperature, p.MaxTokens, p.Timeout = 0.7, 8192, 60
			if v, ok := body["temperature"].(float64); ok {
				p.Temperature = v
			}
			if v, ok := body["max_tokens"].(float64); ok {
				p.MaxTokens = int(v)
			}
			if v, ok := body["timeout"].(float64); ok {
				p.Timeout = v
			}
			d.Enabled, _ = body["enabled"].(bool)
			d.Active = id
		case "POST /remote-llm/activate":
			id, _ := body["provider"].(string)
			if d.Providers[id] == nil {
				fail(400, "Unknown provider: "+id)
				return
			}
			d.Active = id
		case "POST /remote-llm/provider/remove":
			id, _ := body["provider"].(string)
			delete(d.Providers, id)
			delete(f.keys, id)
			if d.Active == id {
				d.Active = ""
			}
		case "POST /remote-llm/enabled":
			d.Enabled, _ = body["enabled"].(bool)
		default:
			fail(404, "Not Found")
			return
		}
		f.write(d)
		json.NewEncoder(w).Encode(map[string]any{"success": true})
	})
}

var runningMems = struct {
	sync.Mutex
	at map[string]*fakeMem
}{at: map[string]*fakeMem{}}

func runningMem(dir string) *memClient {
	runningMems.Lock()
	f := runningMems.at[dir]
	if f == nil {
		f = &fakeMem{dir: dir}
		runningMems.at[dir] = f
	}
	runningMems.Unlock()
	return &memClient{http: &http.Client{Transport: handlerTransport{f.handler()}}, base: "http://localhost"}
}

func memTestHome(t *testing.T) (home, dir string) {
	t.Helper()
	home, _ = museHome(t)
	dir = filepath.Join(t.TempDir(), "mem")
	t.Setenv("NMEM_APP_CONFIG_DIR", dir)
	t.Setenv("NMEM_API_URL", "")
	os.MkdirAll(dir, 0o700)
	return home, dir
}

func ombRelay(t *testing.T) {
	t.Helper()
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"glm-4.6", "gpt-5.5", "glm 4.6 (beta)"}}); err != nil {
		t.Fatal(err)
	}
}
