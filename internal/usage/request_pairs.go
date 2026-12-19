package usage

import "time"

// hintsKept is how many matchings a chunk's hints outlive the last that
// read them: the page, the Sessions pages and the ledger match chunks of
// their own.
const hintsKept = 8

// pairMemo keeps the window a pairing was made for. Work now has only two
// immutable sets of chunks, the gateway and other computers' days; there
// are no local session rows to pair or de-duplicate.
type pairMemo struct {
	since, until time.Time
}

// pairRows is pairRowsIn over p at now.
func pairRows(p Period, now time.Time, gateways, others []*rowChunk) *pairedRows {
	return pairRowsIn(p.Since(now), p.Until(now), gateways, others)
}

// pairRowsIn pairs the gateway and other-computer chunks from since to
// until. Pica has no local session rows to match, so the sets are only
// priced and joined; the caller's window is carried for its visits.
func pairRowsIn(since, until time.Time, gateways, others []*rowChunk) *pairedRows {
	priceStubs(gateways)
	all := make([]*rowChunk, 0, len(gateways)+len(others))
	all = append(all, gateways...)
	all = append(all, others...)
	return &pairedRows{all: all, since: since, until: until}
}

func pairSerials(sets ...[]*rowChunk) ([]uint64, bool) {
	var out []uint64
	unnamed := false
	for _, set := range sets {
		for _, c := range set {
			s := c.serial
			if s == 0 {
				if unnamed || len(c.Archive) != 0 {
					return nil, false
				}
				unnamed = true
				s = unnamedSerial(c)
			}
			out = append(out, s)
		}
		out = append(out, 0)
	}
	return out, true
}

func unnamedSerial(c *rowChunk) uint64 {
	h := mix(6, uint64(len(c.Rows)))
	for i := range c.Rows {
		h = mix(h, uint64(c.Rows[i].Order), uint64(c.Rows[i].Time().UnixNano()))
	}
	return h | 1
}

func pairRowsMemo(p Period, now time.Time, gateways, others []*rowChunk, old *pairMemo) (*pairedRows, *pairMemo) {
	priceStubs(gateways)
	since, until := p.Since(now), p.Until(now)
	if old != nil && old.since.Equal(since) && old.until.Equal(until) {
		return pairRowsIn(since, until, gateways, others), old
	}
	return pairRowsIn(since, until, gateways, others), &pairMemo{since: since, until: until}
}

// pairEvery is pairRows over every row of these chunks, visited from since
// on. What is counted is still limited to the caller's window.
func pairEvery(since, now time.Time, gateways, others []*rowChunk, cache *partCache) *pairedRows {
	ps, next := pairRowsMemo(All, now, gateways, others, cache.pairs)
	if next != cache.pairs {
		cache.pairsNext = next
	}
	ps.since = since
	return ps
}
