package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
)

// Pica keeps a gateway key's MaxConcurrency as a lane of its own: a third
// streaming chat waits for a slot, leaves the queue when its caller hangs
// up, and holds the slot until the reply is read to its end. A key set to
// queue none is refused before any provider is asked.
func TestPicaKeySlotsQueueCancelAndNoQueue(t *testing.T) {
	fresh(t)
	v := &slowVendor{release: map[string]chan struct{}{}, quit: make(chan struct{})}
	up := httptest.NewServer(v)
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "pica-slow", Name: "Pica Slow", Key: "k", Models: []string{"m"}, Chat: up.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	keys, secrets := newCaller(t, "Pica Team", "Pica Other")
	team := keys[0]
	if _, err := access.Update("concurrency-key", access.Change{Key: team.ID, MaxConcurrency: 2}); err != nil {
		t.Fatal(err)
	}
	s := New()
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = "192.168.1.9:5000"
		lanGuard(s.Handler()).ServeHTTP(w, r)
	}))
	t.Cleanup(gw.Close)
	// A failed assertion must release vendor handlers before Server.Close waits
	// for their streams to finish.
	t.Cleanup(func() { close(v.quit) })
	lane := func() Lane { return s.KeyLanes()[team.ID] }

	type reply struct {
		tag, body string
		status    int
		retry     string
		err       error
	}
	replies := make(chan reply, 8)
	send := func(ctx context.Context, secret, tag string) {
		body := `{"model":"pica-slow/m","stream":true,"messages":[{"role":"user","content":"` + tag + `"}]}`
		go func() {
			req, err := http.NewRequestWithContext(ctx, "POST", gw.URL+"/v1/chat/completions", strings.NewReader(body))
			if err != nil {
				replies <- reply{tag: tag, err: err}
				return
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+secret)
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				replies <- reply{tag: tag, err: err}
				return
			}
			b, err := io.ReadAll(res.Body)
			res.Body.Close()
			replies <- reply{tag: tag, body: string(b), status: res.StatusCode, retry: res.Header.Get("Retry-After"), err: err}
		}()
	}

	send(context.Background(), secrets[0], "a")
	within(t, "a at the vendor", func() bool { return len(v.seen()) == 1 })
	send(context.Background(), secrets[0], "b")
	within(t, "b at the vendor", func() bool { return len(v.seen()) == 2 })
	send(context.Background(), secrets[0], "c")
	within(t, "c queued", func() bool { return lane().Waiting == 1 })
	if l := lane(); l.Busy != 2 || l.Limit != 2 {
		t.Fatalf("key lane = %+v, want two out and one waiting", l)
	}

	send(context.Background(), secrets[1], "other")
	within(t, "another key at the vendor", func() bool { return slices.Contains(v.seen(), "other") })
	close(v.gate("other"))
	if r := <-replies; r.tag != "other" || r.err != nil || !strings.Contains(r.body, "[DONE]") {
		t.Fatalf("another key's reply = %+v", r)
	}
	if _, ok := s.KeyLanes()[keys[1].ID]; ok {
		t.Fatal("a key with no cap has a lane")
	}

	ctx, cancel := context.WithCancel(context.Background())
	send(ctx, secrets[0], "gone")
	within(t, "gone queued", func() bool { return lane().Waiting == 2 })
	cancel()
	within(t, "gone left the queue", func() bool { return lane().Waiting == 1 })
	if r := <-replies; r.tag != "gone" || r.err == nil {
		t.Fatalf("the canceled request was answered: %+v", r)
	}

	close(v.gate("a"))
	if r := <-replies; r.tag != "a" || r.err != nil || !strings.Contains(r.body, "[DONE]") {
		t.Fatalf("a = %+v", r)
	}
	within(t, "c at the vendor", func() bool { return slices.Contains(v.seen(), "c") })
	for _, tag := range []string{"b", "c"} {
		close(v.gate(tag))
		r := <-replies
		if r.tag != tag || r.err != nil || !strings.Contains(r.body, "[DONE]") {
			t.Fatalf("%s = %+v", tag, r)
		}
	}
	if got := v.seen(); slices.Contains(got, "gone") {
		t.Fatalf("the canceled request reached the vendor: %v", got)
	}
	within(t, "every key slot back", func() bool { return len(s.KeyLanes()) == 0 })

	on := true
	if _, err := access.Update("concurrency-key", access.Change{Key: team.ID, MaxConcurrency: 2, NoQueue: &on}); err != nil {
		t.Fatal(err)
	}
	send(context.Background(), secrets[0], "held")
	within(t, "held at the vendor", func() bool { return slices.Contains(v.seen(), "held") })
	send(context.Background(), secrets[0], "held-second")
	within(t, "second slot at the vendor", func() bool { return slices.Contains(v.seen(), "held-second") })
	if l := lane(); l.Busy != 2 || l.Waiting != 0 {
		t.Fatalf("full no-queue lane = %+v, want two out and none waiting", l)
	}
	send(context.Background(), secrets[0], "over")
	select {
	case r := <-replies:
		if r.status != http.StatusTooManyRequests || r.retry == "" || !strings.Contains(r.body, "queue none") || !strings.Contains(r.body, "Pica Team") {
			t.Fatalf("no-queue reply = %+v", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("an over-limit request queued: lane %+v", lane())
	}
	if l := lane(); l.Waiting != 0 || l.Busy != 2 {
		t.Fatalf("no-queue lane = %+v, want two out and none waiting", l)
	}
	if slices.Contains(v.seen(), "over") {
		t.Fatalf("a no-queue refusal reached the vendor: %v", v.seen())
	}
	close(v.gate("held"))
	if r := <-replies; r.tag != "held" || r.err != nil {
		t.Fatalf("held = %+v", r)
	}
	close(v.gate("held-second"))
	if r := <-replies; r.tag != "held-second" || r.err != nil {
		t.Fatalf("held-second = %+v", r)
	}
	within(t, "every key slot back after no-queue", func() bool { return len(s.KeyLanes()) == 0 })
}

// Pica holds an eager route at the key's cap before its handler begins,
// and a key issued under another waits for its issuer's slot too.
func TestPicaKeySlotsEagerAndIssuer(t *testing.T) {
	fresh(t)
	var mu sync.Mutex
	gates := map[string]chan struct{}{}
	gate := func(tag string) chan struct{} {
		mu.Lock()
		defer mu.Unlock()
		if gates[tag] == nil {
			gates[tag] = make(chan struct{})
		}
		return gates[tag]
	}
	mux := &routeMux{ServeMux: http.NewServeMux()}
	mux.HandleFunc("POST /v1/embeddings", func(w http.ResponseWriter, r *http.Request) {
		<-gate(r.URL.Query().Get("t"))
	})
	s := New()
	h := s.keySlots(mux, mux)
	parent := access.Identity{KeyID: "pica-parent", KeyName: "Pica Parent", MaxConcurrency: 1}
	child := access.Identity{KeyID: "pica-child", KeyName: "Pica Child", Issuer: &parent}
	done := make(chan string, 3)
	send := func(ctx context.Context, who access.Identity, tag string) {
		go func() {
			r := httptest.NewRequestWithContext(access.WithIdentity(ctx, who), "POST", "/v1/embeddings?t="+tag, strings.NewReader("{}"))
			h.ServeHTTP(httptest.NewRecorder(), r)
			done <- tag
		}()
	}
	send(context.Background(), parent, "parent")
	within(t, "the parent's slot taken", func() bool { return s.KeyLanes()["pica-parent"].Busy == 1 })
	send(context.Background(), child, "issued")
	within(t, "the issued key waits on its issuer", func() bool { return s.KeyLanes()["pica-parent"].Waiting == 1 })
	ctx, cancel := context.WithCancel(context.Background())
	send(ctx, parent, "gone")
	within(t, "gone queued", func() bool { return s.KeyLanes()["pica-parent"].Waiting == 2 })
	cancel()
	if tag := <-done; tag != "gone" {
		t.Fatalf("%s returned first", tag)
	}
	close(gate("parent"))
	if tag := <-done; tag != "parent" {
		t.Fatalf("%s returned second", tag)
	}
	close(gate("issued"))
	if tag := <-done; tag != "issued" {
		t.Fatalf("%s returned last", tag)
	}
	within(t, "every key slot back", func() bool { return len(s.KeyLanes()) == 0 })
}
