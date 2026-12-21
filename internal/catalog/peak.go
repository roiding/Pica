package catalog

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	_ "time/tzdata" // every zone, Windows' too
)

// Peak names the hours a list price is the off-peak price of: a call made
// in them is billed at PeakFactor times it. DeepSeek bills its models at
// half price off-peak, and models.dev lists that half as the price, with a
// multiplier for the peak hours its api.json leaves out
// (providers/deepseek/models/deepseek-flash.toml: "Base prices below are
// off-peak; the multiplier doubles them at peak"). Empty: the price holds
// at every hour.
type Peak string

const (
	// PeakDeepSeek is DeepSeek's own: 01:00 to 04:00 and 06:00 to 10:00
	// UTC, Monday to Friday, never on a Chinese public holiday
	// (https://api-docs.deepseek.com/quick_start/pricing)
	PeakDeepSeek Peak = "deepseek"
	// PeakWeekdays is the same hours on every weekday, holidays too: what
	// Command Code (https://commandcode.ai/docs/resources/pricing-limits)
	// and OpenCode Go (https://opencode.ai/docs/go) bill DeepSeek's models
	// at, neither of which names a holiday
	PeakWeekdays Peak = "weekdays"
	// PeakOllama is Ollama Cloud's: 12:00 to 18:00 UTC, Monday to Friday
	// (https://ollama.com/pricing: off-peak outside 12:00 and 18:00 UTC on
	// weekdays, and all of Saturday and Sunday), where its
	// off-peak rows are half its peak ones and models.dev lists the
	// off-peak row as the price. It names no holiday.
	PeakOllama Peak = "ollama"
)

// Peaks are every Peak a price can carry, but none.
var Peaks = []Peak{PeakDeepSeek, PeakWeekdays, PeakOllama}

// PeakFactor is what a call in the peak hours costs, times the off-peak
// list price: DeepSeek's off-peak rates are half its peak rates, and so
// are Ollama Cloud's.
const PeakFactor = 2

// At is whether a call made at t is in the peak hours. A zero time, a
// call whose time isn't known, is not.
func (k Peak) At(t time.Time) bool {
	if k == "" || t.IsZero() {
		return false
	}
	u := t.UTC()
	if wd := u.Weekday(); wd == time.Saturday || wd == time.Sunday {
		return false
	}
	h := u.Hour()
	if k == PeakOllama {
		return h >= 12 && h < 18
	}
	if !(h >= 1 && h < 4 || h >= 6 && h < 10) {
		return false
	}
	// the peak hours are 09:00 to 18:00 in China, so a holiday's date is
	// the same in UTC
	return k != PeakDeepSeek || !cnHoliday(u)
}

// PeakWindow is one span of a plugin-published peak-hour schedule, in the
// schedule's timezone. Days are short weekday names ("mon" to "sun"), and
// Start and End are HH:MM: Start is inclusive, End is exclusive, and a
// window does not cross midnight.
type PeakWindow struct {
	Days  []string `json:"days"`
	Start string   `json:"start"`
	End   string   `json:"end"`
}

// PeakSchedule is a provider plugin's explicit peak-hour metadata for one
// model: a call made inside Windows, except on ExcludeDates, costs
// Multiplier times the model's off-peak list price. Timezone is an IANA
// name or "UTC"; empty means UTC. The core validates and applies this data;
// it never infers a plugin's peak hours from a vendor, URL or model id.
type PeakSchedule struct {
	Multiplier   float64      `json:"multiplier"`
	Timezone     string       `json:"timezone,omitempty"`
	Windows      []PeakWindow `json:"windows"`
	ExcludeDates []string     `json:"excludeDates,omitempty"`
}

type peakScheduleWire struct {
	Multiplier   *float64          `json:"multiplier"`
	Timezone     *string           `json:"timezone"`
	Windows      *[]peakWindowWire `json:"windows"`
	ExcludeDates *[]string         `json:"excludeDates"`
}

type peakWindowWire struct {
	Days  *[]string `json:"days"`
	Start *string   `json:"start"`
	End   *string   `json:"end"`
}

// ParsePeakSchedule reads a plugin's peak metadata strictly: every key must
// be known, every field valid. It returns a normalized schedule, or nil for
// absent, malformed or unknown data so one bad model cannot break a provider
// list.
func ParsePeakSchedule(b []byte) *PeakSchedule {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var w peakScheduleWire
	if err := dec.Decode(&w); err != nil {
		return nil
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		return nil
	}
	if w.Multiplier == nil || w.Windows == nil {
		return nil
	}
	s := &PeakSchedule{Multiplier: *w.Multiplier}
	if w.Timezone != nil {
		s.Timezone = strings.TrimSpace(*w.Timezone)
	}
	if w.ExcludeDates != nil {
		s.ExcludeDates = slices.Clone(*w.ExcludeDates)
	}
	for _, ww := range *w.Windows {
		if ww.Days == nil || ww.Start == nil || ww.End == nil {
			return nil
		}
		s.Windows = append(s.Windows, PeakWindow{
			Days:  slices.Clone(*ww.Days),
			Start: strings.TrimSpace(*ww.Start),
			End:   strings.TrimSpace(*ww.End),
		})
	}
	return s.Normalized()
}

// Valid reports whether s is a complete, well-formed peak schedule.
func (s *PeakSchedule) Valid() bool {
	_, ok := s.check()
	return ok
}

// Normalized returns a cleaned copy of s, or nil when s is not valid. Days
// are lower-case, duplicate days and dates are dropped, and whitespace around
// clock values is removed.
func (s *PeakSchedule) Normalized() *PeakSchedule {
	if _, ok := s.check(); !ok {
		return nil
	}
	out := &PeakSchedule{Multiplier: s.Multiplier, Timezone: strings.TrimSpace(s.Timezone)}
	for _, w := range s.Windows {
		days := make([]string, 0, len(w.Days))
		for _, d := range w.Days {
			d = strings.ToLower(strings.TrimSpace(d))
			if !slices.Contains(days, d) {
				days = append(days, d)
			}
		}
		out.Windows = append(out.Windows, PeakWindow{
			Days:  days,
			Start: strings.TrimSpace(w.Start),
			End:   strings.TrimSpace(w.End),
		})
	}
	for _, d := range s.ExcludeDates {
		if !slices.Contains(out.ExcludeDates, d) {
			out.ExcludeDates = append(out.ExcludeDates, d)
		}
	}
	return out
}

// At is whether a call made at t is inside s's peak hours. A zero time, or
// an invalid schedule, is not.
func (s *PeakSchedule) At(t time.Time) bool {
	if s == nil || t.IsZero() {
		return false
	}
	loc, ok := s.check()
	if !ok {
		return false
	}
	l := t.In(loc)
	if slices.Contains(s.ExcludeDates, l.Format("2006-01-02")) {
		return false
	}
	day := peakWeekdays[l.Weekday()]
	minute := l.Hour()*60 + l.Minute()
	for _, w := range s.Windows {
		if !slices.ContainsFunc(w.Days, func(d string) bool { return strings.EqualFold(strings.TrimSpace(d), day) }) {
			continue
		}
		start, ok1 := peakClock(w.Start)
		end, ok2 := peakClock(w.End)
		if ok1 && ok2 && minute >= start && minute < end {
			return true
		}
	}
	return false
}

// End is when the peak hours s has t in end: zero when t is in none. The
// clock is minute-grained, so an overlapping window extends the end.
func (s *PeakSchedule) End(t time.Time) time.Time {
	if t.IsZero() || !s.At(t) {
		return time.Time{}
	}
	end := t.Truncate(time.Minute)
	if !end.Equal(t) {
		end = end.Add(time.Minute)
	}
	for i := 0; i < 8*24*60 && s.At(end); i++ {
		end = end.Add(time.Minute)
	}
	if s.At(end) {
		return time.Time{}
	}
	return end
}

func (s *PeakSchedule) check() (*time.Location, bool) {
	if s == nil || math.IsNaN(s.Multiplier) || math.IsInf(s.Multiplier, 0) || s.Multiplier <= 1 || s.Multiplier > 1000 {
		return nil, false
	}
	loc, ok := peakLocation(s.Timezone)
	if !ok {
		return nil, false
	}
	if len(s.Windows) == 0 || len(s.Windows) > 16 {
		return nil, false
	}
	for _, w := range s.Windows {
		if len(w.Days) == 0 || len(w.Days) > 7 {
			return nil, false
		}
		for _, d := range w.Days {
			if !peakDay(strings.ToLower(strings.TrimSpace(d))) {
				return nil, false
			}
		}
		start, ok1 := peakClock(w.Start)
		end, ok2 := peakClock(w.End)
		if !ok1 || !ok2 || start >= end {
			return nil, false
		}
	}
	if len(s.ExcludeDates) > 1000 {
		return nil, false
	}
	for _, d := range s.ExcludeDates {
		if !peakDate(d) {
			return nil, false
		}
	}
	return loc, true
}

func (s *PeakSchedule) clone() *PeakSchedule {
	if s == nil {
		return nil
	}
	out := &PeakSchedule{Multiplier: s.Multiplier, Timezone: s.Timezone, ExcludeDates: slices.Clone(s.ExcludeDates)}
	for _, w := range s.Windows {
		out.Windows = append(out.Windows, PeakWindow{Days: slices.Clone(w.Days), Start: w.Start, End: w.End})
	}
	return out
}

// Equal reports whether s and q carry the same peak schedule.
func (s *PeakSchedule) Equal(q *PeakSchedule) bool {
	if s == nil || q == nil {
		return s == q
	}
	if s.Multiplier != q.Multiplier || s.Timezone != q.Timezone || !slices.Equal(s.ExcludeDates, q.ExcludeDates) || len(s.Windows) != len(q.Windows) {
		return false
	}
	for i := range s.Windows {
		if s.Windows[i].Start != q.Windows[i].Start || s.Windows[i].End != q.Windows[i].End || !slices.Equal(s.Windows[i].Days, q.Windows[i].Days) {
			return false
		}
	}
	return true
}

var peakWeekdays = [...]string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

func peakDay(d string) bool {
	switch d {
	case "sun", "mon", "tue", "wed", "thu", "fri", "sat":
		return true
	}
	return false
}

func peakClock(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if len(s) != 5 || s[2] != ':' {
		return 0, false
	}
	digits := func(a, b byte) (int, bool) {
		if a < '0' || a > '9' || b < '0' || b > '9' {
			return 0, false
		}
		return int(a-'0')*10 + int(b-'0'), true
	}
	h, ok1 := digits(s[0], s[1])
	m, ok2 := digits(s[3], s[4])
	if !ok1 || !ok2 || h > 23 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

func peakDate(s string) bool {
	if len(s) != 10 || s[4] != '-' || s[7] != '-' {
		return false
	}
	for i, c := range []byte(s) {
		if i == 4 || i == 7 {
			continue
		}
		if c < '0' || c > '9' {
			return false
		}
	}
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

var peakLocations sync.Map

func peakLocation(name string) (*time.Location, bool) {
	if name == "" || name == "UTC" {
		return time.UTC, true
	}
	if name == "Local" || strings.Contains(name, "..") || strings.Contains(name, "\\") || !strings.Contains(name, "/") || strings.HasPrefix(name, "/") {
		return nil, false
	}
	for _, r := range name {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '/' || r == '+' || r == '-') {
			return nil, false
		}
	}
	if l, ok := peakLocations.Load(name); ok {
		return l.(*time.Location), true
	}
	l, err := time.LoadLocation(name)
	if err != nil {
		return nil, false
	}
	l2, _ := peakLocations.LoadOrStore(name, l)
	return l2.(*time.Location), true
}

// PeakAt is whether a call made at t is in the price's peak hours: its
// plugin-published schedule when it has one, else its built-in Peak rule.
func (p Price) PeakAt(t time.Time) bool {
	if p.PeakSchedule != nil {
		return p.PeakSchedule.At(t)
	}
	return p.Peak.At(t)
}

// In is the price a call made at t is billed at: PeakFactor times this one
// in its peak hours, else this one. The price it gives holds at every hour.
func (p Price) In(t time.Time) Price {
	if !p.PeakAt(t) {
		p.Peak = ""
		p.PeakSchedule = nil
		return p
	}
	return p.AtPeak()
}

// AtPeak is the price a call made in p's peak hours is billed at:
// PeakFactor times p, holding at every hour. A price with no peak hours is
// itself. In gives it for a call whose time is known; a sum of calls of
// which some were made in the peak hours (the Sessions page's) prices
// those at it.
func (p Price) AtPeak() Price {
	multiplier := 0.0
	if p.PeakSchedule != nil {
		if !p.PeakSchedule.Valid() {
			p.PeakSchedule = nil
			p.Peak = ""
			return p
		}
		multiplier = p.PeakSchedule.Multiplier
	} else if p.Peak != "" {
		multiplier = PeakFactor
	}
	if multiplier == 0 {
		return p
	}
	p = p.Times(multiplier)
	p.Peak = ""
	p.PeakSchedule = nil
	return p
}

// cnHolidays are the days off of China's public holidays, as the State
// Council's notice for each year lists them (a weekend day inside a break
// is a day off already, and a weekend day worked in exchange stays a
// weekend day for DeepSeek, whose peak is Monday to Friday). It needs a
// year added each November, when the notice for the next year comes out:
// TestCNHolidaysCoverThisYear fails in a year it doesn't have. A year it
// doesn't have counts no holiday, so its weekdays are all at peak hours'
// price, the most a call could have cost.
var cnHolidays = map[int][]string{
	// 国务院办公厅关于2026年部分节假日安排的通知, 2025-11-04
	// (https://www.news.cn/politics/20251104/88bcffd88ae249e58c699b8772548e3d/c.html)
	2026: {
		"01-01", "01-02", "01-03", // 元旦
		"02-15", "02-16", "02-17", "02-18", "02-19", "02-20", "02-21", "02-22", "02-23", // 春节
		"04-04", "04-05", "04-06", // 清明节
		"05-01", "05-02", "05-03", "05-04", "05-05", // 劳动节
		"06-19", "06-20", "06-21", // 端午节
		"09-25", "09-26", "09-27", // 中秋节
		"10-01", "10-02", "10-03", "10-04", "10-05", "10-06", "10-07", // 国庆节
	},
}

// cnHoliday is whether t's date, in China, is a day off of a public holiday.
func cnHoliday(t time.Time) bool {
	d := t.In(chinaTime).Format("01-02")
	for _, h := range cnHolidays[t.In(chinaTime).Year()] {
		if h == d {
			return true
		}
	}
	return false
}

// chinaTime is China's time, UTC+8 all year: a fixed zone, so it doesn't
// depend on the system's zone database (Windows has none Go can read).
var chinaTime = time.FixedZone("CST", 8*60*60)
