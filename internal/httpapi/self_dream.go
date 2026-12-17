package httpapi

import (
	"net/http"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/dream"
)

func (s *Server) selfDreamRoutes(register func(string, endpoint), result func(http.ResponseWriter, any, error)) {
	api, ok := s.options.Workspace.(dream.API)
	if !ok {
		return
	}
	register("GET /v1/workspace/self/dream/status", func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		out, err := api.ListDreamStatus(r.Context(), scope)
		result(w, out, err)
	})
	register("POST /v1/workspace/self/dream/run", func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		n, err := api.EnqueueManualDreamReview(r.Context(), scope)
		result(w, map[string]int{"queued": n}, err)
	})
	register("POST /v1/workspace/self/dream/clarifications/{id}", func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		var in struct {
			State string `json:"state"`
		}
		if !decode(w, r, &in) {
			return
		}
		result(w, in, api.ResolveDreamClarification(r.Context(), scope, memory.ID(r.PathValue("id")), in.State))
	})
}
