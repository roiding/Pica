package gui

import (
	"encoding/json"
	"net/http"

	"github.com/yetone/magpie/internal/requestdebug"
)

type DebugStatus = requestdebug.DebugStatus
type RequestDebugRecord = requestdebug.RequestDebugRecord

func RequestDebugStatus() DebugStatus { return requestdebug.RequestDebugStatus() }

func RequestDebugSet(on bool) error { return requestdebug.RequestDebugSet(on) }

func RequestDebugGet(id string) (RequestDebugRecord, error) { return requestdebug.RequestDebugGet(id) }

func RequestDebugList() ([]RequestDebugRecord, error) { return requestdebug.RequestDebugList() }

func RequestDebugExport(id string) (string, error) { return requestdebug.RequestDebugExport(id) }

func requestDebugRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/debug/status", func(rw http.ResponseWriter, _ *http.Request) {
		writeJSON(rw, RequestDebugStatus())
	})
	mux.HandleFunc("POST /api/debug/status", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ On bool }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if err := RequestDebugSet(in.On); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, RequestDebugStatus())
	})
	mux.HandleFunc("GET /api/debug/requests", func(rw http.ResponseWriter, r *http.Request) {
		if id := r.URL.Query().Get("id"); id != "" {
			rec, err := RequestDebugGet(id)
			if err != nil {
				fail(rw, err)
				return
			}
			writeJSON(rw, rec)
			return
		}
		rows, err := RequestDebugList()
		if err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, rows)
	})
	mux.HandleFunc("POST /api/debug/export", func(rw http.ResponseWriter, r *http.Request) {
		var in struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		path, err := RequestDebugExport(in.ID)
		if err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, map[string]string{"path": tilde(path)})
	})
}
