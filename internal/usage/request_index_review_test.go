package usage

import (
	"fmt"
	"reflect"
	"testing"
	"time"
)

func TestPackedGatewayRetainsOversizedSnapshot(t *testing.T) {
	c := &rowChunk{}
	now := time.Now().Round(0)
	for i := 0; i < 180000; i++ {
		c.add(Row{Record: Record{Time: now.Add(time.Duration(i) * time.Second), Agent: "codex", Provider: "relay", Model: "m", Input: 10, RequestID: fmt.Sprint(i)}}, "", int64(i), false)
	}
	if c.Bytes <= 32<<20 {
		t.Fatal("fixture below old gateway eviction threshold")
	}
	packed := c.pack()
	if len(packed.Archive) == 0 || len(packed.Rows) != 0 || packed.dict != nil {
		t.Fatal("gateway snapshot was not compressed")
	}
	got := packed.unpack()
	if got == nil || len(got.Rows) != len(c.Rows) || !reflect.DeepEqual(got.row(160000), c.row(160000)) {
		t.Fatal("archive lost request metadata")
	}
	if len(packed.Rows) != 0 {
		t.Fatal("decoding mutated published snapshot")
	}
}

func TestRequestModelFilterExact(t *testing.T) {
	for _, m := range []string{"gpt-5", "gpt-5-mini", "gpt-5.1"} {
		r := Record{Model: m}
		if got := (Filter{Model: "gpt-5"}).keeps(r); got != (m == "gpt-5") {
			t.Fatal(m, got)
		}
		if !(Filter{Query: "gpt-5"}).keeps(r) {
			t.Fatal("free-text search changed")
		}
	}
}

func BenchmarkRequestSnapshot(b *testing.B) {
	c := &rowChunk{}
	now := time.Now().Round(0)
	for i := 0; i < 8000; i++ {
		c.add(Row{Record: Record{Time: now.Add(time.Duration(i) * time.Second), Agent: "codex", Provider: "relay", Model: "gpt-5", Session: "same", RequestID: fmt.Sprint(i), Input: 12000, Output: 100}}, "", int64(i), false)
	}
	c.Bytes -= int64(32 * len(c.Strings))
	c.dict = nil
	compressed := c.pack()
	b.ReportMetric(float64(c.Bytes), "raw-bytes")
	b.ReportMetric(float64(compressed.Bytes), "compressed-bytes")
	b.Run("encode", func(b *testing.B) {
		b.ReportMetric(float64(c.Bytes), "raw-bytes")
		b.ReportMetric(float64(compressed.Bytes), "compressed-bytes")
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = c.pack()
		}
	})
	b.Run("decode", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if got := compressed.unpack(); len(got.Rows) != 8000 {
				b.Fatal("rows lost")
			}
		}
	})
}
