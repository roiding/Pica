package provider

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
)

// An in-flight decision-list fetch counts from the moment FetchNewBehind is
// called, not when its goroutine reaches FetchNew: the Providers page reads
// FetchingNew straight after and asks again on false. A poll with no list
// due starts nothing it then counts, or the page would ask for ever.
func TestFetchingNewOnceStarted(t *testing.T) {
	isolate(t)
	const id = "fetching-new-decisions"
	resetDecisionListState(t, id)

	release := make(chan struct{}, 8)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/models" || r.URL.Query().Get("output_modalities") != "decisions" {
			http.NotFound(w, r)
			return
		}
		select {
		case <-release:
		case <-time.After(5 * time.Second):
		}
		w.Write([]byte(`{"data":[{"id":"liquid/d1","context_length":65536,"architecture":{"input_modalities":["text"]}}]}`))
	}))
	routeDecisionListHost(t, srv.Listener.Addr().String())
	saveDecisionListProvider(t, id)
	oldProcs := runtime.GOMAXPROCS(1)
	t.Cleanup(func() {
		close(release)
		waitFetchingNew(t)
		srv.Close()
		runtime.GOMAXPROCS(oldProcs)
	})

	// the Providers page: the decision list is due
	FetchNewBehind(5 * time.Second)
	if !FetchingNew() {
		t.Fatal("FetchNewBehind started a fetch, and FetchingNew says none is on its way")
	}
	release <- struct{}{}
	waitFetchingNew(t)

	// the page asks again with the list in: nothing is due, nothing runs
	FetchNewBehind(5 * time.Second)
	if FetchingNew() {
		t.Fatal("a poll with nothing due keeps FetchingNew up")
	}
	waitFetchingNew(t)

	// the panel, with the list due again
	if err := catalog.SaveLive(decisionsID(id), "", nil); err != nil {
		t.Fatal(err)
	}
	newSoonAt.Store(0)
	FetchNewSoon(5 * time.Second)
	if !FetchingNew() {
		t.Fatal("FetchNewSoon started a fetch, and FetchingNew says none is on its way")
	}
	release <- struct{}{}
	waitFetchingNew(t)

	// a FetchNew under way (start-up's) holds the lists: the page doesn't
	// wait on it, and is told lists are on their way
	newFetches.Lock()
	start := time.Now()
	newSoonAt.Store(0)
	FetchNewBehind(5 * time.Second)
	took := time.Since(start)
	newFetches.Unlock()
	if took > time.Second {
		t.Fatalf("FetchNewBehind waited behind a FetchNew under way: %v", took)
	}
	busy := make(chan bool, 1)
	go func() {
		time.Sleep(10 * time.Millisecond)
		busy <- FetchingNew()
	}()
	if !<-busy {
		t.Fatal("behind a FetchNew under way, the page is not told lists are on their way")
	}
	release <- struct{}{}
	waitFetchingNew(t)
}

// waitFetchingNew waits for the fetches under way to end, the ones started
// in the background included.
func waitFetchingNew(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); FetchingNew() || fetchingNew.Load(); {
		if time.Now().After(deadline) {
			t.Fatal("a fetch still runs after 10s")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func codexSignedIn(t *testing.T, home string) {
	t.Helper()
	exp := float64(time.Now().Add(24 * time.Hour).Unix())
	writeFile(t, filepath.Join(home, ".codex", "auth.json"), map[string]any{
		"auth_mode": "chatgpt",
		"tokens": map[string]any{
			"id_token":      fakeJWT(map[string]any{"email": "me@example.com", "https://api.openai.com/auth": map[string]any{"chatgpt_plan_type": "pro", "chatgpt_account_id": "acct-1"}}),
			"access_token":  fakeJWT(map[string]any{"exp": exp}),
			"refresh_token": "r", "account_id": "acct-1",
		},
	})
	forgetAccountCaches()
}

func codexListedAt(t *testing.T, base string) {
	t.Helper()
	oldBase, oldExe := CodexBase, codexExecutable
	CodexBase = base + "/backend-api/codex"
	codexExecutable = func() string { return "" }
	t.Cleanup(func() { CodexBase, codexExecutable = oldBase, oldExe })
}

func codexListOf(ids ...string) []byte {
	var ms []map[string]any
	for i, id := range ids {
		ms = append(ms, map[string]any{"slug": id, "display_name": id, "visibility": "list", "priority": i + 1})
	}
	b, _ := json.Marshal(map[string]any{"models": ms})
	return b
}
