package sessions

import (
	"testing"
	"time"
)

// The request ledger's call sources are raw file metadata only. The
// shipped build's native gate drops every one, and a Read of a source is
// refused, so no local conversation is parsed.
func TestCallSourcesClosedInTheShippedBuild(t *testing.T) {
	if sources := CallSources(); len(sources) != 0 {
		t.Fatalf("CallSources exposed local files: %+v", sources)
	}
	sources, identities := CallSourcesAndCodexIdentities()
	if len(sources) != 0 || len(identities) != 0 {
		t.Fatalf("gateway call sources exposed local files: %+v %+v", sources, identities)
	}
	if calls := ReadCallSource(CallSource{Path: t.TempDir() + "/rollout.jsonl", Agent: "codex", Size: 1, Modified: time.Now()}); len(calls) != 0 {
		t.Fatalf("ReadCallSource read a local file: %+v", calls)
	}
}

// CallCacheVersion is the cache key usage's request page and disk heatmap
// share with this package; it stays stable and names every raised parser.
func TestCallCacheVersionContract(t *testing.T) {
	version := CallCacheVersion()
	if version == "" || CallCacheVersion() != version {
		t.Fatalf("call cache version %q", version)
	}
}
