package gateway

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

func automaticPicks(t *testing.T) autoPicksFile {
	t.Helper()
	b, err := os.ReadFile(autoPicksPath())
	if err != nil {
		t.Fatal(err)
	}
	var picks autoPicksFile
	if err := json.Unmarshal(b, &picks); err != nil {
		t.Fatal(err)
	}
	return picks
}

func drawingProvider(t *testing.T, id string, price float64) {
	t.Helper()
	drawingRelay(t, id, "image-model")
	p, err := provider.Find(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive(id, p.Responses, []catalog.Model{{
		ID:    "image-model",
		Draws: true,
		Price: &catalog.Price{Input: price},
	}}); err != nil {
		t.Fatal(err)
	}
}

func videoProvider(t *testing.T, id string) {
	t.Helper()
	up := newOpenAIVideos(t)
	saveFetched(t, provider.Provider{ID: id, Name: id, Chat: up.URL + "/v1", Key: "sk-" + id})
}

func setProviderOn(t *testing.T, id string, on bool) {
	t.Helper()
	p, err := provider.Find(id)
	if err != nil {
		t.Fatal(err)
	}
	p.Off = !on
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
}

func TestAutomaticImagePickStaysWithItsProvider(t *testing.T) {
	fresh(t)
	drawingProvider(t, "first", 5)
	seedAutoPicks()
	if picks := automaticPicks(t); !picks.Seeded || picks.Drawer != "first" {
		t.Fatalf("seeded picks %+v, want first image provider", picks)
	}

	drawingProvider(t, "later", 1)
	if got := AutoDrawer(); got != "first/image-model" {
		t.Fatalf("automatic image pick after adding a cheaper provider = %q", got)
	}
	setProviderOn(t, "first", false)
	if got := AutoDrawer(); got != "later/image-model" {
		t.Fatalf("automatic image pick after first provider turns off = %q", got)
	}
	if picks := automaticPicks(t); picks.Drawer != "later" {
		t.Fatalf("image pick after failover %+v, want later", picks)
	}
	setProviderOn(t, "first", true)
	if got := AutoDrawer(); got != "later/image-model" {
		t.Fatalf("automatic image pick after first provider returns = %q", got)
	}
}

func TestAutomaticVideoPickStaysWithItsProvider(t *testing.T) {
	fresh(t)
	videoProvider(t, "first")
	seedAutoPicks()
	if picks := automaticPicks(t); !picks.Seeded || picks.Video != "first" {
		t.Fatalf("seeded picks %+v, want first video provider", picks)
	}

	videoProvider(t, "later")
	if got := AutoVideomaker(); got != "first/vid-1" {
		t.Fatalf("automatic video pick after adding another provider = %q", got)
	}
	setProviderOn(t, "first", false)
	if got := AutoVideomaker(); got != "later/vid-1" {
		t.Fatalf("automatic video pick after first provider turns off = %q", got)
	}
	if picks := automaticPicks(t); picks.Video != "later" {
		t.Fatalf("video pick after failover %+v, want later", picks)
	}
	setProviderOn(t, "first", true)
	if got := AutoVideomaker(); got != "later/vid-1" {
		t.Fatalf("automatic video pick after first provider returns = %q", got)
	}
}
