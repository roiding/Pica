package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// tongzhenbao on X: an image to Volcengine Ark's Coding Plan took 100+s to
// the first token. The plan's /models lists none of its models, and
// models.dev's resellers disagree on doubao-seed-2.1-pro, so magpie took
// it for text-only. Ark's own list says it sees: its image goes to it as
// sent. A plan model that is text-only (deepseek-v4-pro) is refused an
// image before Ark is asked.
func TestArkPlanModelThatSeesIsSentTheImage(t *testing.T) {
	fresh(t)
	var mu sync.Mutex
	sent := map[string][]string{}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var q struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(body, &q)
		mu.Lock()
		sent[q.Model] = append(sent[q.Model], string(body))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"id\":\"x\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"ok\"}}]}\n\n")
		io.WriteString(w, "data: {\"id\":\"x\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "volcengine", Name: "Volcengine Ark", Preset: "volcengine", Chat: up.URL + "/api/coding/v3", Key: "ark-k",
		Models: []string{"doubao-seed-2.1-pro", "glm-5.3-flash", "deepseek-v4-pro"}}); err != nil {
		t.Fatal(err)
	}
	s := New()
	ask := func(model string) *httptest.ResponseRecorder {
		body := `{"model":"volcengine/` + model + `","input":[{"role":"user","content":[{"type":"input_text","text":"read"},{"type":"input_image","image_url":"data:image/png;base64,aGVsbG8="}]}]}`
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/responses", strings.NewReader(body)))
		return rec
	}
	for _, model := range []string{"doubao-seed-2.1-pro", "glm-5.3-flash"} {
		rec := ask(model)
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", model, rec.Code, rec.Body.String())
		}
		mu.Lock()
		got := append([]string(nil), sent[model]...)
		mu.Unlock()
		if len(got) != 1 || !strings.Contains(got[0], "aGVsbG8=") {
			t.Fatalf("%s, which Ark says sees, was sent %v", model, got)
		}
	}
	rec := ask("deepseek-v4-pro")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "does not support image input") {
		t.Fatalf("deepseek-v4-pro, which is text-only: %d %s", rec.Code, rec.Body.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if got := sent["deepseek-v4-pro"]; len(got) != 0 {
		t.Fatalf("deepseek-v4-pro was sent %v", got)
	}
}
