package sessions

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// TestCCUsageDecodedAsJSONUnmarshal holds the in-place usage decoder to
// json.Unmarshal: the same fields, or the same refusal, for each shape a
// usage object can take, and for objects made at random from them.
func TestCCUsageDecodedAsJSONUnmarshal(t *testing.T) {
	cases := []string{
		`{"input_tokens":3,"cache_creation_input_tokens":1200,"cache_read_input_tokens":45000,"cache_creation":{"ephemeral_5m_input_tokens":200,"ephemeral_1h_input_tokens":1000},"output_tokens":512,"service_tier":"standard","server_tool_use":{"web_search_requests":0}}`,
		`{}`, `{"input_tokens":null}`, `{"cache_creation":null}`, `{"cache_creation":{}}`,
		`{"Input_Tokens":5}`, `{"INPUT_TOKENS":5,"input_tokens":6}`, `{"cache_creation":{"Ephemeral_1h_input_tokens":4}}`,
		`{"input_tokens":1.5}`, `{"input_tokens":1e3}`, `{"input_tokens":"5"}`, `{"input_tokens":true}`,
		`{"input_tokens":-7}`, `{"input_tokens":99999999999999999999}`, `{"input_tokens":1,"input_tokens":2}`,
		`{"cache_creation":{"ephemeral_5m_input_tokens":1},"cache_creation":{"ephemeral_1h_input_tokens":2}}`,
		`{"cache_creation":{"ephemeral_5m_input_tokens":1},"cache_creation":null}`,
		`{"cache_creation":[1]}`, `{"cache_creation":5}`, `{"cache_creation":{"ephemeral_5m_input_tokens":"x"}}`,
		`{"input\u005ftokens":9}`, `{"x":{"input_tokens":4},"output_tokens":2}`, `{"input_tokens":3,}`, `{"input_tokens":3`,
		`{"input_tokens":0, "output_tokens" : 4 }`, `{"ſerver":1,"output_toKens":3}`, `[]`, `null`, ``,
	}
	r := rand.New(rand.NewSource(1))
	keys := []string{"input_tokens", "output_tokens", "cache_read_input_tokens", "cache_creation_input_tokens", "cache_creation", "Output_tokens", "service_tier", "x"}
	vals := []string{"0", "1", "123456", "-1", "null", "1.0", `"s"`, "true", `{"ephemeral_5m_input_tokens":7}`, `{"ephemeral_1h_input_tokens":8,"z":1}`, "[]"}
	for range 3000 {
		var parts []string
		for range r.Intn(6) {
			parts = append(parts, fmt.Sprintf("%q:%s", keys[r.Intn(len(keys))], vals[r.Intn(len(vals))]))
		}
		cases = append(cases, "{"+strings.Join(parts, ",")+"}")
	}
	for _, c := range cases {
		var want, got ccUsageFields
		werr := json.Unmarshal([]byte(c), &want)
		gerr := ccDecodeUsage([]byte(c), &got)
		if (werr == nil) != (gerr == nil) {
			t.Fatalf("%s: json.Unmarshal %v, own %v", c, werr, gerr)
		}
		if werr != nil {
			continue
		}
		w, _ := json.Marshal(want)
		g, _ := json.Marshal(got)
		if string(w) != string(g) {
			t.Fatalf("%s:\n got %s\nwant %s", c, g, w)
		}
	}
}

// TestCCUsageReadInPlace: a reply's usage, as Claude Code writes it, is
// read without an allocation.
func TestCCUsageReadInPlace(t *testing.T) {
	b := []byte(`{"input_tokens":3,"cache_creation_input_tokens":1200,"cache_read_input_tokens":45000,"cache_creation":{"ephemeral_5m_input_tokens":200,"ephemeral_1h_input_tokens":1000},"output_tokens":512,"service_tier":"standard"}`)
	var u ccUsageFields
	if _, ok := ccUsageInPlace(b); !ok {
		t.Fatal("Claude Code's usage was left to json.Unmarshal")
	}
	n := testing.AllocsPerRun(100, func() { ccDecodeUsage(b, &u) })
	// the cache_creation it points at
	if n > 1 {
		t.Fatalf("a usage read made %v allocations, want at most 1", n)
	}
	if u.Input != 3 || u.Output != 512 || u.CacheRead != 45000 || u.CacheWrite != 1200 || u.Creation == nil || u.Creation.Ephemeral1h != 1000 {
		t.Fatalf("%+v %+v", u, u.Creation)
	}
}
