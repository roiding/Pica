package gui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func picaMoveRoutes(t *testing.T) *http.ServeMux {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("PATH", t.TempDir())
	mux := http.NewServeMux()
	providerRoutes(mux, nil)
	return mux
}

// A move goes on though the page that asked for it closes: stopped
// halfway, it leaves the accounts in neither place. moveContext takes the
// deadline and drops the request's cancel, so the migration callback sees
// a live context with a ten-minute deadline.
func TestPicaManualMoveOutlivesRequest(t *testing.T) {
	mux := picaMoveRoutes(t)
	oldMove, oldAdopt := moveProvider, adoptProvider
	t.Cleanup(func() { moveProvider, adoptProvider = oldMove, oldAdopt })
	var got []string
	check := func(ctx context.Context, id string) error {
		_, deadline := ctx.Deadline()
		if ctx.Err() != nil || !deadline {
			got = append(got, id+": stopped with the page")
		} else {
			got = append(got, id+": going")
		}
		return nil
	}
	moveProvider, adoptProvider = check, check
	for _, action := range []string{"move", "adopt"} {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		request := httptest.NewRequest("POST", "/api/provider/"+action, strings.NewReader(`{"id":"zed"}`)).WithContext(ctx)
		mux.ServeHTTP(httptest.NewRecorder(), request)
	}
	if strings.Join(got, ",") != "zed: going,zed: going" {
		t.Fatalf("migration contexts: %v", got)
	}
}

func TestPicaManualMoveTakesEditorPicks(t *testing.T) {
	mux := picaMoveRoutes(t)
	oldMove := moveProvider
	t.Cleanup(func() { moveProvider = oldMove })
	if err := provider.Save(provider.Provider{ID: "sub", Name: "Sub", Chat: "http://127.0.0.1:1/v1", Models: []string{"auto", "deep-model"}}); err != nil {
		t.Fatal(err)
	}
	var seen [][]string
	moveProvider = func(_ context.Context, id string) error {
		p, err := provider.Find(id)
		if err == nil {
			seen = append(seen, p.Models)
		}
		return err
	}
	for _, body := range []string{`{"id":"sub"}`, `{"id":"sub","models":["auto"]}`, `{"id":"sub"}`} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest("POST", "/api/provider/move", strings.NewReader(body)))
		if response.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", body, response.Code, response.Body)
		}
	}
	if fmt.Sprint(seen) != "[[auto deep-model] [auto] [auto]]" {
		t.Fatalf("migration saw model picks %v", seen)
	}
}

func TestPicaRefusesManualMoveBackToRetiredBuiltin(t *testing.T) {
	mux := picaMoveRoutes(t)
	oldMove, oldAdopt := moveProvider, adoptProvider
	t.Cleanup(func() { moveProvider, adoptProvider = oldMove, oldAdopt })
	moved := false
	moveProvider = func(context.Context, string) error { moved = true; return nil }
	adoptProvider = moveProvider
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest("POST", "/api/provider/moveback", strings.NewReader(`{"id":"zed"}`)))
	if response.Code < http.StatusBadRequest || !strings.Contains(response.Body.String(), "retired") || moved {
		t.Fatalf("%d %s moved=%v", response.Code, response.Body.String(), moved)
	}
}

// Move on the Antigravity line brings the retired plugin's accounts into
// agy-cli, going on though the page closes, and the reply says what
// happened to each account.
func TestPicaAntigravityMoveReportsEachAccount(t *testing.T) {
	mux := picaMoveRoutes(t)
	oldMove := moveToAgy
	t.Cleanup(func() { moveToAgy = oldMove })
	going := false
	moveToAgy = func(ctx context.Context) ([]provider.ImportedAccount, error) {
		_, deadline := ctx.Deadline()
		going = ctx.Err() == nil && deadline
		return []provider.ImportedAccount{{User: "a@example.com", Status: "added"}, {User: "b@example.com", Status: "failed", Error: "sign-in refused"}}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest("POST", "/api/provider/toagy", strings.NewReader(`{}`)).WithContext(ctx))
	if response.Code != http.StatusOK || !going {
		t.Fatalf("%d going=%v %s", response.Code, going, response.Body)
	}
	var result struct {
		AgyMoved []provider.ImportedAccount `json:"agyMoved"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || len(result.AgyMoved) != 2 || result.AgyMoved[1].Error == "" {
		t.Fatalf("%v %s", err, response.Body)
	}
	moveToAgy = func(context.Context) ([]provider.ImportedAccount, error) {
		return nil, fmt.Errorf("no Antigravity account is left to move")
	}
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest("POST", "/api/provider/toagy", strings.NewReader(`{}`)))
	if response.Code < http.StatusBadRequest || !strings.Contains(response.Body.String(), "left to move") {
		t.Fatalf("%d %s", response.Code, response.Body)
	}
}
