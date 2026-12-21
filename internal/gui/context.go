package gui

// contextRoutesAPI serves the Routing page's request prompt and reply
// debug views. Prompt bodies and replies come from the gateway's live
// trace or its request archive; no client session history is read.

import (
	"net/http"
	"strconv"

	"github.com/yetone/magpie/internal/gateway"
)

func contextRoutesAPI(mux *http.ServeMux) {
	// the text of a part of a request's prompt (masaka on Discord): the
	// part's items, and one item's text when item is given. From the
	// gateway this GUI runs, which keeps the last requests' masked bodies
	// in memory only, else from the request archive; 404 with why when
	// neither has it.
	mux.HandleFunc("GET /api/context/text", func(rw http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		id, err := strconv.ParseInt(q.Get("id"), 10, 64)
		if err != nil || id <= 0 {
			http.Error(rw, "invalid route id", http.StatusBadRequest)
			return
		}
		item := -1
		if v := q.Get("item"); v != "" {
			if item, err = strconv.Atoi(v); err != nil || item < 0 {
				http.Error(rw, "invalid item", http.StatusBadRequest)
				return
			}
		}
		// Show request content off (llxth1 on X): none, from memory or
		// the archive; the archive's own page still opens what it saved
		if gateway.HidesRequestText() {
			if gw := served.Load(); gw != nil {
				gw.PromptText(id, "", false) // lets go of what was kept
			}
			writeGone(rw, "hidden")
			return
		}
		var pt gateway.PromptText
		ok := false
		if gw := served.Load(); gw != nil {
			pt, ok = gw.PromptText(id, q.Get("kind"), item >= 0)
		}
		if !ok {
			// gone from memory: the request archive's copy, when it
			// kept one (context_archive.go)
			if pt, ok = archivedPromptText(rw, r, id, q.Get("kind"), item >= 0); !ok {
				return
			}
		}
		if item >= 0 {
			// the one item's text; the rest by name and size only
			if item >= len(pt.Items) {
				http.Error(rw, "invalid item", http.StatusBadRequest)
				return
			}
			for i := range pt.Items {
				if i != item {
					pt.Items[i].Pieces = nil
				}
			}
			if pt.Items[item].Pieces == nil {
				pt.Items[item].Pieces = []gateway.PromptPiece{}
			}
		}
		rw.Header().Set("Cache-Control", "no-store")
		writeJSON(rw, pt)
	})
	contextReplyAPI(mux)
}
