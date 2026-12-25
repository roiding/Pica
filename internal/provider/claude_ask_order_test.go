package provider

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// An ask that comes while a Claude reading is under way is answered by a
// new reading, even when the ask's clock reads no later than the reading's
// start: Windows' clock ticks every ~15ms, and a wall clock can be set back
// while a read runs (#1228). askOnSameTick asks, then stores the ask's time
// as of before, as such a clock would have read it.
func askOnSameTick(before time.Time) {
	AskClaudeUsage()
	claudeAsked.Store(before.UnixNano())
}
func TestClaudeWindowsAskedOnTheRunsTick(t *testing.T) {
	var out atomic.Value
	out.Store("Current session: 40% used · resets " + sessionReset() + "\n")
	runs := fakeClaudeUsage(t, &out, nil)
	ctx := context.Background()
	AskClaudeUsage()
	if _, err := claudeWindows(ctx, "a@x", true); err != nil || runs.Load() != 1 {
		t.Fatalf("asked: %v %d", err, runs.Load())
	}
	// a minute on (past the floor, short of the unasked wait), the user
	// asks again, on the clock's tick the run above started on
	aMinuteAgo := func() time.Time {
		claudeUsage.Lock()
		defer claudeUsage.Unlock()
		e := claudeUsage.m["a@x"]
		e.tried = e.tried.Add(-time.Minute)
		claudeUsage.m["a@x"] = e
		return e.tried
	}
	askOnSameTick(aMinuteAgo())
	if _, err := claudeWindows(ctx, "a@x", true); err != nil || runs.Load() != 2 {
		t.Fatalf("the ask wasn't answered: %v, %d runs", err, runs.Load())
	}
	// answered: no run again until asked, past the floor too
	aMinuteAgo()
	if _, err := claudeWindows(ctx, "a@x", true); err != nil || runs.Load() != 2 {
		t.Fatalf("ran again unasked: %v, %d runs", err, runs.Load())
	}
}
