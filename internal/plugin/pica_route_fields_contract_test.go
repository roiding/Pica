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
    provider: {
      id: "fakeco",
      models(p) {
        return {"fake-1": {...p.models["fake-1"], routeFields: fields}}
      },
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

// The provider config's routeFields, unlike the account's, survive a
// provider listing with no signed-in account or models hook. This checks
// the host-to-Go shape and the saved providers file, including a former
// model id; the models hook's own publication is covered by
// TestPicaRouteFieldsHostToProvider and TestPicaModelsHookRouteFieldsMissingAndEmpty.
func TestPicaConfigRouteFieldsReachProviderListing(t *testing.T) {
	sandbox(t)
	dir := picaRouteFieldsFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := Add(ctx, dir); err != nil {
		t.Fatal(err)
	}
	ps, err := Providers(ctx)
	if err != nil || len(ps) != 1 || len(ps[0].Models) != 1 {
		t.Fatalf("Providers = %+v, %v", ps, err)
	}
	wantModel := map[string]map[string]any{
		"":        {"model": "one", "nested": map[string]any{"b": true}},
		"api-one": {"modelAPI": "one"},
		"old-one": {"modelFormer": "one"},
	}
	if !reflect.DeepEqual(ps[0].Models[0].RouteFields, wantModel) {
		t.Fatalf("published model routeFields = %#v, want %#v", ps[0].Models[0].RouteFields, wantModel)
	}
	b, err := os.ReadFile(providersPath())
	if err != nil {
		t.Fatal(err)
	}
	var saved []struct {
		Models []struct {
			RouteFields map[string]map[string]any `json:"routeFields"`
		} `json:"models"`
	}
	if err := json.Unmarshal(b, &saved); err != nil || len(saved) != 1 || len(saved[0].Models) != 1 {
		t.Fatalf("saved providers = %s, %v", b, err)
	}
	if !reflect.DeepEqual(saved[0].Models[0].RouteFields, wantModel) {
		t.Fatalf("saved model routeFields = %#v, want %#v", saved[0].Models[0].RouteFields, wantModel)
	}
}

// An API key sign-in's type is canonical. An authorize result may replace
// the typed key with the key it returns; when it returns none, the typed
// one is kept. Its metadata is merged with the answers to the method's
// prompts, not used as a whole replacement, and its type and provider
// fields are consumed rather than saved as auth fields. A result's other
// fields still ride along.
func TestPicaAPIKeyResultCannotOverrideAuthShape(t *testing.T) {
	sandbox(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{
  "name": "pica-api-key-auth-shape",
  "version": "1.0.0",
  "type": "module",
  "magpie": {"provider": "./index.js"}
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	const source = `
export const APIKeyAuthShapePlugin = async () => ({
  auth: {
    provider: "fakeco",
    methods: [{
      type: "api",
      label: "API key",
      async authorize() {
        return {
          type: "oauth",
          provider: "other-provider",
          accountId: "kept",
          routeFields: {"": {accountTier: 3}},
          metadata: {email: "from-result@example.test"},
        }
      },
    }],
  },
  config(cfg) {
    cfg.provider.fakeco = {name: "FakeCo", api: "https://example.test", models: {"fake-1": {name: "Fake 1"}}}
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
	_, err := APIKey(ctx, "fakeco", 0, nil, "canonical-key", NewAccount)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(AuthPath())
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]map[string]any
	if err := json.Unmarshal(b, &saved); err != nil {
		t.Fatal(err)
	}
	got := saved["other-provider"]
	if got["type"] != "api" || got["key"] != "canonical-key" || got["accountId"] != "kept" || got["provider"] != nil {
		t.Fatalf("canonical auth fields were overwritten: %#v", got)
	}
	md, _ := got["metadata"].(map[string]any)
	if md["email"] != "from-result@example.test" {
		t.Fatalf("metadata was not kept: %#v", got)
	}
	routeFields, _ := got["routeFields"].(map[string]any)
	common, _ := routeFields[""].(map[string]any)
	if common["accountTier"] != float64(3) {
		t.Fatalf("account routeFields were not kept: %#v", got)
	}
}

// An authorize result's own key is kept when the user typed none.
func TestPicaAPIKeyResultKeyWhenTypedKeyIsEmpty(t *testing.T) {
	sandbox(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{
  "name": "pica-api-key-result-key",
  "version": "1.0.0",
  "type": "module",
  "magpie": {"provider": "./index.js"}
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	const source = `
export const APIKeyResultKeyPlugin = async () => ({
  auth: {
    provider: "fakeco",
    methods: [{
      type: "api",
      label: "API key",
      async authorize() { return {key: "result-key"} },
    }],
  },
  config(cfg) {
    cfg.provider.fakeco = {name: "FakeCo", api: "https://example.test", models: {"fake-1": {name: "Fake 1"}}}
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
	if _, err := APIKey(ctx, "fakeco", 0, nil, "", NewAccount); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(AuthPath())
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]map[string]any
	if err := json.Unmarshal(b, &saved); err != nil {
		t.Fatal(err)
	}
	if got := saved["fakeco"]; got["type"] != "api" || got["key"] != "result-key" {
		t.Fatalf("result key was not kept: %#v", got)
	}
}

// A model id that is also an alias name stays a model partition: its
// record is not consumed as a common field bag. Ordinary aliases keep
// their precedence when no model id names them.
func TestPicaRouteFieldsModelIDWinsOverAliasName(t *testing.T) {
	sandbox(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{
  "name": "pica-route-fields-model-alias",
  "version": "1.0.0",
  "type": "module",
  "magpie": {"provider": "./index.js"}
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	const source = `
export const AliasModelPlugin = async () => ({
  auth: {provider: "fakeco", methods: []},
  config(cfg) {
    cfg.provider.fakeco = {
      name: "FakeCo",
      api: "https://example.test",
      routeFields: {
        common: {common: "bag"},
        provider: {alias: "bag"},
        model: {alias: "model bag"},
      },
      models: {"fake-1": {
        name: "Fake 1",
        id: "provider",
        former: ["model"],
        routeFields: {
        common: {common: "model bag"},
          provider: {apiModel: "one"},
          model: {formerModel: "one"},
        },
      }},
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
	wantProvider := map[string]map[string]any{
		"":        {"common": "bag"},
		"provider": {"alias": "bag"},
		"model":    {"alias": "model bag"},
	}
	if !reflect.DeepEqual(ps[0].RouteFields, wantProvider) {
		t.Fatalf("provider routeFields = %#v, want %#v", ps[0].RouteFields, wantProvider)
	}
	wantModel := map[string]map[string]any{
		"":         {"common": "model bag"},
		"provider": {"apiModel": "one"},
		"model":    {"formerModel": "one"},
	}
	if !reflect.DeepEqual(ps[0].Models[0].RouteFields, wantModel) {
		t.Fatalf("model routeFields = %#v, want %#v", ps[0].Models[0].RouteFields, wantModel)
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
  provider: {
    id: "fakeco",
    models(p) {
      return {"fake-1": {...p.models["fake-1"], routeFields: {model: {modelTier: 4}}}}
    },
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
        provider: {winner: "provider provider", providerOnly: true},
      },
      models: {"fake-1": {name: "Fake 1", id: "api-one", routeFields: {
        common: {winner: "model common"},
        provider: {winner: "model provider", providerOnly: true},
        model: {winner: "model model", modelOnly: true},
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
  provider: {
    id: "fakeco",
    models(p) { return {"fake-1": {...p.models["fake-1"], ` + fields + `}} },
  },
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
