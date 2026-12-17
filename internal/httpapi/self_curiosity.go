package httpapi

import (
	"errors"
	"net/http"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/curiosity"
)

func (s *Server) selfCuriosityRoutes(register func(string, endpoint), result func(http.ResponseWriter, any, error)) {
	api, ok := s.options.Workspace.(curiosity.API)
	if !ok {
		return
	}
	register("GET /v1/workspace/self/curiosity/status", func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		out, err := api.GetCuriosityStatus(r.Context(), scope)
		result(w, out, err)
	})
	register("POST /v1/workspace/self/curiosity/run", func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		var in struct {
			Topic string `json:"topic"`
		}
		if r.ContentLength != 0 && !decode(w, r, &in) {
			return
		}
		n, err := api.EnqueueManualCuriosity(r.Context(), scope, in.Topic)
		if errors.Is(err, curiosity.ErrDisabled) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		result(w, map[string]int{"queued": n}, err)
	})
	register("POST /v1/workspace/self/curiosity/nudges/{id}", func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		var in struct {
			State string `json:"state"`
		}
		if !decode(w, r, &in) {
			return
		}
		result(w, in, api.RespondCuriosityNudge(r.Context(), scope, memory.ID(r.PathValue("id")), in.State))
	})
}
