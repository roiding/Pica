package gateway

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// manyModels is one provider listing n enabled models, with their live
// catalog entries.
func manyModels(t *testing.T, n int) {
	t.Helper()
	fresh(t)
	ms := make([]catalog.Model, 0, n)
	ids := make([]string, 0, n)
	for i := range n {
		id := fmt.Sprintf("vendor%d/model-%d", i, i)
		ms = append(ms, catalog.Model{ID: id})
		ids = append(ids, id)
	}
	if err := provider.Save(provider.Provider{ID: "many", Name: "Many", Chat: "http://many.invalid/v1", Key: "k", Models: ids}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("many", "http://many.invalid/v1", ms); err != nil {
		t.Fatal(err)
	}
}

// info's count of the models is kept, and counted again once a provider
// is added. Another magpie asks every 15s or so, after the catalog a
// request held (provider.Hold) has gone: info is asked here outside one.
func TestInfoCountsModelsOnceAChange(t *testing.T) {
	var s *Server
	count := func() float64 {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = "127.0.0.1:5555"
		w := httptest.NewRecorder()
		s.info(w, r)
		var out struct{ Models float64 }
		if err := decodeJSON(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Models
	}
	// asked again with nothing changed, it costs the same whatever the
	// lists' length
	allocs := func(n int) float64 {
		manyModels(t, n)
		s = New()
		if m := count(); m != float64(len(provider.Catalog())) {
			t.Fatalf("info says %v models of %d", m, len(provider.Catalog()))
		}
		return testing.AllocsPerRun(20, func() { count() })
	}
	few, many := allocs(4), allocs(400)
	t.Logf("allocations a GET /: %.0f with 4 models listed, %.0f with 400", few, many)
	if many > few+50 {
		t.Fatalf("GET / made %.0f allocations with 400 models listed, %.0f with 4: the catalog is built again", many, few)
	}
	n := count()
	if err := provider.Save(provider.Provider{ID: "more", Name: "More", Chat: "http://more.invalid/v1", Key: "k", Models: []string{"a", "b"}}); err != nil {
		t.Fatal(err)
	}
	if m := count(); m != float64(len(provider.Catalog())) || m == n {
		t.Fatalf("info says %v models after a provider was added, of %d", m, len(provider.Catalog()))
	}
}
