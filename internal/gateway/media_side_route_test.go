package gateway

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/usage"
)

// sideRouteTestRow is the one ledger row of op, which names the route
// Routing must show for that request.
func sideRouteTestRow(t *testing.T, op string) usage.Record {
	t.Helper()
	var got []usage.Record
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		got = got[:0]
		for _, r := range usage.Load(time.Time{}) {
			if r.Operation == op {
				got = append(got, r)
			}
		}
		if len(got) == 1 {
			return got[0]
		}
	}
	t.Fatalf("%d usage rows of %s, want 1: %+v", len(got), op, got)
	return usage.Record{}
}

func sideRouteTest(t *testing.T, s *Server, row usage.Record, provider, asked, model string) {
	t.Helper()
	routes := s.Trace(context.Background(), 0, 0).Routes
	if len(routes) != 1 {
		t.Fatalf("Routing lists %d routes, want the request's one: %+v", len(routes), routes)
	}
	tr := routes[0]
	sideRouteTestTrace(t, tr, row, provider, asked, model)
	if tr.Tokens != row.Input+row.Output || len(tr.Usage) != 1 || tr.Usage[0].Provider != provider {
		t.Fatalf("route tokens %d usage %+v, row %+v", tr.Tokens, tr.Usage, row)
	}
}

func sideRouteTestTrace(t *testing.T, tr Route, row usage.Record, provider, asked, model string) {
	t.Helper()
	if !tr.Done || tr.ID == 0 || tr.ID != row.RouteID || tr.Kind != "" {
		t.Fatalf("route %+v isn't the one usage names (%d)", tr, row.RouteID)
	}
	if tr.Agent != row.Agent || tr.Session != row.Session || tr.Status != row.Status || tr.Provider != provider || tr.Model != asked {
		t.Fatalf("route %+v doesn't say what its usage row does: %+v", tr, row)
	}
	if len(tr.Tries) != 1 || tr.Tries[0].ID != provider || tr.Tries[0].Model != model || !tr.Tries[0].Done || tr.Tries[0].Status != row.Status {
		t.Fatalf("tries %+v", tr.Tries)
	}
	found := false
	for _, w := range tr.Order {
		found = found || w.ID == provider && w.Model == model
	}
	if !found {
		t.Fatalf("the try has no seat in order %+v", tr.Order)
	}
}

// The image, video and retrieval APIs write usage rows; those side
// requests must also appear once on Routing, with their tries and the
// same route id and tokens the ledger names. An image and a video start
// are one route each; a video's polls and download are none.
func TestMediaSideRoutesAreOnRouting(t *testing.T) {
	t.Run("image", func(t *testing.T) {
		s, _ := easeled(t)
		code, _, raw := postImages(t, s, "/v1/images/generations", "application/json", `{"model":"art/gpt-image-1","prompt":"a magpie"}`)
		if code != 200 {
			t.Fatalf("%d %s", code, raw)
		}
		sideRouteTest(t, s, sideRouteTestRow(t, "generate_content"), "art", "art/gpt-image-1", "gpt-image-1")
	})
	t.Run("video", func(t *testing.T) {
		newGrokMedia(t)
		s := New()
		code, obj, raw, _ := request(t, s, "POST", "/v1/videos", "application/json", `{"model":"grok/grok-imagine-video","prompt":"a kite sways"}`)
		if code != 200 {
			t.Fatalf("%d %s", code, raw)
		}
		id, _ := obj["id"].(string)
		for range 3 {
			if code, _, raw, _ = request(t, s, "GET", "/v1/videos/"+id, "", ""); code != 200 {
				t.Fatalf("poll %d %s", code, raw)
			}
		}
		if code, _, raw, _ = request(t, s, "GET", "/v1/videos/"+id+"/content", "", ""); code != 200 {
			t.Fatalf("content %d %s", code, raw)
		}
		row := sideRouteTestRow(t, "generate_content")
		routes := s.Trace(context.Background(), 0, 0).Routes
		if len(routes) != 1 {
			t.Fatalf("Routing lists %d routes, want the one video start: %+v", len(routes), routes)
		}
		sideRouteTestTrace(t, routes[0], row, "grok", "grok/grok-imagine-video", "grok-imagine-video")
	})
	for _, tc := range []struct{ path, op, body, model string }{
		{"/v1/embeddings", "embeddings", `{"model":"lib/embed-1","input":["hello"]}`, "embed-1"},
		{"/v1/rerank", "rerank", `{"model":"lib/rerank-1","query":"q","documents":["a","b"]}`, "rerank-1"},
	} {
		t.Run(tc.op, func(t *testing.T) {
			s, _ := shelved(t)
			if code, raw := postRetrieval(t, s, tc.path, tc.body); code != 200 {
				t.Fatalf("%d %s", code, raw)
			}
			var asked struct{ Model string }
			json.Unmarshal([]byte(tc.body), &asked)
			sideRouteTest(t, s, sideRouteTestRow(t, tc.op), "lib", asked.Model, tc.model)
		})
	}
}

// A refused side request has a route too, so a failure shown in Usage can
// be followed on Routing to the vendor and model that returned it.
func TestFailedMediaSideRouteKeepsItsError(t *testing.T) {
	s, _ := shelved(t)
	if code, raw := postRetrieval(t, s, "/v1/embeddings", `{"model":"lib/chat-model","input":"hi"}`); code != 400 {
		t.Fatalf("%d %s", code, raw)
	}
	row := sideRouteTestRow(t, "embeddings")
	routes := s.Trace(context.Background(), 0, 0).Routes
	if len(routes) != 1 {
		t.Fatalf("Routing lists %d routes, want 1: %+v", len(routes), routes)
	}
	tr := routes[0]
	if !tr.Done || tr.ID != row.RouteID || tr.Status != 400 || !strings.Contains(tr.Error, "chat-model is not an embedding model") {
		t.Fatalf("route %+v, row %+v", tr, row)
	}
}
