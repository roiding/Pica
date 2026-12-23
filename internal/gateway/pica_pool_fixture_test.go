package gateway

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"
)

type poolRead struct {
	mu     sync.Mutex
	at     map[string]time.Time
	failed map[string]bool
	asked  []string
	again  func(string)
}

func standInReads(t *testing.T) *poolRead {
	t.Helper()
	r := &poolRead{at: map[string]time.Time{}, failed: map[string]bool{}}
	oldRead, oldNow := usageRead, readUsageNow
	t.Cleanup(func() { usageRead, readUsageNow = oldRead, oldNow })
	usageRead = func(_, user string) (time.Time, bool, bool) {
		r.mu.Lock()
		defer r.mu.Unlock()
		at, ok := r.at[user]
		return at, r.failed[user], ok
	}
	readUsageNow = func(_ context.Context, _ string, users ...string) bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.asked = append(r.asked, users...)
		for _, user := range users {
			if r.again != nil {
				r.again(user)
			}
		}
		return true
	}
	carefulTried.Lock()
	carefulTried.at = nil
	carefulTried.Unlock()
	return r
}

func (r *poolRead) set(user string, at time.Time, failed bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.at[user], r.failed[user] = at, failed
}

func (r *poolRead) askedFor() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.asked)
}
