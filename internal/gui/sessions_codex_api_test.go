package gui

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/usage"
)

const (
	gatewayAPIMainSession     = "main-a"
	gatewayAPIRemoteSession   = "gateway-only"
	gatewayAPIOldSession      = "old-thread"
	gatewayAPIClaudeSession   = "claude-only"
	gatewayAPIReportedSession = "reported-only"
)

func seedGatewaySessionAPIFixture(t *testing.T) {
	t.Helper()
	sandboxHome(t)
	now := holdUsageClock(t, time.Now().Truncate(time.Second))
	price := func(input, output, cacheRead, cacheWrite float64) settings.ModelPrice {
		return settings.ModelPrice{
			Input:      &input,
			Output:     &output,
			CacheRead:  &cacheRead,
			CacheWrite: &cacheWrite,
		}
	}
	cfg := settings.Load()
	cfg.ModelPrices = map[string]settings.ModelPrice{
		"*/wire-model":   price(2, 8, 0.5, 2.5),
		"*/alt-model":    price(2, 8, 0.5, 2.5),
		"*/claude-model": price(2, 8, 0.5, 2.5),
	}
	if err := settings.Save(cfg); err != nil {
		t.Fatal(err)
	}
	sessions.Reset()
	forgetStats()
	t.Cleanup(func() {
		sessions.Reset()
		forgetStats()
	})

	usage.Append(usage.Record{
		Time:          now.Add(-3 * time.Minute),
		Agent:         "codex",
		Provider:      "openai",
		Model:         "wire-model",
		Requested:     "wire-model",
		Effort:        "high",
		Input:         500,
		Output:        50,
		CacheRead:     100,
		CacheWrite:    20,
		Reasoning:     30,
		Status:        200,
		Session:       gatewayAPIMainSession,
		NativeSession: "shared-child",
		Subagent:      "child-thread",
		ParentAgent:   "parent-thread",
		Kind:          "collab_spawn",
		RequestID:     "req-gateway",
		ResponseID:    "paired-response",
	})
	usage.Append(usage.Record{
		Time:       now.Add(-4 * time.Minute),
		Agent:      "codex",
		Provider:   "openai",
		Model:      "alt-model",
		Requested:  "alt-model",
		Effort:     "low",
		Input:      25,
		Output:     5,
		Status:     200,
		Session:    gatewayAPIMainSession,
		ResponseID: "resp-main-alt",
	})
	usage.Append(usage.Record{
		Time:       now.Add(-5 * time.Minute),
		Agent:      "codex",
		Provider:   "openai",
		Model:      "wire-model",
		Requested:  "wire-model",
		Effort:     "low",
		Input:      25,
		Output:     5,
		Status:     200,
		Session:    gatewayAPIRemoteSession,
		ResponseID: "resp-gateway-only",
	})
	usage.Append(usage.Record{
		Time:       now.AddDate(0, 0, -9),
		Agent:      "codex",
		Provider:   "openai",
		Model:      "alt-model",
		Requested:  "alt-model",
		Input:      70,
		Output:     7,
		Status:     200,
		Session:    gatewayAPIOldSession,
		ResponseID: "resp-old",
	})
	usage.Append(usage.Record{
		Time:       now.Add(-6 * time.Minute),
		Agent:      "claude",
		Provider:   "anthropic",
		Model:      "claude-model",
		Requested:  "claude-model",
		Input:      15,
		Output:     3,
		Status:     200,
		Session:    gatewayAPIClaudeSession,
		ResponseID: "resp-claude",
	})
	usage.Append(usage.Record{
		Time:      now.Add(-7 * time.Minute),
		Agent:     "codex",
		Provider:  "openai",
		Model:     "alt-model",
		Requested: "alt-model",
		Input:     60,
		Output:    6,
		Status:    200,
		Session:   gatewayAPIReportedSession,
		RequestID: "reported-1",
		Source:    usage.SourceReported,
	})
}

func gatewayAPIGetJSON(t *testing.T, h http.Handler, req *http.Request, out any) {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("%s %s: %d %s", req.Method, req.URL.RequestURI(), w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
		t.Fatalf("%s %s: %v (%s)", req.Method, req.URL.RequestURI(), err, w.Body)
	}
}

func codexSessionByID(t *testing.T, list []sessions.Session, agent, id string) sessions.Session {
	t.Helper()
	for _, s := range list {
		if s.Agent == agent && s.ID == id {
			return s
		}
	}
	t.Fatalf("session %s:%s missing from %+v", agent, id, list)
	return sessions.Session{}
}

func gatewayAPIModel(t *testing.T, rows []sessions.Model, model string) sessions.Model {
	t.Helper()
	for _, row := range rows {
		if row.Model == model {
			return row
		}
	}
	t.Fatalf("model %s missing from %+v", model, rows)
	return sessions.Model{}
}

func TestGatewayCodexSessionAPIs(t *testing.T) {
	seedGatewaySessionAPIFixture(t)

	mux := http.NewServeMux()
	sessionRoutes(mux, folderOnly{})

	var listed struct {
		Sessions []sessions.Session `json:"sessions"`
	}
	gatewayAPIGetJSON(t, mux, httptest.NewRequest("GET", "/api/sessions", nil), &listed)
	if len(listed.Sessions) != 4 {
		t.Fatalf("listed %d sessions, want the 4 gateway sessions: %+v", len(listed.Sessions), listed.Sessions)
	}
	for _, s := range listed.Sessions {
		if !s.Gateway || !s.ReadOnly {
			t.Errorf("session %s:%s is not a read-only gateway projection: %+v", s.Agent, s.ID, s)
		}
		if s.ID == gatewayAPIReportedSession {
			t.Errorf("reported-only call became a gateway session: %+v", s)
		}
	}

	main := codexSessionByID(t, listed.Sessions, "codex", gatewayAPIMainSession)
	if !main.Gateway || !main.ReadOnly {
		t.Errorf("main session flags: %+v", main)
	}
	if main.Input != 525 || main.Output != 55 || main.CacheRead != 100 || main.CacheWrite != 20 || main.Unpriced != 0 {
		t.Errorf("main token totals: %+v", main)
	}
	if math.Abs(main.Cost-0.00159) > 1e-12 {
		t.Errorf("main cost = %v, want 0.00159", main.Cost)
	}
	if len(main.Models) != 2 {
		t.Fatalf("main models = %+v, want wire-model and alt-model", main.Models)
	}
	wire := gatewayAPIModel(t, main.Models, "wire-model")
	if wire.Input != 500 || wire.Output != 50 || wire.CacheRead != 100 || wire.CacheWrite != 20 || !wire.Priced || math.Abs(wire.Cost-0.0015) > 1e-12 {
		t.Errorf("wire-model row = %+v", wire)
	}
	alt := gatewayAPIModel(t, main.Models, "alt-model")
	if alt.Input != 25 || alt.Output != 5 || !alt.Priced || math.Abs(alt.Cost-0.00009) > 1e-12 {
		t.Errorf("alt-model row = %+v", alt)
	}

	remote := codexSessionByID(t, listed.Sessions, "codex", gatewayAPIRemoteSession)
	if remote.Input != 25 || remote.Output != 5 || math.Abs(remote.Cost-0.00009) > 1e-12 {
		t.Errorf("gateway-only session totals: %+v", remote)
	}
	old := codexSessionByID(t, listed.Sessions, "codex", gatewayAPIOldSession)
	if old.Input != 70 || old.Output != 7 {
		t.Errorf("old session totals: %+v", old)
	}
	claude := codexSessionByID(t, listed.Sessions, "claude", gatewayAPIClaudeSession)
	if claude.Input != 15 || claude.Output != 3 {
		t.Errorf("claude session totals: %+v", claude)
	}

	var one sessions.Session
	gatewayAPIGetJSON(t, mux, httptest.NewRequest("GET", "/api/sessions/one?key=codex:"+gatewayAPIMainSession, nil), &one)
	if !reflect.DeepEqual(one, main) {
		t.Fatalf("/one disagrees with list:\nlist: %+v\n one: %+v", main, one)
	}
	var remoteOne sessions.Session
	gatewayAPIGetJSON(t, mux, httptest.NewRequest("GET", "/api/sessions/one?key=codex:"+gatewayAPIRemoteSession, nil), &remoteOne)
	if !reflect.DeepEqual(remoteOne, remote) {
		t.Fatalf("gateway-only /one disagrees with list:\nlist: %+v\n one: %+v", remote, remoteOne)
	}
	reportedRecorder := httptest.NewRecorder()
	mux.ServeHTTP(reportedRecorder, httptest.NewRequest("GET", "/api/sessions/one?key=codex:"+gatewayAPIReportedSession, nil))
	if reportedRecorder.Code != http.StatusNotFound {
		t.Fatalf("reported-only session: %d %s", reportedRecorder.Code, reportedRecorder.Body)
	}

	var overview7 sessions.Overview
	gatewayAPIGetJSON(t, mux, httptest.NewRequest("GET", "/api/sessions/overview?days=7&agent=codex", nil), &overview7)
	if overview7.Count != 2 {
		t.Fatalf("seven-day overview has %d sessions, want 2: %+v", overview7.Count, overview7)
	}
	var main7, remote7 *sessions.Summary
	for i := range overview7.Top["tokens"] {
		summary := &overview7.Top["tokens"][i]
		switch summary.ID {
		case gatewayAPIMainSession:
			main7 = summary
		case gatewayAPIRemoteSession:
			remote7 = summary
		case gatewayAPIOldSession, gatewayAPIReportedSession:
			t.Errorf("seven-day overview includes %s: %+v", summary.ID, summary)
		}
	}
	if main7 == nil || remote7 == nil {
		t.Fatalf("seven-day overview top: %+v", overview7.Top["tokens"])
	}
	if !main7.Gateway || main7.Input != 525 || main7.Output != 55 || main7.CacheRead != 100 || main7.CacheWrite != 20 || math.Abs(main7.Cost-0.00159) > 1e-12 {
		t.Errorf("seven-day main summary: %+v", main7)
	}
	if !slices.Contains(main7.Models, "wire-model") || !slices.Contains(main7.Models, "alt-model") {
		t.Errorf("seven-day main models: %+v", main7.Models)
	}
	if !remote7.Gateway || remote7.Input != 25 || remote7.Output != 5 || math.Abs(remote7.Cost-0.00009) > 1e-12 {
		t.Errorf("seven-day gateway-only summary: %+v", remote7)
	}

	var overviewAll sessions.Overview
	gatewayAPIGetJSON(t, mux, httptest.NewRequest("GET", "/api/sessions/overview?days=0&agent=codex", nil), &overviewAll)
	if overviewAll.Count != 3 {
		t.Fatalf("all-time overview has %d sessions, want 3: %+v", overviewAll.Count, overviewAll)
	}
	var oldAll *sessions.Summary
	for i := range overviewAll.Top["tokens"] {
		summary := &overviewAll.Top["tokens"][i]
		switch summary.ID {
		case gatewayAPIOldSession:
			oldAll = summary
		case gatewayAPIReportedSession:
			t.Errorf("all-time overview includes reported-only session: %+v", summary)
		}
	}
	if oldAll == nil || !oldAll.Gateway || oldAll.Input != 70 || oldAll.Output != 7 {
		t.Fatalf("all-time old session summary: %+v", oldAll)
	}
}

func TestGatewayCodexUsageRequestsKeepSessionMetadata(t *testing.T) {
	seedGatewaySessionAPIFixture(t)

	guiMux := http.NewServeMux()
	usageRoutes(guiMux, folderOnly{})
	gatewayHandler := gateway.New().Handler()
	endpoints := []struct {
		name    string
		path    string
		handler http.Handler
		remote  bool
	}{
		{name: "gui", path: "/api/usage/requests", handler: guiMux},
		{name: "gateway", path: "/v1/magpie/usage/requests", handler: gatewayHandler, remote: true},
	}
	for _, endpoint := range endpoints {
		t.Run(endpoint.name, func(t *testing.T) {
			get := func(query string) ledgerJSON {
				t.Helper()
				req := httptest.NewRequest("GET", endpoint.path+"?period=all"+query, nil)
				if endpoint.remote {
					req.RemoteAddr = "127.0.0.1:5000"
				}
				var page ledgerJSON
				gatewayAPIGetJSON(t, endpoint.handler, req, &page)
				return page
			}

			all := get("")
			if all.Total != 6 || len(all.Rows) != 6 || all.Through.Calls != 5 || all.Reported.Calls != 1 {
				t.Fatalf("all requests = total %d, rows %d, through %+v, reported %+v", all.Total, len(all.Rows), all.Through, all.Reported)
			}
			var metadata []ledgerRow
			var reported []ledgerRow
			for _, row := range all.Rows {
				switch row.ResponseID {
				case "paired-response":
					metadata = append(metadata, row)
				}
				if row.RequestID == "reported-1" {
					reported = append(reported, row)
				}
			}
			if len(metadata) != 1 {
				t.Fatalf("got %d gateway metadata rows: %+v", len(metadata), metadata)
			}
			row := metadata[0]
			if row.Source != "" || row.Agent != "codex" || row.Provider != "openai" || row.Model != "wire-model" ||
				row.Session != gatewayAPIMainSession || row.NativeSession != "shared-child" ||
				row.Subagent != "child-thread" || row.ParentAgent != "parent-thread" ||
				row.Effort != "high" || row.Kind != "collab_spawn" ||
				row.Input != 500 || row.Output != 50 || row.CacheRead != 100 || row.CacheWrite != 20 || row.Reasoning != 30 ||
				!row.Priced || math.Abs(row.Cost-0.0015) > 1e-12 {
				t.Errorf("gateway metadata row: %+v", row)
			}
			if len(reported) != 1 {
				t.Fatalf("got %d reported rows: %+v", len(reported), reported)
			}
			reportedRow := reported[0]
			if reportedRow.Source != usage.SourceReported || reportedRow.Agent != "codex" ||
				reportedRow.Session != gatewayAPIReportedSession || reportedRow.Input != 60 || reportedRow.Output != 6 {
				t.Errorf("reported row: %+v", reportedRow)
			}

			through := get("&via=through")
			if through.Total != 5 {
				t.Fatalf("through filter returned %d rows: %+v", through.Total, through.Rows)
			}
			for _, row := range through.Rows {
				if row.Source == usage.SourceReported {
					t.Errorf("through filter includes reported row: %+v", row)
				}
			}
			reportedOnly := get("&via=reported")
			if reportedOnly.Total != 1 || len(reportedOnly.Rows) != 1 || reportedOnly.Rows[0].RequestID != "reported-1" || reportedOnly.Rows[0].Source != usage.SourceReported {
				t.Fatalf("reported filter: %+v", reportedOnly)
			}
		})
	}
}
