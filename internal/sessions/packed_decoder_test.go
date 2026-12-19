package sessions

import (
	"bytes"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/klauspost/compress/zstd"
)

// A packed session file is decompressed through a decoder kept between
// reads, not one made for each. A decoder made fresh allocates its window
// (the Codex app packs rollouts with a 2 MiB one, which a low-memory
// decoder holds in 3 MiB) and its block buffers on every open: a live
// magpie's first read of 11,591 packed rollouts allocated 75 GB in zstd
// alone, 64.5 GB of it windows.

// packedWords is the text a fixture's lines are made of: varied enough
// that it packs about as well as a real rollout does.
var packedWords = strings.Fields(`the a session file read whole again when it changes go test run build error output line tool call model reply token cache input
	function package import return struct func var const if else for range map slice string byte int64 nil true false defer lock unlock
	assistant user message content text type payload timestamp response item event turn context compact usage effort medium high`)

// codexRollout writes a Codex rollout of about size bytes, as the Codex app
// writes it and then packs it: one frame with a 2 MiB window.
func codexRollout(t testing.TB, dir string, size int) string {
	t.Helper()
	r := rand.New(rand.NewSource(1))
	var b bytes.Buffer
	b.WriteString(`{"timestamp":"2026-09-20T07:48:28.000Z","type":"session_meta","payload":{"id":"01a0bdc9-b5fd-7e63-9658-68bc8dce5ecd","cwd":"/Users/me/work/app","originator":"codex_cli_rs","cli_version":"0.99.0"}}` + "\n")
	text := func(n int) string {
		var s strings.Builder
		for s.Len() < n {
			s.WriteString(packedWords[r.Intn(len(packedWords))])
			s.WriteByte(' ')
		}
		return s.String()
	}
	for i := 0; b.Len() < size; i++ {
		ts := fmt.Sprintf("2026-09-20T%02d:%02d:%02d.%03dZ", 8+i/3600%12, i/60%60, i%60, i%1000)
		switch i % 4 {
		case 0:
			fmt.Fprintf(&b, `{"timestamp":%q,"type":"turn_context","payload":{"turn_id":"turn_%d","cwd":"/Users/me/work/app","model":"gpt-5.5","effort":"medium"}}`+"\n", ts, i)
		case 1:
			fmt.Fprintf(&b, `{"timestamp":%q,"type":"response_item","payload":{"type":"function_call_output","call_id":"call_%d","output":%q}}`+"\n", ts, i, text(2000+r.Intn(30000)))
		case 2:
			fmt.Fprintf(&b, `{"timestamp":%q,"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":%q}]}}`+"\n", ts, text(200+r.Intn(2000)))
		case 3:
			fmt.Fprintf(&b, `{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":%d,"cached_input_tokens":%d,"output_tokens":%d,"reasoning_output_tokens":0,"total_tokens":%d},"last_token_usage":{"input_tokens":%d,"cached_input_tokens":0,"output_tokens":%d,"reasoning_output_tokens":0,"total_tokens":%d}}}}`+"\n", ts, i*1000, i*900, i*10, i*1010, 1000, 10, 1010)
		}
	}
	var out bytes.Buffer
	w, err := zstd.NewWriter(&out, zstd.WithWindowSize(2<<20), zstd.WithEncoderCRC(true))
	if err != nil {
		t.Fatal(err)
	}
	w.Write(b.Bytes())
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "rollout-2026-09-20T15-48-28-01a0bdc9-b5fd-7e63-9658-68bc8dce5ecd.jsonl.zst")
	if err := os.WriteFile(p, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// allocated is the bytes fn allocates a call, the least of n calls after
// a first one. TotalAlloc counts every goroutine in the process, so
// another test's leftover work lands on whichever call it overlaps; a
// decoder made anew lands on every call, and the least still shows it.
func allocated(n int, fn func()) uint64 {
	fn()
	least := ^uint64(0)
	for i := 0; i < n; i++ {
		var a, b runtime.MemStats
		runtime.ReadMemStats(&a)
		fn()
		runtime.ReadMemStats(&b)
		least = min(least, b.TotalAlloc-a.TotalAlloc)
	}
	return least
}

func packedContents(path string) ([]byte, error) {
	r, err := openLines(path)
	if err != nil {
		return nil, err
	}
	contents, readErr := io.ReadAll(r)
	closeErr := r.Close()
	if readErr != nil {
		return nil, readErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return contents, nil
}

func readPacked(t testing.TB, path string) []byte {
	t.Helper()
	contents, err := packedContents(path)
	if err != nil {
		t.Fatal(err)
	}
	return contents
}

func discardPacked(t testing.TB, path string) {
	t.Helper()
	r, err := openLines(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, r); err != nil {
		r.Close()
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
}

// A packed rollout read again allocates no window and no block buffers of
// its own: well under the 3 MiB its window alone took each time.
func TestPackedOpenLinesKeepsItsDecoder(t *testing.T) {
	if raceOn {
		t.Skip("-race lets a pool's decoders go")
	}
	p := codexRollout(t, t.TempDir(), 8<<20)
	want := len(readPacked(t, p))
	got := allocated(5, func() { discardPacked(t, p) })
	t.Logf("a packed rollout read: %d bytes", got)
	if got > 512<<10 {
		t.Fatalf("a packed rollout read allocated %d bytes: its decoder is made anew", got)
	}
	if gotContents := len(readPacked(t, p)); gotContents != want {
		t.Fatalf("read %d bytes, then %d", want, gotContents)
	}
}

// What a packed file's lines are, read through a decoder kept between
// reads, is what a decoder made for it alone reads: a file read after
// another, larger one, and one cut short, come out the same.
func TestPackedOpenLinesSameThroughAKeptDecoder(t *testing.T) {
	dir := t.TempDir()
	big := codexRollout(t, dir, 3<<20)
	small := filepath.Join(dir, "small.jsonl.zst")
	enc, _ := zstd.NewWriter(nil)
	os.WriteFile(small, enc.EncodeAll([]byte("{\"a\":1}\n{\"b\":2}\n{\"c\":"), nil), 0o644)
	enc.Close()
	whole := func(p string) []byte {
		raw, _ := os.ReadFile(p)
		d, _ := zstd.NewReader(bytes.NewReader(raw))
		defer d.Close()
		out, err := io.ReadAll(d)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	wants := map[string][]byte{big: whole(big), small: whole(small)}
	for i := 0; i < 3; i++ {
		for _, p := range []string{big, small} {
			if got := readPacked(t, p); !bytes.Equal(got, wants[p]) {
				t.Fatalf("%s differs after reusing a decoder", filepath.Base(p))
			}
		}
	}
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for _, p := range []string{big, small, big} {
				got, err := packedContents(p)
				if err != nil {
					errs <- fmt.Errorf("reader %d: %s: %w", g, filepath.Base(p), err)
					return
				}
				if !bytes.Equal(got, wants[p]) {
					errs <- fmt.Errorf("reader %d: %s differs", g, filepath.Base(p))
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}
}

func BenchmarkOpenLines(b *testing.B) {
	p := codexRollout(b, b.TempDir(), 8<<20)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		discardPacked(b, p)
	}
}
