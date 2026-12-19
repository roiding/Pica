package sessions

import (
	"bytes"
	"os"
	"testing"

	"github.com/klauspost/compress/zstd"
)

// pack compresses a rollout to its .jsonl.zst, as the Codex app does, and
// takes the plain one away unless keep.
func pack(t *testing.T, path string, keep bool) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w, err := zstd.NewWriter(&out, zstd.WithEncoderCRC(true))
	if err != nil {
		t.Fatal(err)
	}
	w.Write(b)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(out.Bytes(), []byte{0x28, 0xb5, 0x2f, 0xfd}) {
		t.Fatal("not a zstd frame")
	}
	fi, _ := os.Stat(path)
	z := path + ".zst"
	if err := os.WriteFile(z, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(z, fi.ModTime(), fi.ModTime())
	if !keep {
		os.Remove(path)
	}
	return z
}
