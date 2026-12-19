package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/otlp"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// fastOTel has the exporter read the agents' transcripts and send what it
// holds within a fraction of a second, not every 2s and 5s, so a test that
// waits for an export doesn't wait seconds (#1654).
func fastOTel(t *testing.T) {
	every, sessionsEvery := otlp.OTelEvery, otlp.OTelSessionsEvery
	otlp.OTelEvery, otlp.OTelSessionsEvery = 200*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { otlp.OTelEvery, otlp.OTelSessionsEvery = every, sessionsEvery })
}

// otelX is the OTLP exporter these tests observe the gateway with.
var otelX = otlp.New()

// startOTel registers otelX as the gateway's observer and serves it, as
// plugins/otel does while it is on and ListenAndServe does as it starts.
func startOTel() func() {
	remove := usage.Observe(otelX)
	stop := usage.ServeObservers()
	return func() { stop(); remove() }
}

// otelExports takes every export the collector has received once stop() has
// flushed, as trace exports and metric exports. A request that outlasts an
// export interval has its attempt spans sent in one export and its root in
// the next (#1794), so a test reads them all, never only the first.
func otelExports(received chan []byte) (traces, metrics [][]byte) {
	for len(received) > 0 {
		b := <-received
		if strings.Contains(string(b), `"resourceMetrics"`) {
			metrics = append(metrics, b)
		} else {
			traces = append(traces, b)
		}
	}
	return traces, metrics
}

func TestOTelExportsGatewayUsageWithoutContent(t *testing.T) {
	f := &fake{ctype: "application/json", reply: `{"id":"c1","model":"m1","choices":[{"message":{"role":"assistant","content":"PRIVATE-REPLY"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`}
	setup(t, provider.Chat, f)
	received := make(chan string, 1)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		received <- string(b)
		io.WriteString(w, `{}`)
	}))
	defer collector.Close()
	t.Setenv("MAGPIE_OTEL_ENABLED", "true")
	t.Setenv("MAGPIE_OTEL_ENDPOINT", collector.URL)
	t.Setenv("MAGPIE_OTEL_HEADERS", "")
	t.Setenv("MAGPIE_OTEL_METRICS", "false")
	fastOTel(t)
	stop := startOTel()
	t.Cleanup(stop)
	code, body := post(t, "/v1/chat/completions", `{"model":"m1","messages":[{"role":"user","content":"PRIVATE-PROMPT"}]}`)
	if code != 200 || !strings.Contains(body, "PRIVATE-REPLY") {
		t.Fatalf("gateway: %d %s", code, body)
	}
	stop()
	select {
	case exported := <-received:
		if strings.Contains(exported, "PRIVATE-") || !strings.Contains(exported, `"magpie.route.id"`) || !strings.Contains(exported, `"intValue":"10"`) {
			t.Fatalf("export: %s", exported)
		}
	case <-time.After(time.Second):
		t.Fatal("gateway usage was not exported")
	}
}

// A request with a gateway key carries the key's name on its root span,
// each attempt span and their metrics (magpie.gateway_key.name), never the
// key's id or secret; one without a key carries no such attribute.
func TestOTelExportsGatewayKeyName(t *testing.T) {
	for _, keyed := range []bool{true, false} {
		t.Run(fmt.Sprint(keyed), func(t *testing.T) {
			plan := &fake{ctype: "application/json", code: 429, reply: `{"error":{"message":"busy"}}`}
			spare := &fake{ctype: "application/json", reply: `{"id":"ok","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5}}`}
			twoProviders(t, plan, spare)
			received := make(chan []byte, 64)
			collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				received <- b
				io.WriteString(w, `{}`)
			}))
			defer collector.Close()
			t.Setenv("MAGPIE_OTEL_ENABLED", "true")
			t.Setenv("MAGPIE_OTEL_ENDPOINT", collector.URL)
			t.Setenv("MAGPIE_OTEL_HEADERS", "")
			t.Setenv("MAGPIE_OTEL_METRICS", "true")
			t.Setenv("MAGPIE_OTEL_BODIES", "false")
			fastOTel(t)
			stop := startOTel()
			t.Cleanup(stop)
			req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(chatReq))
			req.RemoteAddr = "192.168.1.5:1234"
			if keyed {
				req = req.WithContext(access.WithIdentity(req.Context(), access.Identity{KeyID: "PRIVATE-KEY-ID", KeyName: "alice-laptop"}))
			}
			response := httptest.NewRecorder()
			New().Handler().ServeHTTP(response, req)
			if response.Code != 200 {
				t.Fatalf("gateway: %d %s", response.Code, response.Body.String())
			}
			stop()
			traces, metricExports := otelExports(received)
			if len(metricExports) == 0 {
				t.Fatal("no metrics exported")
			}
			type attr struct {
				Key   string
				Value map[string]string
			}
			var spans [][]attr
			for _, exported := range traces {
				var wire struct {
					ResourceSpans []struct {
						ScopeSpans []struct{ Spans []struct{ Attributes []attr } }
					}
				}
				if err := json.Unmarshal(exported, &wire); err != nil {
					t.Fatal(err)
				}
				for _, rs := range wire.ResourceSpans {
					for _, ss := range rs.ScopeSpans {
						for _, s := range ss.Spans {
							spans = append(spans, s.Attributes)
						}
					}
				}
			}
			if len(spans) != 3 {
				t.Fatalf("want two attempts and a root, got %d spans", len(spans))
			}
			for i, attrs := range spans {
				name, n := "", 0
				for _, a := range attrs {
					if a.Key == "magpie.gateway_key.name" {
						name, n = a.Value["stringValue"], n+1
					}
				}
				if keyed && (n != 1 || name != "alice-laptop") || !keyed && n != 0 {
					t.Fatalf("span %d: gateway key name %q seen %d times, keyed=%v: %+v", i, name, n, keyed, attrs)
				}
			}
			all := string(bytes.Join(append(traces, metricExports...), []byte("\n")))
			if strings.Contains(all, "PRIVATE-KEY-ID") {
				t.Fatalf("gateway key id exported: %s", all)
			}
			points := strings.Count(all, `"key":"magpie.gateway_key.name","value":{"stringValue":"alice-laptop"}`)
			if keyed && points < 5 || !keyed && points != 0 {
				// 3 spans, plus the duration and token metrics' points
				t.Fatalf("gateway key name in %d places, keyed=%v: %s", points, keyed, all)
			}
		})
	}
}

// with bodies on (#538) the span carries the request and the reply as
// Langfuse's observation input and output — a stream's text put together,
// a secret in the request still masked — and with it off neither
func TestOTelExportsBodiesWhenOn(t *testing.T) {
	stream := "data: {\"id\":\"c1\",\"model\":\"m1\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"PRIVATE-\"}}]}\n\n" +
		"data: {\"id\":\"c1\",\"model\":\"m1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"REPLY\"},\"finish_reason\":\"stop\"}]}\n\n" +
		"data: {\"id\":\"c1\",\"model\":\"m1\",\"choices\":[],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5}}\n\ndata: [DONE]\n\n"
	for _, c := range []struct {
		name, bodies, ctype, reply, request string
	}{
		{"off", "false", "application/json", `{"id":"c1","model":"m1","choices":[{"message":{"role":"assistant","content":"PRIVATE-REPLY"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`, `{"model":"m1","messages":[{"role":"user","content":"PRIVATE-PROMPT"}]}`},
		{"on", "true", "application/json", `{"id":"c1","model":"m1","choices":[{"message":{"role":"assistant","content":"PRIVATE-REPLY"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`, `{"model":"m1","messages":[{"role":"user","content":"PRIVATE-PROMPT"}]}`},
		{"on, streamed", "true", "text/event-stream", stream, `{"model":"m1","stream":true,"messages":[{"role":"user","content":"PRIVATE-PROMPT"}]}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fake{ctype: c.ctype, reply: c.reply}
			setup(t, provider.Chat, f)
			received := make(chan string, 1)
			collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				received <- string(b)
				io.WriteString(w, `{}`)
			}))
			defer collector.Close()
			t.Setenv("MAGPIE_OTEL_ENABLED", "true")
			t.Setenv("MAGPIE_OTEL_ENDPOINT", collector.URL)
			t.Setenv("MAGPIE_OTEL_HEADERS", "")
			t.Setenv("MAGPIE_OTEL_METRICS", "false")
			t.Setenv("MAGPIE_OTEL_BODIES", c.bodies)
			fastOTel(t)
			stop := startOTel()
			t.Cleanup(stop)
			secret := "sk-ant-api03-" + strings.Repeat("Q7x", 30)
			request := strings.Replace(c.request, `"model":"m1"`, `"model":"m1","metadata":{"api_key":"`+secret+`"}`, 1)
			if code, body := post(t, "/v1/chat/completions", request); code != 200 || !strings.Contains(body, "REPLY") {
				t.Fatalf("gateway: %d %s", code, body)
			}
			stop()
			var exported string
			select {
			case exported = <-received:
			case <-time.After(time.Second):
				t.Fatal("gateway usage was not exported")
			}
			if strings.Contains(exported, secret) {
				t.Fatalf("secret exported: %s", exported)
			}
			attrs := map[string]string{}
			var wire struct {
				ResourceSpans []struct {
					ScopeSpans []struct {
						Spans []struct {
							Attributes []struct {
								Key   string            `json:"key"`
								Value map[string]string `json:"value"`
							} `json:"attributes"`
						} `json:"spans"`
					} `json:"scopeSpans"`
				} `json:"resourceSpans"`
			}
			if err := json.Unmarshal([]byte(exported), &wire); err != nil {
				t.Fatal(err)
			}
			for _, a := range wire.ResourceSpans[0].ScopeSpans[0].Spans[0].Attributes {
				attrs[a.Key] = a.Value["stringValue"]
			}
			in, out := attrs["langfuse.observation.input"], attrs["langfuse.observation.output"]
			if c.bodies == "false" {
				if in != "" || out != "" || strings.Contains(exported, "PRIVATE-") {
					t.Fatalf("bodies exported while off: %s", exported)
				}
				return
			}
			if !strings.Contains(in, `"content":"PRIVATE-PROMPT"`) {
				t.Fatalf("input: %q", in)
			}
			if c.ctype == "text/event-stream" {
				if out != "PRIVATE-REPLY" {
					t.Fatalf("streamed output: %q", out)
				}
			} else if !strings.Contains(out, `"content":"PRIVATE-REPLY"`) {
				t.Fatalf("output: %q", out)
			}
		})
	}
}

func TestOTelWaterfallIncludesUnbilledFallback(t *testing.T) {
	plan := &fake{ctype: "application/json", code: 429, reply: `{"error":{"message":"PRIVATE-ERROR"}}`}
	spare := &fake{ctype: "application/json", reply: `{"id":"ok","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5}}`}
	twoProviders(t, plan, spare)
	received := make(chan []byte, 64)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		received <- b
		io.WriteString(w, `{}`)
	}))
	defer collector.Close()
	t.Setenv("MAGPIE_OTEL_ENABLED", "true")
	t.Setenv("MAGPIE_OTEL_ENDPOINT", collector.URL)
	t.Setenv("MAGPIE_OTEL_HEADERS", "")
	t.Setenv("MAGPIE_OTEL_METRICS", "true")
	t.Setenv("MAGPIE_OTEL_BODIES", "false")
	fastOTel(t)
	stop := startOTel()
	t.Cleanup(stop)
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(chatReq))
	traceID, parentID := strings.Repeat("a", 32), strings.Repeat("b", 16)
	req.Header.Set("traceparent", "00-"+traceID+"-"+parentID+"-01")
	response := httptest.NewRecorder()
	New().Handler().ServeHTTP(response, req)
	if response.Code != 200 {
		t.Fatalf("gateway: %d %s", response.Code, response.Body.String())
	}
	stop()
	traces, metricExports := otelExports(received)
	type span struct {
		TraceID    string `json:"traceId"`
		SpanID     string `json:"spanId"`
		ParentID   string `json:"parentSpanId"`
		Start      string `json:"startTimeUnixNano"`
		End        string `json:"endTimeUnixNano"`
		Attributes []struct {
			Key   string
			Value map[string]string
		}
		Status struct{ Code int }
	}
	var spans []span
	for _, exported := range traces {
		if strings.Contains(string(exported), "PRIVATE-") {
			t.Fatalf("private data exported: %s", exported)
		}
		var wire struct {
			ResourceSpans []struct{ ScopeSpans []struct{ Spans []span } }
		}
		if err := json.Unmarshal(exported, &wire); err != nil {
			t.Fatal(err)
		}
		for _, rs := range wire.ResourceSpans {
			for _, ss := range rs.ScopeSpans {
				spans = append(spans, ss.Spans...)
			}
		}
	}
	if len(spans) != 3 {
		t.Fatalf("want two attempts and a root, in %d exports: %+v", len(traces), spans)
	}
	root := spans[2]
	if root.TraceID != traceID || root.ParentID != parentID || root.Status.Code != 0 {
		t.Fatalf("root: %+v", root)
	}
	for i, child := range spans[:2] {
		if child.TraceID != traceID || child.ParentID != root.SpanID || child.SpanID == root.SpanID || child.Start < root.Start || child.End > root.End {
			t.Fatalf("child %d: %+v, root %+v", i, child, root)
		}
	}
	if spans[0].Status.Code != 2 || spans[1].Status.Code != 0 {
		t.Fatalf("attempt statuses: %+v", spans)
	}
	for _, a := range root.Attributes {
		if strings.HasPrefix(a.Key, "gen_ai.usage.") {
			t.Fatalf("root duplicates usage: %+v", a)
		}
	}
	// Accounting remains one successful call; the failed attempt has its
	// handed-on row, with nothing billed.
	if records, handedOn := answersOf(usage.Load(time.Time{})); len(records) != 1 || records[0].Input != 10 ||
		len(handedOn) != 1 || handedOn[0].Status != 429 || handedOn[0].Input+handedOn[0].Output != 0 {
		t.Fatalf("ledger: %+v, handed on %+v", records, handedOn)
	}
	// Metric histograms count two attempts, not the request parent.
	if len(metricExports) == 0 {
		t.Fatal("no metrics exported")
	}
	for _, metrics := range metricExports {
		if strings.Contains(string(metrics), `"stringValue":""`) {
			t.Fatalf("root included in metrics: %s", metrics)
		}
	}
}

func TestOTelWaterfallFailureAndCancellation(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		name := "failure"
		if canceled {
			name = "canceled"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f := &fake{ctype: "application/json", code: 400, reply: `{"error":{"message":"invalid request"}}`}
			if canceled {
				f.refuse = func([]byte) (int, string) { cancel(); return 400, f.reply }
			}
			setup(t, provider.Chat, f)
			received := make(chan []byte, 64)
			collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				received <- b
				io.WriteString(w, `{}`)
			}))
			defer collector.Close()
			t.Setenv("MAGPIE_OTEL_ENABLED", "true")
			t.Setenv("MAGPIE_OTEL_ENDPOINT", collector.URL)
			t.Setenv("MAGPIE_OTEL_HEADERS", "")
			t.Setenv("MAGPIE_OTEL_METRICS", "false")
			t.Setenv("MAGPIE_OTEL_BODIES", "false")
			fastOTel(t)
			stop := startOTel()
			t.Cleanup(stop)
			req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"m1","messages":[{"role":"user","content":"hi"}]}`)).WithContext(ctx)
			New().Handler().ServeHTTP(httptest.NewRecorder(), req)
			stop()
			traces, _ := otelExports(received)
			if len(traces) == 0 {
				t.Fatal("no failure trace")
			}
			b := string(bytes.Join(traces, []byte("\n")))
			// a request its agent canceled while its try was out is no
			// failure, nor is the try (#2398): each says 499, and neither
			// is an error nor has an error type
			failed := 2
			if canceled {
				failed = 0
			}
			if strings.Count(b, `"code":2`) != failed || strings.Count(b, `"parentSpanId"`) != 1 {
				t.Fatalf("expected a child and its root, %d of them failed: %s", failed, b)
			}
			if canceled && (strings.Count(b, `"http.response.status_code","value":{"intValue":"499"}`) != 2 || strings.Contains(b, `"error.type"`)) {
				t.Fatalf("expected the child and root to say 499 with no error type: %s", b)
			}
		})
	}
}

// with bodies whole (#538) the export carries the request and reply entire,
// not the 256 KiB the Recent-calls page keeps, and no cut mark; with it off
// the first 256 KiB of each goes, cut, as before
func TestOTelExportsWholeBodiesWhenOn(t *testing.T) {
	big := strings.Repeat("A", 300<<10)
	reply := `{"id":"c1","model":"m1","choices":[{"message":{"role":"assistant","content":"` + big + `"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`
	request := `{"model":"m1","messages":[{"role":"user","content":"` + big + `"}]}`
	for _, c := range []struct {
		name   string
		whole  bool
		cut    bool
		stream bool
	}{
		{"cut", false, true, false},
		{"whole", true, false, false},
		{"cut streamed", false, true, true},
		{"whole streamed", true, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fake{ctype: "application/json", reply: reply}
			if c.stream {
				f.ctype = "text/event-stream"
				f.reply = "data: {\"choices\":[{\"delta\":{\"content\":\"" + big + "\"}}]}\n\ndata: [DONE]\n\n"
			}
			setup(t, provider.Chat, f)
			received := make(chan string, 1)
			collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				received <- string(b)
				io.WriteString(w, `{}`)
			}))
			defer collector.Close()
			t.Setenv("MAGPIE_OTEL_ENABLED", "true")
			t.Setenv("MAGPIE_OTEL_ENDPOINT", collector.URL)
			t.Setenv("MAGPIE_OTEL_HEADERS", "")
			t.Setenv("MAGPIE_OTEL_METRICS", "false")
			t.Setenv("MAGPIE_OTEL_BODIES", "true")
			t.Setenv("MAGPIE_OTEL_BODIES_WHOLE", fmt.Sprintf("%t", c.whole))
			fastOTel(t)
			stop := startOTel()
			t.Cleanup(stop)
			s := New()
			response := httptest.NewRecorder()
			s.Handler().ServeHTTP(response, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(request)))
			if response.Code != 200 || !strings.Contains(response.Body.String(), big) {
				t.Fatalf("gateway: %d", response.Code)
			}
			recent := s.Recent()
			if len(recent) != 1 {
				t.Fatalf("recent calls: %d, want 1", len(recent))
			}
			if recent[0].wholeIn != nil || recent[0].wholeOut != nil {
				t.Fatal("Recent calls retained whole OTel bodies")
			}
			if len(recent[0].RequestBody) != callBodyLimit || len(recent[0].ResponseBody) != callBodyLimit || !recent[0].RequestTruncated || !recent[0].ResponseTruncated {
				t.Fatal("Recent calls must retain only the truncated diagnostic bodies")
			}
			stop()
			var exported string
			select {
			case exported = <-received:
			case <-time.After(3 * time.Second):
				t.Fatal("gateway usage was not exported")
			}
			attrs := otelSpanAttrs(t, exported)
			in, out := attrs["langfuse.observation.input"], attrs["langfuse.observation.output"]
			if c.cut {
				if !strings.Contains(in, usage.BodyCut) || !strings.Contains(out, usage.BodyCut) {
					t.Fatalf("expected cut bodies, got in=%d out=%d", len(in), len(out))
				}
				return
			}
			if strings.Contains(in, usage.BodyCut) || strings.Contains(out, usage.BodyCut) {
				t.Fatalf("whole bodies were cut")
			}
			if len(in) < len(big) || len(out) < len(big) {
				t.Fatalf("short bodies: in=%d out=%d want at least %d", len(in), len(out), len(big))
			}
		})
	}
}

// otelSpanAttrs is the first span's string attributes in one exported batch.
func otelSpanAttrs(t *testing.T, exported string) map[string]string {
	t.Helper()
	var wire struct {
		ResourceSpans []struct {
			ScopeSpans []struct {
				Spans []struct {
					Attributes []struct {
						Key   string            `json:"key"`
						Value map[string]string `json:"value"`
					} `json:"attributes"`
				} `json:"spans"`
			} `json:"scopeSpans"`
		} `json:"resourceSpans"`
	}
	if err := json.Unmarshal([]byte(exported), &wire); err != nil {
		t.Fatal(err)
	}
	attrs := map[string]string{}
	for _, a := range wire.ResourceSpans[0].ScopeSpans[0].Spans[0].Attributes {
		attrs[a.Key] = a.Value["stringValue"]
	}
	return attrs
}

// Each attempt keeps its own complete body across fallback.
func TestOTelWholeWaterfallFallback(t *testing.T) {
	big := strings.Repeat("A", 300<<10)
	secret := "sk-ant-api03-" + strings.Repeat("Q7x", 30)
	plan := &fake{ctype: "application/json", code: 429, reply: `{"error":{"message":"` + big + `"}}`}
	spare := &fake{ctype: "application/json", reply: `{"choices":[{"message":{"content":"` + big + `"}}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`}
	twoProviders(t, plan, spare)
	received := make(chan string, 4)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		received <- string(b)
		io.WriteString(w, `{}`)
	}))
	defer collector.Close()
	t.Setenv("MAGPIE_OTEL_ENABLED", "true")
	t.Setenv("MAGPIE_OTEL_ENDPOINT", collector.URL)
	t.Setenv("MAGPIE_OTEL_HEADERS", "")
	t.Setenv("MAGPIE_OTEL_METRICS", "false")
	t.Setenv("MAGPIE_OTEL_BODIES", "true")
	t.Setenv("MAGPIE_OTEL_BODIES_WHOLE", "true")
	fastOTel(t)
	stop := startOTel()
	t.Cleanup(stop)
	request := `{"model":"plan/m1","messages":[{"role":"user","content":"` + big + `"}],"metadata":{"api_key":"` + secret + `"}}`
	if code, _ := post(t, "/v1/chat/completions", request); code != 200 {
		t.Fatalf("gateway: %d", code)
	}
	stop()
	exported := ""
	for len(received) > 0 {
		exported += <-received + "\n"
	}
	if strings.Contains(exported, secret) {
		t.Fatal("secret after capture limit leaked")
	}
	var wire struct {
		ResourceSpans []struct {
			ScopeSpans []struct {
				Spans []struct {
					ParentID   string `json:"parentSpanId"`
					SpanID     string `json:"spanId"`
					Attributes []struct {
						Key   string
						Value map[string]string
					}
				}
			}
		}
	}
	var spans []struct {
		ParentID   string `json:"parentSpanId"`
		SpanID     string `json:"spanId"`
		Attributes []struct {
			Key   string
			Value map[string]string
		}
	}
	for _, batch := range strings.Split(strings.TrimSpace(exported), "\n") {
		if err := json.Unmarshal([]byte(batch), &wire); err != nil {
			t.Fatal(err)
		}
		spans = append(spans, wire.ResourceSpans[0].ScopeSpans[0].Spans...)
	}
	if len(spans) != 3 {
		t.Fatalf("spans: %d", len(spans))
	}
	for i, span := range spans[:2] {
		attrs := map[string]string{}
		for _, a := range span.Attributes {
			attrs[a.Key] = a.Value["stringValue"]
		}
		for _, key := range []string{"langfuse.observation.input", "langfuse.observation.output"} {
			value := attrs[key]
			if !strings.Contains(value, big) || strings.Contains(value, usage.BodyCut) {
				t.Fatalf("attempt %d %s incomplete (%d bytes)", i, key, len(value))
			}
		}
		if span.ParentID != spans[2].SpanID {
			t.Fatal("wrong waterfall parent")
		}
	}
}

func TestOTelClaudeHelperClassification(t *testing.T) {
	for _, agent := range []string{"claude", "claude-desktop"} {
		for _, tc := range []struct{ body, kind, want string }{
			{`{"model":"claude-haiku","max_tokens":200,"messages":[]}`, "", "auxiliary"},
			{`{"model":"claude-sonnet","max_tokens":4096,"tools":[]}`, "", "auxiliary"},
			{`{"model":"claude-haiku","max_tokens":4096,"tools":[{"name":"Read"}]}`, "", ""},
			{`{"max_tokens":8192}`, "", ""},
			{`{"max_tokens":200}`, "title_generation", "title_generation"},
			{`{broken`, "", ""},
		} {
			if got := observedKind(agent, tc.kind, []byte(tc.body)); got != tc.want {
				t.Fatalf("%s %s: %q want %q", agent, tc.body, got, tc.want)
			}
		}
	}
	if got := observedKind("codex", "", []byte(`{"max_tokens":200}`)); got != "" {
		t.Fatal("Claude heuristic applied to Codex")
	}
}
