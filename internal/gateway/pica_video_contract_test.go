package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

const (
	minimaxVideoCreateResponse    = `{"task_id":"424010985738629"}`
	minimaxVideoSucceededResponse = `{"task":{"id":"424010985738629","model":"MiniMax-H3","status":"succeeded","created_at":1785125529,"updated_at":1785125946,"content":{"url":"VIDEO_URL"},"resolution":"2K","duration":5,"usage":{"total_seconds":5,"input_seconds":0,"output_seconds":5,"input_image_count":0},"ratio":"16:9","task_type":"generation","modality":"video"}}`
	minimaxVideoFailedResponse    = `{"task":{"id":"424010985738630","model":"MiniMax-H3","status":"failed","error":{"code":"1026","message":"video description contains sensitive content"},"created_at":1785125529,"updated_at":1785125700,"resolution":"2K","duration":5,"usage":{},"ratio":"16:9","task_type":"generation","modality":"video"}}`
	minimax401                    = `{"type":"error","error":{"type":"authorized_error","message":"login fail: Please carry the API secret key in the 'Authorization' field of the request header (1004)","http_code":"401"},"request_id":"021785229015510a2c883cf675b9804d"}`
	minimax402                    = `{"type":"error","error":{"type":"insufficient_balance_error","message":"insufficient balance (1008)","http_code":"402"},"request_id":"021785229015510a2c883cf675b9804d"}`
	minimax422                    = `{"type":"error","error":{"type":"unprocessable_entity_error","message":"video description contains sensitive content (1026)","http_code":"422"},"request_id":"021785229015510a2c883cf675b9804d"}`
)

func minimaxPending(status string) string {
	s := strings.Replace(minimaxVideoSucceededResponse, `"status":"succeeded"`, `"status":"`+status+`"`, 1)
	return strings.Replace(s, `"content":{"url":"VIDEO_URL"},`, "", 1)
}

type fakeMiniMax struct {
	*httptest.Server
	mu     sync.Mutex
	paths  []string
	bodies []string
	auth   []string
	polls  int
}

func newFakeMiniMax(t *testing.T) *fakeMiniMax {
	f := &fakeMiniMax{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.paths = append(f.paths, r.Method+" "+r.URL.Path)
		f.bodies = append(f.bodies, string(body))
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		if r.URL.Path == "/cdn/output.mp4" {
			w.Header().Set("Content-Type", "video/mp4")
			io.WriteString(w, "minimax-mp4-bytes")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") == "Bearer bad-key" {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, minimax401)
			return
		}
		if r.Header.Get("Authorization") != "Bearer key" && r.Header.Get("Authorization") != "Bearer second-key" {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, minimax401)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v2/video_generation":
			switch {
			case strings.Contains(string(body), "BROKE"):
				w.WriteHeader(http.StatusPaymentRequired)
				io.WriteString(w, minimax402)
			case strings.Contains(string(body), "SENSITIVE"):
				w.WriteHeader(http.StatusUnprocessableEntity)
				io.WriteString(w, minimax422)
			case strings.Contains(string(body), "FAILING"):
				io.WriteString(w, `{"task_id":"424010985738630"}`)
			case strings.Contains(string(body), "STUCK"):
				io.WriteString(w, `{"task_id":"424010985738699"}`)
			default:
				io.WriteString(w, minimaxVideoCreateResponse)
			}
		case r.Method == http.MethodGet && r.URL.Path == "/v2/query/video_generation/424010985738629":
			f.polls++
			switch f.polls {
			case 1:
				io.WriteString(w, minimaxPending("queued"))
			case 2:
				io.WriteString(w, minimaxPending("running"))
			default:
				io.WriteString(w, strings.Replace(minimaxVideoSucceededResponse, "VIDEO_URL", f.URL+"/cdn/output.mp4", 1))
			}
		case r.Method == http.MethodGet && r.URL.Path == "/v2/query/video_generation/424010985738630":
			io.WriteString(w, minimaxVideoFailedResponse)
		case r.Method == http.MethodGet && r.URL.Path == "/v2/query/video_generation/424010985738699":
			io.WriteString(w, strings.Replace(minimaxPending("queued"), "424010985738629", "424010985738699", 1))
		default:
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"type":"error","error":{"type":"not_found","message":"unexpected path"}}`)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeMiniMax) seen() (paths, bodies, auth []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.paths...), append([]string(nil), f.bodies...), append([]string(nil), f.auth...)
}

func minimaxProvider(t *testing.T, preset, id string, up *fakeMiniMax) provider.Provider {
	t.Helper()
	was := isMiniMaxHost
	t.Cleanup(func() { isMiniMaxHost = was })
	host := strings.TrimPrefix(up.URL, "http://")
	isMiniMaxHost = func(h string) bool { return h == host || was(h) }
	p, err := provider.FromPreset(preset)
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Key = id, "key"
	p.Chat, p.Anthropic = up.URL+"/v1", up.URL+"/anthropic"
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	return p
}

// wbBusy answers WorkBuddy video status checks the way its edge answered
// repeated checks during a generation: 429 and Retry-After until the video
// is ready. A busy answer is a hold on the video, not a failed account.
type wbBusy struct {
	*wbStudio
	after string

	mu   sync.Mutex
	left int
	at   []time.Time
}

func (b *wbBusy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1/videos/tasks" {
		b.mu.Lock()
		b.at = append(b.at, time.Now())
		busy := b.left > 0
		b.left--
		b.mu.Unlock()
		if busy {
			if b.after != "" {
				w.Header().Set("Retry-After", b.after)
			}
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, "Too many requests.")
			return
		}
	}
	b.wbStudio.ServeHTTP(w, r)
}

func (b *wbBusy) checks() []time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]time.Time(nil), b.at...)
}

func TestVideoStatusCheckBusyIsStillMaking(t *testing.T) {
	b := &wbBusy{wbStudio: wbFilming(nil), left: 2, after: "1"}
	p := wbSignedIn(t, "workbuddy", b)
	if _, err := wbImageModelsOf(context.Background(), wbConfigClient, p, true); err != nil {
		t.Fatal(err)
	}
	was := videoBusyFirst
	videoBusyFirst = 50 * time.Millisecond
	t.Cleanup(func() { videoBusyFirst = was })
	s := New()

	code, obj, raw, _ := request(t, s, http.MethodPost, "/v1/videos", "application/json", `{"model":"workbuddy/kling-video-v3","prompt":"a magpie lands"}`)
	if code != 200 {
		t.Fatalf("create: %d %s", code, raw)
	}
	id, _ := obj["id"].(string)
	restingUntil.Lock()
	before := len(restingUntil.m)
	restingUntil.Unlock()

	code, _, raw, h := request(t, s, http.MethodGet, "/v1/videos/"+id, "", "")
	if code != http.StatusTooManyRequests || h.Get("Retry-After") != "1" || !strings.Contains(string(raw), "Too many requests") || !strings.Contains(string(raw), "still being made") {
		t.Fatalf("busy: %d %v %s", code, h, raw)
	}
	code, _, raw, h = request(t, s, http.MethodGet, "/v1/videos/"+id, "", "")
	if n, _ := strconv.Atoi(h.Get("Retry-After")); code != http.StatusTooManyRequests || n < 1 || !strings.Contains(string(raw), "ask again in") {
		t.Fatalf("held: %d %v %s", code, h, raw)
	}
	if n := len(b.checks()); n != 1 {
		t.Fatalf("the vendor was asked %d times inside its Retry-After", n)
	}
	restingUntil.Lock()
	rested := len(restingUntil.m)
	restingUntil.Unlock()
	if rested != before || s.resting("workbuddy") {
		t.Fatalf("a busy status check rested %d", rested-before)
	}

	deadline := time.Now().Add(20 * time.Second)
	for code != 200 && time.Now().Before(deadline) {
		code, obj, raw, _ = request(t, s, http.MethodGet, "/v1/videos/"+id, "", "")
		time.Sleep(20 * time.Millisecond)
	}
	if code != 200 || obj["status"] != "in_progress" {
		t.Fatalf("after the wait: %d %s", code, raw)
	}
	at := b.checks()
	if len(at) != 3 {
		t.Fatalf("the vendor was asked %d times, not 3", len(at))
	}
	for i := 1; i < len(at); i++ {
		if d := at[i].Sub(at[i-1]); d < 900*time.Millisecond {
			t.Fatalf("asked again %v after a Retry-After of 1 s", d)
		}
	}
	code, obj, raw, _ = request(t, s, http.MethodGet, "/v1/videos/"+id, "", "")
	if code != 200 || obj["status"] != "completed" {
		t.Fatalf("done: %d %s", code, raw)
	}
}

func TestVideoPollsNoFasterThanWorkBuddysCLI(t *testing.T) {
	var h videoHolds
	now := time.Now()
	var waits []time.Duration
	for range 6 {
		waits = append(waits, h.busy("v", 0, now))
	}
	if waits[0] != 5*time.Second || waits[1] != 10*time.Second || waits[5] != videoBusyMost {
		t.Fatalf("waits %v", waits)
	}
	if w := h.busy("v", 2*time.Minute, now); w != 2*time.Minute {
		t.Fatalf("the vendor's own wait is %v, not 2m", w)
	}
	h.answered("v")
	if w := h.busy("v", 0, now); w != 5*time.Second {
		t.Fatalf("after an answer the wait starts again at %v", w)
	}
}

func TestMiniMaxVideoIsStartedPolledAndFetched(t *testing.T) {
	fresh(t)
	up := newFakeMiniMax(t)
	minimaxProvider(t, "minimax", "minimax", up)
	s := New()
	code, obj, raw, _ := request(t, s, http.MethodPost, "/v1/videos", "application/json", `{"model":"minimax/MiniMax-H3-Lite","prompt":"a magpie lands on a branch","seconds":6,"size":"854x480"}`)
	if code != 200 || obj["status"] != "queued" || obj["model"] != "minimax/MiniMax-H3-Lite" {
		t.Fatalf("create: %d %s", code, raw)
	}
	id, _ := obj["id"].(string)
	for _, want := range []string{"queued", "in_progress"} {
		code, obj, raw, _ = request(t, s, http.MethodGet, "/v1/videos/"+id, "", "")
		if code != 200 || obj["status"] != want {
			t.Fatalf("want %s: %d %s", want, code, raw)
		}
	}
	code, obj, raw, _ = request(t, s, http.MethodGet, "/v1/videos/"+id, "", "")
	if code != 200 || obj["status"] != "completed" || obj["seconds"] != "5" || obj["model"] != "minimax/MiniMax-H3" {
		t.Fatalf("succeeded: %d %s", code, raw)
	}
	code, _, raw, head := request(t, s, http.MethodGet, "/v1/videos/"+id+"/content", "", "")
	if code != 200 || string(raw) != "minimax-mp4-bytes" || head.Get("Content-Type") != "video/mp4" {
		t.Fatalf("content: %d %q %v", code, raw, head)
	}
	paths, bodies, auth := up.seen()
	if paths[0] != "POST /v2/video_generation" || auth[0] != "Bearer key" || paths[1] != "GET /v2/query/video_generation/424010985738629" || paths[len(paths)-1] != "GET /cdn/output.mp4" {
		t.Fatalf("paths %v auth %v", paths, auth)
	}
	var sent map[string]any
	json.Unmarshal([]byte(bodies[0]), &sent)
	if sent["model"] != "MiniMax-H3-Lite" || sent["duration"] != float64(6) || sent["resolution"] != "480P" || sent["ratio"] != "16:9" {
		t.Fatalf("create body %s", bodies[0])
	}
}

func TestMiniMaxVideoBody(t *testing.T) {
	png := picture{Mime: "image/png", Data: []byte("png")}
	end := picture{URL: "https://example.com/end.png"}
	b, err := minimaxVideoBody("MiniMax-H3-Max", filming{Prompt: "p", Seconds: "2", Size: "1920x1080", Start: &png, End: &end})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Content []struct {
			Type     string            `json:"type"`
			ImageURL map[string]string `json:"image_url"`
			Role     string            `json:"role"`
		} `json:"content"`
		Duration   int    `json:"duration"`
		Resolution string `json:"resolution"`
		Ratio      *string
	}
	json.Unmarshal(b, &got)
	if len(got.Content) != 3 || got.Content[1].Role != "first_frame" || got.Content[1].ImageURL["url"] != "data:image/png;base64,cG5n" || got.Content[2].Role != "last_frame" || got.Content[2].ImageURL["url"] != "https://example.com/end.png" {
		t.Fatalf("frames: %s", b)
	}
	if got.Duration != 5 || got.Resolution != "768P" || strings.Contains(string(b), `"ratio"`) {
		t.Fatalf("Max at 2s 1080p: %s", b)
	}
	b, _ = minimaxVideoBody("MiniMax-H3", filming{Prompt: "p", Seconds: "40", Size: "1080x1920"})
	if !strings.Contains(string(b), `"resolution":"2K"`) || !strings.Contains(string(b), `"duration":15`) || !strings.Contains(string(b), `"ratio":"9:16"`) {
		t.Fatalf("H3 1080x1920: %s", b)
	}
	if _, err := minimaxVideoBody("MiniMax-H3", filming{Prompt: "p", Start: &png, References: []picture{png}}); err == nil {
		t.Fatal("frames and references went together")
	}
}

func TestMiniMaxKeysMakeH3Videos(t *testing.T) {
	fresh(t)
	for _, preset := range []string{"minimax", "minimax-cn"} {
		p, err := provider.FromPreset(preset)
		if err != nil {
			t.Fatal(err)
		}
		p.ID, p.Key = preset, "key"
		var ids []string
		for _, m := range Videomakers(p) {
			ids = append(ids, m.ID)
			if !m.Films || m.Provider != preset {
				t.Fatalf("%s: %+v isn't a video model of its", preset, m)
			}
		}
		if strings.Join(ids, ",") != "MiniMax-H3,MiniMax-H3-Highspeed,MiniMax-H3-Lite,MiniMax-H3-Max" {
			t.Fatalf("%s makes videos with %v", preset, ids)
		}
		if len(catalog.Chat(Videomakers(p))) != 0 || len(customVideomakers(p)) != 0 {
			t.Fatalf("%s: H3 is in a chat or custom list", preset)
		}
	}
	for _, p := range []provider.Provider{
		{ID: "x", Chat: "https://api.deepseek.com/v1", Key: "k"},
		{ID: "relay", Chat: "https://relay.example.com/minimax/v1", Key: "k"},
	} {
		if filmsMiniMax(p) || len(Videomakers(p)) != 0 {
			t.Fatalf("%s makes MiniMax videos", p.ID)
		}
	}
}

func TestMiniMaxVideoFailuresSayWhy(t *testing.T) {
	fresh(t)
	up := newFakeMiniMax(t)
	p := minimaxProvider(t, "minimax", "minimax", up)
	s := New()
	for _, c := range []struct {
		prompt string
		code   int
		says   []string
	}{
		{"BROKE", http.StatusPaymentRequired, []string{"out of balance", "pay-as-you-go", "insufficient balance (1008)"}},
		{"SENSITIVE", http.StatusUnprocessableEntity, []string{"sensitive content: change what the video asks for", "(1026)"}},
	} {
		code, obj, raw, _ := request(t, s, http.MethodPost, "/v1/videos", "application/json", `{"model":"minimax/MiniMax-H3","prompt":"`+c.prompt+`"}`)
		for _, want := range c.says {
			if code != c.code || !strings.Contains(errorOf(obj), want) {
				t.Fatalf("%s: want %d %q, got %d %s", c.prompt, c.code, want, code, raw)
			}
		}
	}
	p.Key = "bad-key"
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	code, obj, raw, _ := request(t, s, http.MethodPost, "/v1/videos", "application/json", `{"model":"minimax/MiniMax-H3","prompt":"a kite"}`)
	if code != http.StatusUnauthorized || !strings.Contains(errorOf(obj), "turned the API key away") || !strings.Contains(errorOf(obj), "(1004)") {
		t.Fatalf("bad key: %d %s", code, raw)
	}
	p.Key = "key"
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	code, obj, raw, _ = request(t, s, http.MethodPost, "/v1/videos", "application/json", `{"model":"minimax/MiniMax-H3","prompt":"FAILING"}`)
	if code != 200 {
		t.Fatalf("create failing: %d %s", code, raw)
	}
	id := obj["id"].(string)
	code, obj, raw, _ = request(t, s, http.MethodGet, "/v1/videos/"+id, "", "")
	e, _ := obj["error"].(map[string]any)
	if code != 200 || obj["status"] != "failed" || e["code"] != "1026" || !strings.Contains(e["message"].(string), "sensitive content") {
		t.Fatalf("failed: %d %s", code, raw)
	}
	code, obj, raw, _ = request(t, s, http.MethodGet, "/v1/videos/"+id+"/content", "", "")
	if code != http.StatusConflict || !strings.Contains(errorOf(obj), "change what the video asks for") {
		t.Fatalf("failed content: %d %s", code, raw)
	}
}

func TestMiniMaxVideoTakesALastFrame(t *testing.T) {
	fresh(t)
	up := newFakeMiniMax(t)
	minimaxProvider(t, "minimax", "minimax", up)
	s := New()
	code, _, raw, _ := request(t, s, http.MethodPost, "/v1/videos", "application/json", `{"model":"minimax/MiniMax-H3","prompt":"the kite falls","input_reference":"data:image/png;base64,cG5n","last_frame":"https://example.com/end.png"}`)
	if code != 200 {
		t.Fatalf("create: %d %s", code, raw)
	}
	_, bodies, _ := up.seen()
	if !strings.Contains(bodies[0], `"role":"first_frame"`) || !strings.Contains(bodies[0], `"role":"last_frame"`) {
		t.Fatalf("create body %s", bodies[0])
	}
	code, mixed, raw, _ := request(t, s, http.MethodPost, "/v1/videos", "application/json", `{"model":"minimax/MiniMax-H3","prompt":"x","input_reference":"data:image/png;base64,cG5n","reference_images":["data:image/png;base64,cG5n"]}`)
	if code != http.StatusBadRequest || !strings.Contains(errorOf(mixed), "not both") {
		t.Fatalf("mixed: %d %s", code, raw)
	}
	if paths, _, _ := up.seen(); len(paths) != 1 {
		t.Fatalf("MiniMax was asked: %v", paths)
	}
}

func TestMiniMaxComesAfterOtherVideomakers(t *testing.T) {
	grokSignedIn(t)
	newGrokMedia(t)
	up := newFakeMiniMax(t)
	minimaxProvider(t, "minimax", "minimax", up)
	if m := AutoVideomaker(); !strings.HasPrefix(m, "grok/") {
		t.Fatalf("auto videomaker %q", m)
	}
}

func TestMiniMaxVideoMovesPastATokenPlanKey(t *testing.T) {
	fresh(t)
	var mu sync.Mutex
	var auth []string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auth = append(auth, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") == "Bearer plan-key" {
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"type":"error","error":{"type":"permission_error","message":"token plan not support model (2061)","http_code":"403"}}`)
			return
		}
		io.WriteString(w, minimaxVideoCreateResponse)
	}))
	t.Cleanup(up.Close)
	was := isMiniMaxHost
	t.Cleanup(func() { isMiniMaxHost = was })
	host := strings.TrimPrefix(up.URL, "http://")
	isMiniMaxHost = func(h string) bool { return h == host }
	p, _ := provider.FromPreset("minimax")
	p.ID, p.Key, p.Chat, p.Anthropic = "minimax", "plan-key", up.URL+"/v1", up.URL+"/anthropic"
	p.Keys = []provider.KeyAccount{{Key: "plan-key"}, {Key: "payg-key"}}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	code, obj, raw, _ := request(t, New(), http.MethodPost, "/v1/videos", "application/json", `{"model":"minimax/MiniMax-H3","prompt":"a kite"}`)
	if code != 200 || !strings.HasSuffix(obj["id"].(string), "."+keyMark(provider.Provider{Key: "payg-key"})) {
		t.Fatalf("create: %d %s (asked with %v)", code, raw, auth)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(auth, []string{"Bearer plan-key", "Bearer payg-key"}) {
		t.Fatalf("asked with %v", auth)
	}
}
