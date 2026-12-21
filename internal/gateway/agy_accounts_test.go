package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
)

// agy on magpie's plugin-backed Antigravity CLI uses every account that is
// on (leoooeth on X asked for several accounts in agy): an account whose
// quota is spent is passed over for the next, and the turn after asks the
// one with quota first, while agy itself stays on one model.
func TestAgyUsesEveryAntigravityAccount(t *testing.T) {
	t.Setenv("FAKE_KIRO", "1") // the fake's Claude model, on @ai-sdk/anthropic
	t.Setenv("FAKE_RESPONSES", "")
	var mu sync.Mutex
	var asked []string
	fresh(t)
	pid := besideFake(t, "agy-cli", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		who := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		mu.Lock()
		asked = append(asked, who)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if who == "k1" {
			io.WriteString(w, agyQuotaStream(""))
			return
		}
		io.WriteString(w, sse(
			`event: message_start`+"\n"+`data: {"type":"message_start","message":{"id":"msg_2","type":"message","role":"assistant","model":"claude-opus-5.5","content":[],"stop_reason":null,"usage":{"input_tokens":0,"output_tokens":0}}}`,
			`event: content_block_start`+"\n"+`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`event: content_block_delta`+"\n"+`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"from k2"}}`,
			`event: content_block_stop`+"\n"+`data: {"type":"content_block_stop","index":0}`,
			`event: message_delta`+"\n"+`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`,
			`event: message_stop`+"\n"+`data: {"type":"message_stop"}`))
	}))
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	antigravityHome := filepath.Join(home, ".config", "Antigravity")
	if err := os.MkdirAll(antigravityHome, 0o700); err != nil {
		t.Fatal(err)
	}
	auth := func(account string) map[string]any {
		return map[string]any{"access_token": "a-" + account, "refresh_token": "r-" + account,
			"expiry_date": time.Now().Add(time.Hour).UnixMilli()}
	}
	files := map[string]any{
		"k1": map[string]any{"a@example.com": auth("k1")},
		"k2": map[string]any{"b@example.com": auth("k2")},
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(antigravityHome, name+".json"), mustJSON(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	provider.ForgetAccounts()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for _, account := range []string{"k1", "k2"} {
		if _, err := plugin.APIKey(ctx, "agy-cli", 0, nil, account, plugin.NewAccount); err != nil {
			t.Fatal(err)
		}
	}
	s := New()
	for range 2 {
		rec := httptest.NewRecorder()
		body := `{"model":"` + pid + `/claude-opus-5.5","messages":[{"role":"user","content":"hi"}]}`
		s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body)))
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "from k2") {
			t.Fatalf("agy's turn: %d %s", rec.Code, rec.Body.String())
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if got := strings.Join(asked, " "); got != "k1 k2 k2" {
		t.Fatalf("asked %s", got)
	}
}
