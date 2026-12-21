package plugin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/settings"
)

func picaRouteFieldsFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{
  "name": "pica-route-fields",
  "version": "1.0.0",
  "type": "module",
  "magpie": {"provider": "./index.js"}
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	const source = `
export const RouteFieldsPlugin = async () => {
  return {
    auth: {
      provider: "fakeco",
      methods: [{
        type: "api",
        label: "API key",
        async authorize(inputs) { return {type: "api", key: inputs.key, routeFields: {
          "": {secret: inputs.secret, shape: {tier: 3}},
          "api-one": {accountModel: inputs.secret},
          opaque: {account: true},
        }} },
      }],
    },
    config(cfg) {
      cfg.provider.fakeco = {
        name: "FakeCo",
        api: "https://example.test",
        models: {"fake-1": {
          name: "Fake 1",
          id: "api-one",
          former: ["old-one"],
          routeFields: {
            "": {model: "one", nested: {b: true}},
            "api-one": {modelAPI: "one"},
            "old-one": {modelFormer: "one"},
          },
        }},
        routeFields: {
          "": {provider: "wide", nested: {a: [1, 2]}},
          "fake-1": {providerModel: "one"},
        },
      };
    },
  };
}
`
	if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// The host-to-provider path must carry every publication level, including
// model keys other than the catalogue id, and keep nested JSON as-is.
func TestPicaRouteFieldsHostToProvider(t *testing.T) {
	sandbox(t)
	dir := picaRouteFieldsFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := Add(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := APIKey(ctx, "fakeco", 0, map[string]string{"key": "key-one", "secret": "account-one"}, "key-one", NewAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := APIKey(ctx, "fakeco", 0, map[string]string{"key": "key-two", "secret": "account-two"}, "key-two", NewAccount); err != nil {
		t.Fatal(err)
	}
	ps, err := Providers(ctx)
	if err != nil || len(ps) != 1 {
		t.Fatalf("Providers = %+v, %v", ps, err)
	}
	p := ps[0]
	wantProvider := map[string]map[string]any{
		"":       {"provider": "wide", "nested": map[string]any{"a": []any{float64(1), float64(2)}}},
		"fake-1": {"providerModel": "one"},
	}
	if !reflect.DeepEqual(p.RouteFields, wantProvider) {
		t.Fatalf("provider routeFields = %#v, want %#v", p.RouteFields, wantProvider)
	}
	if len(p.Models) != 1 {
		t.Fatalf("models = %+v", p.Models)
	}
	wantModel := map[string]map[string]any{
		"":        {"model": "one", "nested": map[string]any{"b": true}},
		"api-one": {"modelAPI": "one"},
		"old-one": {"modelFormer": "one"},
	}
	if !reflect.DeepEqual(p.Models[0].RouteFields, wantModel) {
		t.Fatalf("model routeFields = %#v, want %#v", p.Models[0].RouteFields, wantModel)
	}
	wantAccountOne := map[string]map[string]any{
		"":        {"secret": "account-one", "shape": map[string]any{"tier": float64(3)}, "opaque": map[string]any{"account": true}},
		"api-one": {"accountModel": "account-one"},
	}
	wantAccountTwo := map[string]map[string]any{
		"":        {"secret": "account-two", "shape": map[string]any{"tier": float64(3)}, "opaque": map[string]any{"account": true}},
		"api-one": {"accountModel": "account-two"},
	}
	if len(p.Accounts) != 2 {
		t.Fatalf("accounts = %+v", p.Accounts)
	}
	if !reflect.DeepEqual(p.Accounts[0].RouteFields, wantAccountOne) {
		t.Fatalf("first account routeFields = %#v, want %#v", p.Accounts[0].RouteFields, wantAccountOne)
	}
	if !reflect.DeepEqual(p.Accounts[1].RouteFields, wantAccountTwo) {
		t.Fatalf("second account routeFields = %#v, want %#v", p.Accounts[1].RouteFields, wantAccountTwo)
	}
	for name := range p.RouteFields[""] {
		if name == "secret" || name == "shape" {
			t.Fatalf("account fields leaked into provider routeFields: %#v", p.RouteFields)
		}
	}
	for model, fields := range p.RouteFields {
		for name := range fields {
			if name == "secret" || name == "shape" {
				t.Fatalf("account fields leaked into provider model %q: %#v", model, p.RouteFields)
			}
		}
	}

	// Cached reads the saved host list and re-reads plugin-auth.json; an
	// account field must survive that path too.
	if err := os.MkdirAll(settings.Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	cached := Cached()
	if len(cached) != 1 || len(cached[0].Accounts) != 2 || !reflect.DeepEqual(cached[0].Accounts[0].RouteFields, wantAccountOne) || !reflect.DeepEqual(cached[0].Accounts[1].RouteFields, wantAccountTwo) {
		t.Fatalf("Cached account routeFields = %+v", cached)
	}

	b, err := os.ReadFile(providersPath())
	if err != nil {
		t.Fatal(err)
	}
	var raw []struct {
		RouteFields map[string]map[string]any `json:"routeFields"`
		Accounts    []struct {
			Key         string                    `json:"key"`
			RouteFields map[string]map[string]any `json:"routeFields"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(b, &raw); err != nil || len(raw) != 1 || len(raw[0].Accounts) != 2 {
		t.Fatalf("saved providers = %s, %v", b, err)
	}
	if !reflect.DeepEqual(raw[0].RouteFields, wantProvider) {
		t.Fatalf("saved provider routeFields = %#v, want %#v", raw[0].RouteFields, wantProvider)
	}
	if !reflect.DeepEqual(raw[0].Accounts[0].RouteFields, wantAccountOne) || !reflect.DeepEqual(raw[0].Accounts[1].RouteFields, wantAccountTwo) {
		t.Fatalf("saved account routeFields = %+v", raw[0].Accounts)
	}
}

// A Magpie plugin that knows nothing about routeFields is given exactly
// the same provider JSON and account JSON it always got: no extra keys.
func TestPicaRouteFieldsOldPluginJSONUnchanged(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{
  "name": "pica-old-route-fields",
  "version": "1.0.0",
  "type": "module",
  "magpie": {"provider": "./index.js"}
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	const source = `
export const OldPlugin = async () => {
  return {
    auth: {provider: "fakeco", methods: [{type: "api", label: "API key"}]},
    config(cfg) {
      cfg.provider.fakeco = {name: "FakeCo", api: "https://example.test", models: {"fake-1": {name: "Fake 1"}}};
    },
  };
}
`
	if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	sandbox(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := Add(ctx, dir); err != nil {
		t.Fatal(err)
	}
	ps, err := Providers(ctx)
	if err != nil || len(ps) != 1 {
		t.Fatalf("Providers = %+v, %v", ps, err)
	}
	if ps[0].RouteFields != nil || len(ps[0].Models) != 1 || ps[0].Models[0].RouteFields != nil {
		t.Fatalf("old plugin given routeFields: provider %#v, model %#v", ps[0].RouteFields, ps[0].Models[0].RouteFields)
	}
	b, err := os.ReadFile(providersPath())
	if err != nil {
		t.Fatal(err)
	}
	var raw []map[string]any
	if err := json.Unmarshal(b, &raw); err != nil || len(raw) != 1 {
		t.Fatalf("saved providers = %s, %v", b, err)
	}
	if _, has := raw[0]["routeFields"]; has {
		t.Fatalf("old plugin's provider JSON gained routeFields: %s", b)
	}
	models, _ := raw[0]["models"].([]any)
	if len(models) != 1 {
		t.Fatalf("saved models = %s", b)
	}
	if _, has := models[0].(map[string]any)["routeFields"]; has {
		t.Fatalf("old plugin's model JSON gained routeFields: %s", b)
	}
}

func TestPicaRouteFieldsOpaqueObjectsStayFields(t *testing.T) {
	sandbox(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{
  "name": "pica-opaque-route-fields",
  "version": "1.0.0",
  "type": "module",
  "magpie": {"provider": "./index.js"}
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	const source = `
export const OpaquePlugin = async () => {
  const fields = {"": {policy: {tier: 3}, limits: {rps: 2}, region: "cn"}}
  return {
    auth: {provider: "fakeco", methods: []},
    config(cfg) {
      cfg.provider.fakeco = {
        name: "FakeCo",
        api: "https://example.test",
        routeFields: fields,
        models: {"fake-1": {name: "Fake 1", id: "api-one"}},
      }
    },
    models() {
      return {"fake-1": {name: "Fake 1", id: "api-one", routeFields: fields}}
    },
  }
}
`
	if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := Add(ctx, dir); err != nil {
		t.Fatal(err)
	}
	ps, err := Providers(ctx)
	if err != nil || len(ps) != 1 || len(ps[0].Models) != 1 {
		t.Fatalf("Providers = %+v, %v", ps, err)
	}
	want := map[string]any{"policy": map[string]any{"tier": float64(3)}, "limits": map[string]any{"rps": float64(2)}, "region": "cn"}
	if got := ps[0].RouteFields[""]; !reflect.DeepEqual(got, want) {
		t.Fatalf("provider routeFields = %#v, want %#v", ps[0].RouteFields, want)
	}
	if got := ps[0].Models[0].RouteFields[""]; !reflect.DeepEqual(got, want) {
		t.Fatalf("model routeFields = %#v, want %#v", ps[0].Models[0].RouteFields, want)
	}
	for name := range ps[0].RouteFields {
		if name != "" {
			t.Fatalf("an opaque field was read as a model key: %q in %#v", name, ps[0].RouteFields)
		}
	}
}

func TestPicaRouteFieldsCommonAliases(t *testing.T) {
	for _, alias := range []string{"common", "provider"} {
		t.Run(alias, func(t *testing.T) {
			sandbox(t)
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{
  "name": "pica-route-fields-alias",
  "version": "1.0.0",
  "type": "module",
  "magpie": {"provider": "./index.js"}
}`), 0o644); err != nil {
				t.Fatal(err)
			}
			source := `
export const AliasPlugin = async () => ({
  auth: {provider: "fakeco", methods: []},
  config(cfg) {
    cfg.provider.fakeco = {
      name: "FakeCo",
      api: "https://example.test",
      routeFields: {"` + alias + `": {providerTier: 3}},
      models: {"fake-1": {name: "Fake 1", id: "api-one"}},
    }
  },
  models() {
    return {"fake-1": {name: "Fake 1", id: "api-one", routeFields: {model: {modelTier: 4}}}}
  },
})
`
			if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte(source), 0o644); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if _, err := Add(ctx, dir); err != nil {
				t.Fatal(err)
			}
			ps, err := Providers(ctx)
			if err != nil || len(ps) != 1 || len(ps[0].Models) != 1 {
				t.Fatalf("Providers = %+v, %v", ps, err)
			}
			wantProvider := map[string]map[string]any{"": {"providerTier": float64(3)}}
			if !reflect.DeepEqual(ps[0].RouteFields, wantProvider) {
				t.Fatalf("provider routeFields = %#v, want %#v", ps[0].RouteFields, wantProvider)
			}
			wantModel := map[string]map[string]any{"": {"modelTier": float64(4)}}
			if !reflect.DeepEqual(ps[0].Models[0].RouteFields, wantModel) {
				t.Fatalf("model routeFields = %#v, want %#v", ps[0].Models[0].RouteFields, wantModel)
			}
		})
	}
	t.Run("precedence", func(t *testing.T) {
		sandbox(t)
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{
  "name": "pica-route-fields-alias-precedence",
  "version": "1.0.0",
  "type": "module",
  "magpie": {"provider": "./index.js"}
}`), 0o644); err != nil {
			t.Fatal(err)
		}
		const source = `
export const AliasPrecedencePlugin = async () => ({
  auth: {provider: "fakeco", methods: []},
  config(cfg) {
    cfg.provider.fakeco = {
      name: "FakeCo",
      api: "https://example.test",
      routeFields: {
        common: {winner: "provider common"},
        provider: {winner: "provider provider"},
      },
      models: {"fake-1": {name: "Fake 1", id: "api-one", routeFields: {
        common: {winner: "model common"},
        provider: {winner: "model provider"},
        model: {winner: "model model"},
      }}},
    }
  },
})
`
		if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if _, err := Add(ctx, dir); err != nil {
			t.Fatal(err)
		}
		ps, err := Providers(ctx)
		if err != nil || len(ps) != 1 || len(ps[0].Models) != 1 {
			t.Fatalf("Providers = %+v, %v", ps, err)
		}
		wantProvider := map[string]map[string]any{"": {"winner": "provider common"}}
		if !reflect.DeepEqual(ps[0].RouteFields, wantProvider) {
			t.Fatalf("provider routeFields = %#v, want %#v", ps[0].RouteFields, wantProvider)
		}
		wantModel := map[string]map[string]any{"": {"winner": "model common"}}
		if !reflect.DeepEqual(ps[0].Models[0].RouteFields, wantModel) {
			t.Fatalf("model routeFields = %#v, want %#v", ps[0].Models[0].RouteFields, wantModel)
		}
	})
}

func TestPicaModelsHookRouteFieldsMissingAndEmpty(t *testing.T) {
	for name, declared := range map[string]bool{"missing": false, "empty": true} {
		t.Run(name, func(t *testing.T) {
			sandbox(t)
			dir := picaRouteFieldsFixture(t)
			path := filepath.Join(dir, "index.js")
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			fields := ""
			if declared {
				fields = `routeFields: {},`
			}
			source := string(b) + `
export const FieldsHook = async () => ({
  models() { return {"fake-1": {name: "Fake 1", id: "api-one", former: ["old-one"], ` + fields + `}} },
})
`
			if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if _, err := Add(ctx, dir); err != nil {
				t.Fatal(err)
			}
			if _, err := APIKey(ctx, "fakeco", 0, map[string]string{"key": "k", "secret": "s"}, "k", NewAccount); err != nil {
				t.Fatal(err)
			}
			ps, err := Providers(ctx)
			if err != nil || len(ps) != 1 || len(ps[0].Models) != 1 {
				t.Fatalf("Providers = %+v, %v", ps, err)
			}
			got := ps[0].Models[0].RouteFields
			_, has := got[""]
			if declared {
				if len(got) != 0 || has {
					t.Fatalf("hook's empty routeFields kept config fields: %#v", got)
				}
			} else if !has || len(got[""]) == 0 {
				t.Fatalf("hook without routeFields lost config fields: %#v", got)
			}
		})
	}
}
