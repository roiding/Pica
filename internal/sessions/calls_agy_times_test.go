package sessions

import (
	"encoding/binary"
	"testing"
)

// A step whose call hasn't finished, or whose times are out of order, has
// none.
func TestStepTimesUnknown(t *testing.T) {
	ts := func(field uint64, sec int64) []byte {
		in := appendVarintField(nil, 1, uint64(sec))
		return appendBytesField(nil, field, in)
	}
	for name, b := range map[string][]byte{
		"no end":           append(ts(1, 100), ts(6, 101)...),
		"end before start": append(append(ts(1, 100), ts(6, 101)...), ts(7, 99)...),
		"no start":         append(ts(6, 101), ts(7, 102)...),
	} {
		if got := stepTimesOf(b); got != (stepTimes{}) {
			t.Errorf("%s: %+v, want none", name, got)
		}
	}
	// a first content after the end is not known; the duration is
	b := append(append(ts(1, 100), ts(6, 103)...), ts(7, 102)...)
	if got := stepTimesOf(b); got != (stepTimes{millis: 2000}) {
		t.Errorf("first after end: %+v, want 2000ms and no ttft", got)
	}
}

func appendVarintField(b []byte, field, v uint64) []byte {
	return binary.AppendUvarint(binary.AppendUvarint(b, field<<3), v)
}

func appendBytesField(b []byte, field uint64, d []byte) []byte {
	b = binary.AppendUvarint(b, field<<3|2)
	return append(binary.AppendUvarint(b, uint64(len(d))), d...)
}
