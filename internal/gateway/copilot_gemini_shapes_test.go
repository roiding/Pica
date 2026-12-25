package gateway

import (
	"encoding/json"
	"testing"
)

// Antigravity's cut-down schema had the same array-level enum: Google takes
// enum on a string, so it belongs to the items.
func TestAntigravitySchemaArrayEnumMovesToItems(t *testing.T) {
	var got struct {
		Properties map[string]struct {
			Enum  []string `json:"enum"`
			Items struct {
				Type string   `json:"type"`
				Enum []string `json:"enum"`
			} `json:"items"`
		} `json:"properties"`
	}
	in := `{"type":"object","properties":{"v":{"type":"array","enum":["a","b"],"items":{"type":"string"}}}}`
	if err := json.Unmarshal(plainSchema(json.RawMessage(in)), &got); err != nil {
		t.Fatal(err)
	}
	v := got.Properties["v"]
	if len(v.Enum) != 0 || len(v.Items.Enum) != 2 {
		t.Errorf("%+v", v)
	}
}
