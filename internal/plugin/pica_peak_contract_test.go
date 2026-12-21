package plugin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/settings"
)

// A model row's optional peak metadata is validated strictly, and bad or
// unknown peak data is dropped without failing the rest of the model.
func TestPicaPeakModelJSONContract(t *testing.T) {
	var valid Model
	raw := `{"id":"m","name":"M","cost":{"input":1,"output":2},"peak":{"multiplier":2,"timezone":"UTC","windows":[{"days":["mon","tue"],"start":"01:00","end":"04:00"}],"excludeDates":["2026-10-05"]}}`
	if err := json.Unmarshal([]byte(raw), &valid); err != nil {
		t.Fatal(err)
	}
	if valid.ID != "m" || valid.Name != "M" || valid.Peak == nil || valid.Peak.Multiplier != 2 ||
		valid.Peak.Timezone != "UTC" || len(valid.Peak.Windows) != 1 || len(valid.Peak.ExcludeDates) != 1 {
		t.Fatalf("valid model = %+v, peak = %+v", valid, valid.Peak)
	}
	encoded, err := json.Marshal(valid)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"peak":`) {
		t.Fatalf("valid peak not written: %s", encoded)
	}

	win := `{"days":["mon"],"start":"01:00","end":"04:00"}`
	for _, c := range []struct {
		name string
		peak string
	}{
		{"null", `null`},
		{"string", `"peak"`},
		{"unknown top", `{"multiplier":2,"windows":[` + win + `],"x":true}`},
		{"unknown window", `{"multiplier":2,"windows":[{"days":["mon"],"start":"01:00","end":"04:00","x":1}]}`},
		{"wrong multiplier", `{"multiplier":"2","windows":[` + win + `]}`},
		{"low multiplier", `{"multiplier":1,"windows":[` + win + `]}`},
		{"bad timezone", `{"multiplier":2,"timezone":"Local","windows":[` + win + `]}`},
		{"unknown timezone", `{"multiplier":2,"timezone":"Mars/Olympus","windows":[` + win + `]}`},
		{"empty windows", `{"multiplier":2,"windows":[]}`},
		{"bad day", `{"multiplier":2,"windows":[{"days":["monday"],"start":"01:00","end":"04:00"}]}`},
		{"backwards", `{"multiplier":2,"windows":[{"days":["mon"],"start":"04:00","end":"01:00"}]}`},
		{"bad date", `{"multiplier":2,"windows":[` + win + `],"excludeDates":["2026-02-30"]}`},
	} {
		var m Model
		if err := json.Unmarshal([]byte(`{"id":"m","name":"M","peak":`+c.peak+`}`), &m); err != nil {
			t.Fatalf("%s: invalid peak failed the whole model: %v", c.name, err)
		}
		if m.ID != "m" || m.Name != "M" || m.Peak != nil {
			t.Fatalf("%s: model = %+v, want other fields kept and peak nil", c.name, m)
		}
	}

	without, err := json.Marshal(Model{ID: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(without), `"peak"`) {
		t.Fatalf("model without peak gained one: %s", without)
	}
}

func picaPeakFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{
  "name": "pica-peak-pricing",
  "version": "1.0.0",
  "type": "module",
  "magpie": {"provider": "./index.js"}
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	const source = `
export const PeakPlugin = async () => {
  return {
    auth: {
      provider: "peakco",
      methods: [{type: "api", label: "API key", async authorize(inputs) { return {type: "api", key: inputs.key} }}],
    },
    config(cfg) {
      cfg.provider.peakco = {
        name: "PeakCo",
        api: "https://example.test",
        models: {
          "peak-ok": {
            name: "Peak OK",
            cost: {input: 1, output: 2},
            peak: {
              multiplier: 2,
              timezone: "UTC",
              windows: [{days: ["mon", "tue", "wed", "thu", "fri"], start: "01:00", end: "04:00"}],
              excludeDates: ["2026-10-05"],
            },
          },
          "peak-bad": {
            name: "Peak Bad",
            cost: {input: 1, output: 2},
            peak: {multiplier: 2, windows: [{days: ["mon"], start: "01:00", end: "04:00"}], mystery: true},
          },
          "peak-absent": {name: "Peak Absent", cost: {input: 1, output: 2}},
        },
      };
    },
    provider: {
      id: "peakco",
      async models(p) {
        p.models["peak-hook"] = {
          id: "peak-hook",
          name: "Peak Hook",
          cost: {input: 1, output: 2},
          peak: {
            multiplier: 4,
            timezone: "Asia/Shanghai",
            windows: [{days: ["sat"], start: "10:00", end: "12:00"}],
          },
        };
        return p.models;
      },
    },
  };
}
`
	if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPicaPeakHostToProvider(t *testing.T) {
	sandbox(t)
	dir := picaPeakFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := Add(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := APIKey(ctx, "peakco", 0, map[string]string{"key": "key-one"}, "key-one", NewAccount); err != nil {
		t.Fatal(err)
	}
	ps, err := Providers(ctx)
	if err != nil || len(ps) != 1 {
		t.Fatalf("Providers = %+v, %v", ps, err)
	}
	byID := map[string]Model{}
	for _, m := range ps[0].Models {
		byID[m.ID] = m
	}
	if got := byID["peak-ok"].Peak; got == nil || got.Multiplier != 2 || got.Timezone != "UTC" || len(got.Windows) != 1 || len(got.ExcludeDates) != 1 {
		t.Fatalf("peak-ok = %+v", got)
	}
	if got := byID["peak-bad"].Peak; got != nil {
		t.Fatalf("peak-bad = %+v, want nil", got)
	}
	if got := byID["peak-absent"].Peak; got != nil {
		t.Fatalf("peak-absent = %+v, want nil", got)
	}
	if got := byID["peak-hook"].Peak; got == nil || got.Multiplier != 4 || got.Timezone != "Asia/Shanghai" || len(got.Windows) != 1 {
		t.Fatalf("peak-hook = %+v", got)
	}

	if err := os.MkdirAll(settings.Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	cached := Cached()
	if len(cached) != 1 {
		t.Fatalf("Cached = %+v", cached)
	}
	for _, m := range cached[0].Models {
		switch m.ID {
		case "peak-ok":
			if m.Peak == nil || m.Peak.Multiplier != 2 {
				t.Fatalf("cached peak-ok = %+v", m.Peak)
			}
		case "peak-bad", "peak-absent":
			if m.Peak != nil {
				t.Fatalf("cached %s = %+v, want nil", m.ID, m.Peak)
			}
		}
	}

	b, err := os.ReadFile(providersPath())
	if err != nil {
		t.Fatal(err)
	}
	var raw []struct {
		Models []map[string]any `json:"models"`
	}
	if err := json.Unmarshal(b, &raw); err != nil || len(raw) != 1 {
		t.Fatalf("saved providers = %s, %v", b, err)
	}
	for _, m := range raw[0].Models {
		id, _ := m["id"].(string)
		_, has := m["peak"]
		switch id {
		case "peak-ok", "peak-hook":
			if !has {
				t.Fatalf("saved %s lost peak: %s", id, b)
			}
		case "peak-bad", "peak-absent":
			if has {
				t.Fatalf("saved %s kept invalid or absent peak: %s", id, b)
			}
		}
	}
}

// An older plugin that publishes no peak data gets the same saved model JSON
// it always got: no peak key.
func TestPicaPeakOldPluginJSONUnchanged(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{
  "name": "pica-old-peak",
  "version": "1.0.0",
  "type": "module",
  "magpie": {"provider": "./index.js"}
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	const source = `
export const OldPlugin = async () => {
  return {
    auth: {
      provider: "oldpeak",
      methods: [{type: "api", label: "API key", async authorize(inputs) { return {type: "api", key: inputs.key} }}],
    },
    config(cfg) {
      cfg.provider.oldpeak = {name: "OldPeak", api: "https://example.test", models: {"old-1": {name: "Old 1", cost: {input: 1, output: 2}}}};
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
	if err != nil || len(ps) != 1 || len(ps[0].Models) != 1 {
		t.Fatalf("Providers = %+v, %v", ps, err)
	}
	if ps[0].Models[0].Peak != nil {
		t.Fatalf("old plugin model gained peak: %+v", ps[0].Models[0].Peak)
	}
	b, err := os.ReadFile(providersPath())
	if err != nil {
		t.Fatal(err)
	}
	var raw []struct {
		Models []map[string]any `json:"models"`
	}
	if err := json.Unmarshal(b, &raw); err != nil || len(raw) != 1 || len(raw[0].Models) != 1 {
		t.Fatalf("saved providers = %s, %v", b, err)
	}
	if _, has := raw[0].Models[0]["peak"]; has {
		t.Fatalf("old plugin's model JSON gained peak: %s", b)
	}
}
