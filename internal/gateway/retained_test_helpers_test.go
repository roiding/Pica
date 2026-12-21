package gateway

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/usage"
)

const routeWord = "百度"

// lanServer serves s as it is to another computer on the LAN.
func lanServer(t *testing.T, s *Server) *httptest.Server {
	h := lanGuard(s.Handler())
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = "192.168.1.9:5000"
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(gw.Close)
	return gw
}

// keyCap gives the key id a MaxConcurrency of n.
func keyCap(t *testing.T, id string, n int) {
	t.Helper()
	if _, err := access.Update("concurrency-key", access.Change{Key: id, MaxConcurrency: n}); err != nil {
		t.Fatal(err)
	}
}

// usageRows waits for n usage rows of op, and answers those there are.
func usageRows(t *testing.T, op string, n int) []usage.Record {
	t.Helper()
	var got []usage.Record
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		got = got[:0]
		for _, r := range usage.Load(time.Time{}) {
			if r.Operation == op {
				got = append(got, r)
			}
		}
		if len(got) >= n {
			break
		}
	}
	return got
}
