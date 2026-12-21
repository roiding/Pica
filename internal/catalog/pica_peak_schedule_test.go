package catalog

import (
	"testing"
	"time"
)

func TestPicaPeakScheduleParse(t *testing.T) {
	valid := []byte(`{"multiplier":2,"windows":[{"days":["mon","tue","wed","thu","fri"],"start":"01:00","end":"04:00"}]}`)
	s := ParsePeakSchedule(valid)
	if s == nil || s.Multiplier != 2 || s.Timezone != "" || len(s.Windows) != 1 {
		t.Fatalf("minimal schedule = %+v", s)
	}
	if got := s.Windows[0]; got.Start != "01:00" || got.End != "04:00" || len(got.Days) != 5 {
		t.Fatalf("minimal window = %+v", got)
	}

	normalized := ParsePeakSchedule([]byte(`{
	  "multiplier": 3,
	  "timezone": " Asia/Shanghai ",
	  "windows": [{"days": ["MON", " mon ", "tue"], "start": " 14:00 ", "end": "18:00"}],
	  "excludeDates": ["2026-10-05", "2026-10-05"]
	}`))
	if normalized == nil {
		t.Fatal("normalized schedule rejected")
	}
	if normalized.Timezone != "Asia/Shanghai" || normalized.Windows[0].Days[0] != "mon" || len(normalized.Windows[0].Days) != 2 ||
		normalized.Windows[0].Start != "14:00" || len(normalized.ExcludeDates) != 1 {
		t.Fatalf("normalized schedule = %+v", normalized)
	}

	win := `{"days":["mon"],"start":"01:00","end":"04:00"}`
	for name, raw := range map[string]string{
		"null":              `null`,
		"empty":             `{}`,
		"unknown top":       `{"multiplier":2,"windows":[` + win + `],"unexpected":true}`,
		"unknown window":    `{"multiplier":2,"windows":[{"days":["mon"],"start":"01:00","end":"04:00","x":1}]}`,
		"missing windows":   `{"multiplier":2}`,
		"missing fields":    `{"multiplier":2,"windows":[{"days":["mon"],"start":"01:00"}]}`,
		"string multiplier": `{"multiplier":"2","windows":[` + win + `]}`,
		"one multiplier":    `{"multiplier":1,"windows":[` + win + `]}`,
		"high multiplier":   `{"multiplier":1001,"windows":[` + win + `]}`,
		"bad timezone":      `{"multiplier":2,"timezone":"Local","windows":[` + win + `]}`,
		"offset timezone":   `{"multiplier":2,"timezone":"UTC+8","windows":[` + win + `]}`,
		"unknown timezone":  `{"multiplier":2,"timezone":"Mars/Olympus","windows":[` + win + `]}`,
		"no windows":        `{"multiplier":2,"windows":[]}`,
		"no days":           `{"multiplier":2,"windows":[{"days":[],"start":"01:00","end":"04:00"}]}`,
		"bad day":           `{"multiplier":2,"windows":[{"days":["monday"],"start":"01:00","end":"04:00"}]}`,
		"bad start":         `{"multiplier":2,"windows":[{"days":["mon"],"start":"1:00","end":"04:00"}]}`,
		"24 hour":           `{"multiplier":2,"windows":[{"days":["mon"],"start":"01:00","end":"24:00"}]}`,
		"bad minute":        `{"multiplier":2,"windows":[{"days":["mon"],"start":"01:60","end":"04:00"}]}`,
		"equal clock":       `{"multiplier":2,"windows":[{"days":["mon"],"start":"04:00","end":"04:00"}]}`,
		"backwards clock":   `{"multiplier":2,"windows":[{"days":["mon"],"start":"04:00","end":"01:00"}]}`,
		"bad date":          `{"multiplier":2,"windows":[` + win + `],"excludeDates":["2026-02-30"]}`,
		"short date":        `{"multiplier":2,"windows":[` + win + `],"excludeDates":["2026-1-1"]}`,
		"trailing json":     `{"multiplier":2,"windows":[` + win + `]} {}`,
	} {
		if got := ParsePeakSchedule([]byte(raw)); got != nil {
			t.Errorf("%s: parsed %+v, want nil", name, got)
		}
	}
}

func TestPicaPeakScheduleAtAndPrice(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	s := &PeakSchedule{
		Multiplier: 3,
		Timezone:   "Asia/Shanghai",
		Windows: []PeakWindow{{
			Days:  []string{"mon", "tue", "wed", "thu", "fri"},
			Start: "14:00",
			End:   "18:00",
		}},
		ExcludeDates: []string{"2026-12-10"},
	}
	at := func(day, hour, minute int) time.Time {
		return time.Date(2026, 12, day, hour, minute, 0, 0, time.UTC)
	}
	// 06:30 UTC is 14:30 in Shanghai; 2026-12-10 is excluded.
	if s.At(at(10, 6, 30)) {
		t.Fatal("excluded date counted as peak")
	}
	if !s.At(at(17, 6, 30)) {
		t.Fatal("weekday afternoon not peak")
	}
	if s.At(at(17, 10, 0)) {
		t.Fatal("end time counted as peak")
	}
	if s.At(at(17, 5, 59)) {
		t.Fatal("before start counted as peak")
	}
	if s.At(at(19, 6, 30)) {
		t.Fatal("Saturday counted as peak")
	}
	if s.At(time.Time{}) {
		t.Fatal("zero time counted as peak")
	}
	// An omitted timezone means UTC.
	utc := &PeakSchedule{Multiplier: 2, Windows: []PeakWindow{{Days: []string{"mon"}, Start: "01:00", End: "04:00"}}}
	mon := time.Date(2026, 12, 14, 1, 0, 0, 0, time.UTC)
	if !utc.At(mon) || utc.At(mon.Add(3*time.Hour)) || utc.At(mon.Add(-time.Minute)) {
		t.Fatal("UTC window boundaries wrong")
	}

	price := Price{Input: 1, Output: 2, PeakSchedule: s}
	peak := price.In(at(17, 6, 30))
	if peak.Input != 3 || peak.Output != 6 || peak.Peak != "" || peak.PeakSchedule != nil {
		t.Fatalf("peak price = %+v", peak)
	}
	off := price.In(at(17, 10, 0))
	if off.Input != 1 || off.Output != 2 || off.PeakSchedule != nil {
		t.Fatalf("off-peak price = %+v", off)
	}
	if got := price.AtPeak(); got.Input != 3 || got.Output != 6 {
		t.Fatalf("AtPeak = %+v", got)
	}
	if invalid := (Price{Input: 1, PeakSchedule: &PeakSchedule{Multiplier: 0}}).AtPeak(); invalid.Input != 1 || invalid.PeakSchedule != nil {
		t.Fatalf("invalid AtPeak = %+v", invalid)
	}
	if doubled := price.Times(2); doubled.Input != 2 || doubled.PeakSchedule == nil || doubled.PeakSchedule.Multiplier != 3 {
		t.Fatalf("Times = %+v", doubled)
	}
	if price.Same(Price{Input: 1, Output: 2}) {
		t.Fatal("prices with and without peak schedule compare same")
	}
	if !price.Same(Price{Input: 1, Output: 2, PeakSchedule: s.Normalized()}) {
		t.Fatal("same schedule compares different")
	}
	tiered := Price{Input: 1, Output: 2, Tiers: []Tier{{Above: 100, Input: 4, Output: 8}}, PeakSchedule: s}
	if flat := tiered.At(200); flat.Input != 4 || flat.PeakSchedule == nil || flat.PeakSchedule.Multiplier != 3 {
		t.Fatalf("tier price dropped schedule: %+v", flat)
	}
	if !price.sane() {
		t.Fatal("valid peak schedule marked insane")
	}
	if (Price{Input: 1, PeakSchedule: &PeakSchedule{Multiplier: 0}}).sane() {
		t.Fatal("invalid peak schedule marked sane")
	}
	if end := s.End(at(17, 6, 30)); !end.Equal(time.Date(2026, 12, 17, 18, 0, 0, 0, shanghai)) {
		t.Fatalf("End = %v", end)
	}
	if end := s.End(at(10, 6, 30)); !end.IsZero() {
		t.Fatalf("excluded End = %v", end)
	}
}
