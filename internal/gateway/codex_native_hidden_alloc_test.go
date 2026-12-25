package gateway

import (
	"runtime"
	"strconv"
	"testing"
	"unsafe"

	"github.com/yetone/magpie/internal/provider"
)

// What Codex's own models are taken out of its list is read from the
// providers' entries, not from a copy of the whole catalog: the copy was
// 9 MB of what 16 GUI polls allocated in a sandbox, and Codex asks for its
// models list with every new conversation.
func TestCodexNativeHiddenCopiesNoCatalog(t *testing.T) {
	codexSignedIn(t)
	var models []string
	for i := range 400 {
		models = append(models, "m"+strconv.Itoa(i))
	}
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: models}); err != nil {
		t.Fatal(err)
	}
	// Hiding a relay model cannot hide the client's native model.
	if err := provider.SetHiddenModels("codex", []string{"relay/m3"}); err != nil {
		t.Fatal(err)
	}
	defer provider.Hold()()
	if off := provider.CodexNativeHidden(); len(off) != 0 {
		t.Fatalf("relay models treated as native: %v", off)
	}
	list := uint64(len(provider.Catalog())) * uint64(unsafe.Sizeof(provider.Entry{}))
	// TotalAlloc counts every goroutine, and the gateway's tests leave
	// some running; the least of the rounds is the call's own cost, and
	// a copied catalog is in every round.
	var per uint64
	for i := range 10 {
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		provider.CodexNativeHidden()
		runtime.ReadMemStats(&m1)
		if d := m1.TotalAlloc - m0.TotalAlloc; i == 0 || d < per {
			per = d
		}
	}
	t.Logf("a catalog of %d B: %d B allocated a call", list, per)
	if per > list/4 {
		t.Fatalf("Codex's own taken out of a %d B catalog allocated %d B a call: the catalog is copied", list, per)
	}
}
