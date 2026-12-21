package provider

import (
	"bytes"
	"context"
	"crypto/tls"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
)

const backoffDecisionID = "fetch-backoff-decisions"

// A decision list its vendor keeps refusing is asked for in the background
// less and less often, up to newFetchMost, and its reason is logged once.
// An ask that waits on the answer (start-up's, the terminal's) still asks
// after newFetchRetry, and a list that comes resets the count.
func TestFetchNewBacksOffInBackground(t *testing.T) {
	isolate(t)
	resetDecisionListState(t, backoffDecisionID)

	var asked atomic.Int32
	var down atomic.Bool
	down.Store(true)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/models" || r.URL.Query().Get("output_modalities") != "decisions" {
			http.NotFound(w, r)
			return
		}
		asked.Add(1)
		if down.Load() {
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte(`{"error":"this client is no longer supported"}`))
			return
		}
		w.Write([]byte(`{"data":[{"id":"liquid/d1","context_length":65536,"architecture":{"input_modalities":["text"]}}]}`))
	}))
	defer srv.Close()
	routeDecisionListHost(t, srv.Listener.Addr().String())
	saveDecisionListProvider(t, backoffDecisionID)

	var logged bytes.Buffer
	old := log.Writer()
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(old) })

	ago := func(d time.Duration) {
		newFetches.Lock()
		newFetches.m[backoffDecisionID] = time.Now().Add(-d)
		newFetches.Unlock()
	}
	want := func(n int32, why string) {
		t.Helper()
		if got := asked.Load(); got != n {
			t.Fatalf("%s: asked %d times, want %d", why, got, n)
		}
	}
	wait := func(patient bool) time.Duration {
		newFetches.Lock()
		defer newFetches.Unlock()
		return newFetchWait(backoffDecisionID, patient)
	}

	fetchNew(time.Second, true)
	want(1, "first background try")
	ago(61 * time.Second)
	fetchNew(time.Second, true)
	want(2, "a minute after one failure")
	ago(61 * time.Second)
	fetchNew(time.Second, true)
	want(2, "a minute after two failures in a row")
	// a sign-in's wait, start-up and the terminal don't wait longer
	FetchNew(time.Second)
	want(3, "an ask that waits, a minute after")
	ago(3 * time.Minute)
	fetchNew(time.Second, true)
	want(3, "three minutes after three failures")
	ago(5 * time.Minute)
	fetchNew(time.Second, true)
	want(4, "five minutes after three failures")

	newFetches.Lock()
	newFailed[backoffDecisionID] = 40
	newFetches.Unlock()
	if w := wait(true); w != newFetchMost {
		t.Fatalf("after 40 failures: patient wait %s, want %s", w, newFetchMost)
	}
	if w := wait(false); w != newFetchRetry {
		t.Fatalf("after 40 failures: blocking wait %s, want %s", w, newFetchRetry)
	}
	reason := strings.Count(logged.String(), "this client is no longer supported")
	if n := strings.Count(logged.String(), backoffDecisionID+".decisions:"); n != 1 || reason != 1 {
		t.Fatalf("the same reason logged %d times, want once:\n%s", n, logged.String())
	}

	// the list comes: the failure count and reason are cleared
	down.Store(false)
	ago(newFetchMost + time.Second)
	fetchNew(time.Second, true)
	want(5, "after the longest wait")
	newFetches.Lock()
	n, why := newFailed[backoffDecisionID], newFailWhy[backoffDecisionID]
	newFetches.Unlock()
	if n != 0 || why != "" {
		t.Fatalf("a list that came left %d failures and reason %q", n, why)
	}
	if _, _, ok := catalog.LiveShared(decisionsID(backoffDecisionID)); !ok {
		t.Fatal("the decision list was not saved")
	}
}

// routeDecisionListHost sends openrouter.ai to a test's TLS server. The
// provider keeps OpenRouter's real Decide URL: openRouterDecisions only
// recognizes that host, and DecisionModels need its real list shape.
func routeDecisionListHost(t *testing.T, addr string) {
	t.Helper()
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, addr)
		},
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}
	old := http.DefaultClient.Transport
	http.DefaultClient.Transport = tr
	t.Cleanup(func() { http.DefaultClient.Transport = old })
}

// saveDecisionListProvider saves a dedicated OpenRouter decision-list
// provider. routeDecisionListHost points its real Decide URL at the test.
func saveDecisionListProvider(t *testing.T, id string) {
	t.Helper()
	if err := Save(Provider{ID: id, Name: id, Key: "k", Chat: "https://openrouter.ai/api/v1", Decide: "https://openrouter.ai/api/v1"}); err != nil {
		t.Fatal(err)
	}
	p, err := Find(id)
	if err != nil || p.DecideOnly() || !p.decideListDue() {
		t.Fatalf("decision list fixture: %+v, %v", p, err)
	}
}

// resetDecisionListState clears the global FetchNew state a decision-list
// fixture shares with other tests, including the saved live list.
func resetDecisionListState(t *testing.T, id string) {
	t.Helper()
	newFetches.Lock()
	delete(newFetches.m, id)
	delete(newFailed, id)
	delete(newFailWhy, id)
	newFetches.Unlock()
	newSoonAt.Store(0)
	if err := catalog.SaveLive(decisionsID(id), "", nil); err != nil {
		t.Fatal(err)
	}
	forgetAccountCaches()
	t.Cleanup(func() {
		waitFetchingNew(t)
		newFetches.Lock()
		delete(newFetches.m, id)
		delete(newFailed, id)
		delete(newFailWhy, id)
		newFetches.Unlock()
		newSoonAt.Store(0)
		if err := catalog.SaveLive(decisionsID(id), "", nil); err != nil {
			t.Error(err)
		}
		forgetAccountCaches()
	})
}

// ageDecisionList moves the last FetchNew try back by d, as if that much
// time had passed.
func ageDecisionList(t *testing.T, id string, d time.Duration) {
	t.Helper()
	newFetches.Lock()
	newFetches.m[id] = time.Now().Add(-d)
	newFetches.Unlock()
}
