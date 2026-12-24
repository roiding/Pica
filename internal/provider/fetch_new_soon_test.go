package provider

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
)

const soonDecisionID = "fetch-soon-decisions"

// A decision list whose vendor refused it is asked again a minute on, and
// opening the panel asks without the page waiting. The panel keeps no more
// than one fetch under way and starts none within newSoonEvery.
func TestFetchNewRetriedSoon(t *testing.T) {
	claudeHome(t)
	resetDecisionListState(t, soonDecisionID)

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
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Write([]byte(`{"data":[{"id":"liquid/d1","context_length":65536,"architecture":{"input_modalities":["text"]}}]}`))
	}))
	defer srv.Close()
	routeDecisionListHost(t, srv.Listener.Addr().String())
	saveDecisionListProvider(t, soonDecisionID)
	listed := func() bool {
		_, _, ok := catalog.LiveShared(decisionsID(soonDecisionID))
		return ok
	}

	// the try at start-up fails
	FetchNew(5 * time.Second)
	if n := asked.Load(); n != 1 {
		t.Fatalf("asked %d times at start-up", n)
	}
	down.Store(false)
	FetchNew(5 * time.Second)
	if n := asked.Load(); n != 1 {
		t.Fatalf("a failed list asked again at once: %d", n)
	}

	// opened again straight away: nothing more is started
	FetchNewSoon(5 * time.Second)
	waitNewSoon(t)
	newSoonAt.Store(0)
	if n := asked.Load(); n != 1 {
		t.Fatalf("a failed list asked again at once by the panel: %d", n)
	}

	// a minute and a bit later the panel is opened: asked again, without
	// the page waiting for it
	ageDecisionList(t, soonDecisionID, 61*time.Second)
	FetchNewSoon(5 * time.Second)
	waitNewSoon(t)
	if !listed() || asked.Load() != 2 {
		t.Fatalf("not asked again a minute on: asked %d times, listed %v", asked.Load(), listed())
	}

	// a second poll inside newSoonEvery starts nothing
	if err := catalog.SaveLive(decisionsID(soonDecisionID), "", nil); err != nil {
		t.Fatal(err)
	}
	FetchNewSoon(5 * time.Second)
	waitNewSoon(t)
	if n := asked.Load(); n != 2 {
		t.Fatalf("the panel asked again within %v: %d", newSoonEvery, n)
	}
}

// waitNewSoon waits for a FetchNewSoon under way to end.
func waitNewSoon(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); fetchingNew.Load(); {
		if time.Now().After(deadline) {
			t.Fatal("FetchNewSoon still runs after 5s")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
