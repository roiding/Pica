package usage

import (
	"math"
	"testing"
	"time"
)

// within is a 2% histogram bin's room: a median is the middle of its bin.
func within(got, want float64) bool { return math.Abs(got-want) <= 0.02*want }

// A sum's speed is the median of its replies' own decode windows, not their
// tokens over their summed time. A few replies stalled mid-stream don't pull
// hundreds that streamed. The summary, ledger sums, Breakdown, the ranking's
// merge and a chart's parts tell the same figure.
func TestGroupSpeedIsTheMedianOfItsReplies(t *testing.T) {
	now := time.Date(2026, 11, 20, 15, 30, 0, 0, time.UTC)
	at := now.Add(-time.Hour)
	var rows []Row
	// Through the gateway: 500 replies at 100 tok/s and 20 that stalled for
	// ten minutes. Every row has the timings the gateway recorded.
	var recs []Record
	for i := 0; i < 520; i++ {
		ms := int64(11000)
		if i >= 500 {
			ms = 601000
		}
		recs = append(recs, Record{Time: at, Agent: "claude", Provider: "anthropic", Model: "fable-5-2", Output: 1000, Millis: ms, TTFT: 1000, Status: 200})
	}
	for _, r := range recs {
		rows = append(rows, Row{Record: r})
	}
	var sum Totals
	for _, r := range rows {
		sum.addRow(r)
	}
	if sum.FloorN != 0 || sum.DecodeN != 520 {
		t.Fatalf("%d floors, %d measured; want 0, 520", sum.FloorN, sum.DecodeN)
	}
	if s := sum.Speed(); !within(s, 100) {
		t.Errorf("speed %v tok/s, want 100", s)
	}
	m := summarize(Today, now, recs).Models[0]
	if s := m.Speed(); !within(s, 100) {
		t.Errorf("summary: %v tok/s, want 100", s)
	}
	g := Breakdown(rows, "model")[0]
	if g.Speed() != sum.Speed() {
		t.Errorf("breakdown: %v, sum %v", g.Speed(), sum.Speed())
	}
	// two halves added up are the median of all their replies, and adding
	// leaves each half as it was
	var a, b Totals
	for i, r := range rows {
		if i%2 == 0 {
			a.addRow(r)
		} else {
			b.addRow(r)
		}
	}
	ab := a
	ab.plus(&b)
	if ab.Speed() != sum.Speed() {
		t.Errorf("halves added: %v, want %v", ab.Speed(), sum.Speed())
	}
	ab.addRow(rows[len(rows)-1])
	if a.Rates.Speed.total()+b.Rates.Speed.total() != 520 {
		t.Errorf("adding changed a half's speed count")
	}
	// a chart's point tells the same speed as the row
	_, pts := ledgerSeriesAt(Today, rows, now)
	var p Part
	for _, pt := range pts {
		if q, ok := pt.By["model"]["fable-5-2"]; ok {
			p = q
		}
	}
	if !within(p.TPS, 100) || p.speeds != nil {
		t.Errorf("chart part: %v tok/s, want 100", p.TPS)
	}
	// none counted tells none
	if (Totals{}).Speed() != 0 || (Totals{}).Floor() != 0 {
		t.Error("nothing timed")
	}
}
