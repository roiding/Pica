package usage

import (
	"sync"
	"testing"
	"time"
)

// The heatmap's year and the whole history's page pair the same chunks
// once between them: on a cold start each paired every row of them, the
// heatmap's the third pairing of all of them and the last of the
// footprint's peaks (#2278). Only the heatmap's recent days are paired
// again for it.
func TestHeatmapPairsAsAllDoes(t *testing.T) {
	pairAtOnce(t)
	for _, heatFirst := range []bool{false, true} {
		name := "page first"
		if heatFirst {
			name = "heatmap first"
		}
		t.Run(name, func(t *testing.T) {
			pageHome(t)
			settleLogClock(t)
			holdClock(t, time.Date(2026, 9, 30, 12, 0, 0, 0, time.Local))
			historyLog(t, 400)
			var h Heatmap
			if heatFirst {
				h = HeatmapOf(Filter{})
				QueryPage(All, Filter{}, 0, 1)
			} else {
				QueryPage(All, Filter{}, 0, 1)
				h = HeatmapOf(Filter{})
			}
			calls := 0
			for _, d := range h.Days {
				calls += d.Calls
			}
			if calls != 400 {
				t.Fatalf("the heatmap counted %d calls, want 400", calls)
			}
		})
	}
}

// Big builds that began together take the pairing the one before them
// made while they waited their turn (holdBigBuild): each took the memo
// when it began, found none, and a cold start paired the whole history
// once for each of them (#2278).
func TestBigBuildsBegunTogetherPairOnce(t *testing.T) {
	pairAtOnce(t)
	pageHome(t)
	settleLogClock(t)
	holdClock(t, time.Date(2026, 9, 30, 12, 0, 0, 0, time.Local))
	historyLog(t, 400)
	rows := bigBuildRows
	bigBuildRows = 1
	t.Cleanup(func() { bigBuildRows = rows })
	// both have read their rows before either pairs them
	var began sync.WaitGroup
	began.Add(2)
	building = func() {
		began.Done()
		began.Wait()
	}
	t.Cleanup(func() { building = nil })
	var wg sync.WaitGroup
	wg.Go(func() { QueryPage(All, Filter{}, 0, 50) })
	wg.Go(func() { HeatmapOf(Filter{}) })
	wg.Wait()
}
