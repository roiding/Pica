package gui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/testenv"
	"github.com/yetone/magpie/internal/usage"
)

func TestSessionsAPIProjectsGatewayRowsOnly(t *testing.T) {
	sandboxHome(t)

	const gateway = 6000
	now := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	if err := os.MkdirAll(filepath.Dir(usage.Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(usage.Path())
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(f)
	for i := range gateway {
		at := now.Add(-time.Duration(i/2) * time.Minute)
		if err := enc.Encode(usage.Record{Time: at, Agent: "opencode", Provider: "fake", Model: "m", Session: fmt.Sprint("g", i), Input: 10, Status: 200}); err != nil {
			f.Close()
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	sessions.Reset()
	usage.ForgetGatewaySessions()
	t.Cleanup(sessions.Reset)
	t.Cleanup(func() { usage.ForgetGatewaySessions() })
	if _, err := sessions.DeleteGateway("opencode", "g3", "", now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	sessionRoutes(mux, folderOnly{})
	ask := func(path string) ([]sessions.Session, uint64) {
		t.Helper()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		runtime.ReadMemStats(&after)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		var out struct{ Sessions []sessions.Session }
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Sessions, after.TotalAlloc - before.TotalAlloc
	}
	want := func(n int) []sessions.Session {
		list := sessions.List(sessions.All)
		keys := map[string]bool{}
		for _, s := range list {
			for _, k := range sessions.GatewayKeys(s) {
				keys[k] = true
			}
		}
		var ext []sessions.ExternalSession
		var title func(string, string) string
		for _, g := range listedGateway(usage.GatewaySessions(time.Time{}, keys)) {
			ext = append(ext, gatewayListed(g, title))
		}
		all := sessions.MergeExternal(list, ext)
		all = all[:min(n, len(all))]
		b, _ := json.Marshal(all)
		var out []sessions.Session
		json.Unmarshal(b, &out)
		for i := range out {
			out[i].Path = tilde(out[i].Path)
		}
		return out
	}
	same := func(what string, got, want []sessions.Session) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: %d rows, want %d", what, len(got), len(want))
		}
		for i := range want {
			if !reflect.DeepEqual(got[i], want[i]) {
				t.Fatalf("%s: row %d\n got %+v\nwant %+v", what, i, got[i], want[i])
			}
		}
	}
	for _, n := range []int{5, 40, gateway + 10} {
		got, _ := ask(fmt.Sprint("/api/sessions?limit=", n))
		same(fmt.Sprint("limit ", n), got, want(n))
	}
	got, _ := ask("/api/sessions")
	same("no limit", got, want(sessions.All))
	for _, s := range got {
		if s.ID == "g3" {
			t.Fatalf("listed excluded session %s|%s", s.Agent, s.ID)
		}
	}

	testenv.CompactEnv(t)
	alloc := ^uint64(0)
	for round := range 5 {
		grown := time.Now().Add(time.Duration(round+1) * time.Second)
		fh, err := os.OpenFile(usage.Path(), os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.NewEncoder(fh).Encode(usage.Record{Time: grown, Agent: "opencode", Provider: "fake", Model: "m", Session: "g0", Input: 10, Status: 200}); err != nil {
			fh.Close()
			t.Fatal(err)
		}
		if err := fh.Close(); err != nil {
			t.Fatal(err)
		}
		got, n := ask("/api/sessions?limit=20")
		alloc = min(alloc, n)
		same(fmt.Sprint("gateway session grew, round ", round), got, want(20))
		if got[0].ID != "g0" || got[0].Input != 10*(round+2) || !got[0].Last.Equal(grown) {
			t.Fatalf("round %d: grown gateway session %+v", round, got[0])
		}
	}
	rows := uint64(gateway) * uint64(unsafe.Sizeof(sessions.Session{}))
	budget := rows * 2
	if alloc > budget {
		t.Fatalf("a poll of 20 gateway rows allocated %d bytes, over the %d budget; %d gateway sessions' rows are %d", alloc, budget, gateway, rows)
	}
}
