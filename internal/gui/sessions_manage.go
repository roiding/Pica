package gui

import (
	"net/http"
	"slices"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/gateway"
)

func agentLooks() map[string]agent.Look {
	out := map[string]agent.Look{}
	for _, a := range looksAll() {
		out[a.ID] = a
	}
	return out
}

func looksAll() []agent.Look {
	known := agent.Looks()
	named := namedClients()
	if len(named) == 0 {
		return known
	}
	out := slices.Clone(known)
	for _, n := range named {
		if !slices.ContainsFunc(known, func(a agent.Look) bool { return a.ID == n.ID }) {
			out = append(out, n)
		}
	}
	return out
}

func sessionManageRoutes(mux *http.ServeMux, w Windows) {
	mux.HandleFunc("GET /api/speeds", func(rw http.ResponseWriter, r *http.Request) {
		sp := []gateway.Speed{}
		if gw := served.Load(); gw != nil {
			sp = append(sp, gw.Speeds()...)
		}
		writeJSON(rw, sp)
	})
}
