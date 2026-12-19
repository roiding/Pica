package usage

import (
	"bufio"
	"crypto/sha256"
	"embed"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
)

// logDiskBinary names the code log-v1.bin was written by, so a change to
// how gateway records become rows does not silently reuse a stale cache.
var logDiskBinary = sync.OnceValue(func() string {
	return sourceKey(logSource, "log")
})

// sourceKey is a hash of salt and src's files, or the binary's own name
// when they can't be read, as it was.
func sourceKey(src embed.FS, salt string) string {
	binary := func() string {
		exe, err := os.Executable()
		if err != nil {
			return ""
		}
		return statKey(exe)
	}
	names, err := fs.Glob(src, "*.go")
	if err != nil || len(names) == 0 {
		return binary()
	}
	h := sha256.New()
	io.WriteString(h, salt)
	for _, name := range names { // in lexical order
		b, err := src.ReadFile(name)
		if err != nil {
			return binary()
		}
		fmt.Fprintf(h, "\x00%s\x00%d\x00", name, len(b))
		h.Write(b)
	}
	return fmt.Sprintf("source %x", h.Sum(nil))
}

// logSource is the files a log is read into blocks, kept and read back
// through.
//
//go:embed block_price.go catalog_asks.go client_agents.go codex_actors.go codex_identity.go gateway_alias.go ledger.go log_change_darwin.go log_change_linux.go log_change_other.go log_change_windows.go log_disk.go log_file.go log_file_other.go log_index.go probes.go refset.go request_cells.go request_disk.go request_disk_map_other.go request_disk_map_unix.go request_page.go request_snapshot.go served.go usage.go
var logSource embed.FS

// appendDiskString writes s as a length-prefixed string.
func appendDiskString(b []byte, s string) []byte {
	b = binary.AppendUvarint(b, uint64(len(s)))
	return append(b, s...)
}

// diskEntry is c as an entry, appended to b[:0], or nil when it can't be
// kept: a chunk of another computer's day, or one whose times are in a
// zone that can't be named again.
func diskEntry(b []byte, c *rowChunk) []byte {
	if c.Computer != "" {
		return nil
	}
	archive, locations := c.Archive, c.Locations
	if len(archive) == 0 {
		archive, locations = c.encode(func([]byte) bool { return true })
	}
	b = b[:0]
	put := func(v uint64) { b = binary.AppendUvarint(b, v) }
	s := c.Source
	for _, t := range []string{s.Path, s.Key, s.Agent} {
		b = appendDiskString(b, t)
	}
	put(uint64(s.Size))
	put(uint64(s.Modified.UnixNano()))
	put(uint64(c.Count))
	latest := int64(0)
	if !c.Latest.IsZero() {
		latest = c.Latest.UnixNano()
	}
	put(uint64(latest))
	put(uint64(len(locations)))
	for _, loc := range locations {
		name, offset := time.Unix(0, 0).In(loc).Zone()
		if loc == time.Local {
			name = "Local"
		} else if loc != time.UTC && loc.String() != name {
			name = "@" + loc.String()
		}
		b = appendDiskString(b, name)
		put(uint64(int64(offset)))
	}
	put(uint64(c.codexActors.len()))
	for i := range c.codexActors.len() {
		b = appendDiskString(b, c.codexActors.at(i))
	}
	put(uint64(len(archive)))
	if !readMapped(c.mapped, func() { b = append(b, archive...) }) {
		return nil
	}
	return b
}

var errDiskEntry = errors.New("bad requests entry")

// readDiskEntry is the chunk an entry holds. Legacy local-session entries
// can still be on disk; keeping the decoder lets old log caches be read.
func readDiskEntry(b []byte) (*rowChunk, error) {
	take := func() uint64 {
		n, k := binary.Uvarint(b)
		if k <= 0 {
			b = nil
			return 0
		}
		b = b[k:]
		return n
	}
	text := func() (string, bool) {
		n := take()
		if b == nil || n > uint64(len(b)) {
			return "", false
		}
		s := string(b[:n])
		b = b[n:]
		return s, true
	}
	c := &rowChunk{}
	var ok [3]bool
	c.Source.Path, ok[0] = text()
	c.Source.Key, ok[1] = text()
	c.Source.Agent, ok[2] = text()
	if ok != [3]bool{true, true, true} {
		return nil, errDiskEntry
	}
	c.Source.Size = int64(take())
	c.Source.Modified = time.Unix(0, int64(take()))
	c.Count = int(take())
	if latest := int64(take()); latest != 0 {
		c.Latest = time.Unix(0, latest).In(time.Local)
	}
	n := take()
	if b == nil || n > uint64(len(b)) {
		return nil, errDiskEntry
	}
	for range n {
		name, good := text()
		offset := int(int64(take()))
		if !good || b == nil {
			return nil, errDiskEntry
		}
		var loc *time.Location
		switch {
		case name == "Local":
			loc = time.Local
		case name == "UTC":
			loc = time.UTC
		case len(name) > 0 && name[0] == '@':
			l, err := time.LoadLocation(name[1:])
			if err != nil {
				return nil, err
			}
			loc = l
		default:
			loc = time.FixedZone(name, offset)
		}
		c.Locations = append(c.Locations, loc)
	}
	n = take()
	if b == nil || n > uint64(len(b)) {
		return nil, errDiskEntry
	}
	for range n {
		actor, good := text()
		if !good {
			return nil, errDiskEntry
		}
		c.codexActors.add(actor)
	}
	n = take()
	if b == nil || n != uint64(len(b)) || n == 0 {
		return nil, errDiskEntry
	}
	c.Archive = b
	c.Bytes = int64(len(b)+len(c.Locations)*8) + c.codexActors.bytes()
	return c, nil
}

// diskMapping is the file mapped into memory, where the system can map
// it: the chunks read from it are of its pages, not of the heap.
type diskMapping struct {
	data  []byte
	spill bool
}

// diskUnmapped, in tests, is told each time a mapping is let go of.
var diskUnmapped atomic.Pointer[func()]

// readMapped runs fn, which reads m's pages (none, with m nil). A fault
// reading them, the file cut short under the mapping by another program,
// is false and not a crash: magpie only ever renames a new file over it.
func readMapped(m *diskMapping, fn func()) (ok bool) {
	if m == nil {
		fn()
		return true
	}
	defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
	defer func() {
		if r := recover(); r != nil {
			if _, fault := r.(runtime.Error); !fault {
				panic(r)
			}
			ok = false
		}
	}()
	fn()
	runtime.KeepAlive(m)
	return true
}

// cutDiskEntry is nextDiskEntry of b, and what follows it. The entry can't
// be appended to in place: b may be a read-only mapping.
func cutDiskEntry(b []byte) (entry, rest []byte, ok bool) {
	n, k := binary.Uvarint(b)
	if k <= 0 || n == 0 || n > 256<<20 || uint64(len(b)-k) < 4+n {
		return nil, nil, false
	}
	sum := binary.LittleEndian.Uint32(b[k:])
	end := k + 4 + int(n)
	entry = b[k+4 : end : end]
	if crc32.ChecksumIEEE(entry) != sum {
		return nil, nil, false
	}
	return entry, b[end:], true
}

func nextDiskEntry(r *bufio.Reader) ([]byte, bool) {
	n, err := binary.ReadUvarint(r)
	if err != nil || n == 0 || n > 256<<20 {
		return nil, false
	}
	var sum [4]byte
	if _, err := io.ReadFull(r, sum[:]); err != nil {
		return nil, false
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil || crc32.ChecksumIEEE(b) != binary.LittleEndian.Uint32(sum[:]) {
		return nil, false
	}
	return b, true
}

func writeDiskEntry(w *bufio.Writer, b []byte) error {
	var head [binary.MaxVarintLen64 + 4]byte
	n := binary.PutUvarint(head[:], uint64(len(b)))
	binary.LittleEndian.PutUint32(head[n:], crc32.ChecksumIEEE(b))
	if _, err := w.Write(head[:n+4]); err != nil {
		return err
	}
	_, err := w.Write(b)
	return err
}
