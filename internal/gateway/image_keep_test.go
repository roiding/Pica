package gateway

import (
	"encoding/json"
	"hash/maphash"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// leanImages swaps only a picture's base64, and keeps a body without one
// as it is.
func TestLeanImages(t *testing.T) {
	big := dsBigPNG(4<<10, "x")
	plain := `{"messages":[{"role":"user","content":"` + strings.Repeat("hello ", 400) + `"}]}`
	if got, kept := leanImages([]byte(plain), true); string(got) != plain || kept != nil {
		t.Errorf("plain changed, or %v kept", kept)
	}
	sig := strings.Repeat("QUJD", 600) // base64, not a picture
	esc := `data:image/png;base64,` + big[:20] + `\/` + big[22:]
	in := `{"a":"data:image/png;base64,` + big + `","b":{"type":"base64","data":"` + big + `"},"s":"` + sig + `","e":"` + esc + `","small":"data:image/png;base64,iVBORw0KGgo="}`
	lean, kept := leanImages([]byte(in), true)
	defer letGoImages(kept)
	got := string(lean)
	if len(kept) != 2 || kept[0] != kept[1] {
		t.Errorf("held %v, want the one picture twice", kept)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(got), &v); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	a, _ := v["a"].(string)
	ref, ok := strings.CutPrefix(a, "data:image/png;base64,"+imageRef)
	if !ok {
		t.Fatalf("a: %.80s", a)
	}
	if b64, ok := keptImageOf(ref); !ok || b64 != big {
		t.Errorf("a not kept")
	}
	if d := v["b"].(map[string]any)["data"]; d != imageRef+ref {
		t.Errorf("b: %.80v, want the same ref", d)
	}
	if v["s"] != sig || v["e"] != strings.ReplaceAll(esc, `\/`, "/") || v["small"] != "data:image/png;base64,iVBORw0KGgo=" {
		t.Errorf("swapped what isn't a picture's base64: %.300s", got)
	}
	if dataImage("data:image/png;base64,"+imageRef+"999999") != "" {
		t.Error("a gone ref drawn")
	}
}

// imageBody is a Chat request whose turns each carry one of imgs.
func imageBody(imgs ...string) []byte {
	turns := []string{`{"role":"user","content":"hi"}`}
	for _, im := range imgs {
		turns = append(turns, `{"role":"user","content":[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"data:image/png;base64,`+im+`"}}]}`)
	}
	return []byte(`{"model":"m","messages":[` + strings.Join(turns, ",") + `]}`)
}

// A picture is kept while a kept body names it, and goes with the last
// such body: past promptBodies, when Show request content goes off, or
// when the archived body naming it is replaced. It used to stay until
// keptImagesMax (128 MB) pushed it out, in memory and never shown again.
func TestKeptImagesGoWithTheirBodies(t *testing.T) {
	n0, size0 := keptImagesHolding()
	a, b, c := dsBigPNG(64<<10, "gone-a"), dsBigPNG(64<<10, "gone-b"), dsBigPNG(64<<10, "gone-c")
	kept := func(im string) bool {
		keptImages.Lock()
		defer keptImages.Unlock()
		e, ok := keptImages.bySum[maphash.Bytes(keptSeed, []byte(im))]
		return ok && e.Value.(*keptImage).same([]byte(im))
	}

	var tr trace
	tr.keepBody(1, provider.Chat, imageBody(a), false)
	// the conversation goes on: each request sends a again, then b
	tr.keepBody(2, provider.Chat, imageBody(a, b), false)
	if !kept(a) || !kept(b) {
		t.Fatal("a picture of a kept body isn't kept")
	}
	if n, _ := keptImagesHolding(); n != n0+2 {
		t.Fatalf("%d pictures, want %d: one picture sent twice is kept once", n, n0+2)
	}
	// a reader holds what it reads, should the body go meanwhile
	kb, done, ok := tr.keptBodyOf(1)
	if !ok || len(kb.images) != 1 {
		t.Fatalf("body 1: %v %v", ok, kb.images)
	}
	// a new conversation, of b alone: bodies 1 and 2 go
	for id := int64(3); id <= promptBodies+2; id++ {
		tr.keepBody(id, provider.Chat, imageBody(b), false)
	}
	if _, _, ok := tr.keptBodyOf(2); ok {
		t.Fatal("body 2 still kept")
	}
	if !kept(a) {
		t.Fatal("a went while a reader held it")
	}
	done()
	if kept(a) {
		t.Error("a outlived every body naming it")
	}
	if !kept(b) {
		t.Error("b went while kept bodies name it")
	}

	// the archived body's pictures go when another is read
	arch, adone, ok := archivedMasked(900, imageBody(c))
	if !ok || !strings.Contains(string(arch), imageRef) {
		t.Fatalf("archive: %v %.200s", ok, arch)
	}
	adone()
	if !kept(c) {
		t.Fatal("c went with the archived body still last read")
	}
	if _, adone, ok = archivedMasked(901, imageBody(b)); !ok {
		t.Fatal("archive 901 not read")
	}
	adone()
	if kept(c) {
		t.Error("c outlived the archived body naming it")
	}

	// Show request content off: every body goes, its pictures with it
	tr.dropBodies()
	if !kept(b) {
		t.Fatal("b went while the last archived body names it")
	}
	if _, adone, ok = archivedMasked(902, imageBody()); !ok {
		t.Fatal("archive 902 not read")
	}
	adone()
	if kept(b) {
		t.Error("b kept with no body naming it")
	}
	if n, size := keptImagesHolding(); n != n0 || size != size0 {
		t.Errorf("%d pictures, %d bytes kept; %d, %d before", n, size, n0, size0)
	}
}
