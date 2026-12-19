package sessions

import "testing"

// A count that isn't a number loses only itself, not the reply's line.
func TestQoderCreditsOfAnotherType(t *testing.T) {
	var l ccCall
	if err := ccDecode([]byte(`{"type":"assistant","timestamp":"2026-11-15T08:12:05.871Z","message":{"id":"m","model":"auto","content":[],"usage":{"input_tokens":3,"credits":"0.4"}}}`), &l); err != nil {
		t.Fatal(err)
	}
	if l.Message.Usage == nil || l.Message.Usage.Input != 3 || l.Message.Usage.Credits.Set {
		t.Fatalf("%+v", l.Message.Usage)
	}
}
