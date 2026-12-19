//go:build !unix

package usage

// mapDiskFile maps nothing: on Windows a file mapped can't be renamed over,
// and the log cache is replaced by a rename. The file is read into memory.
const mapsFiles = false

func mapDiskFile(string) (*diskMapping, bool) { return nil, false }

func (m *diskMapping) read() {}
