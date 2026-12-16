package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/persona"
)

func (s *Server) personaRoutes(mux *http.ServeMux) {
	api, ok := s.options.Workspace.(interface {
		GetPersona(context.Context, memory.Scope) (persona.PersonaView, error)
		RefreshPersona(context.Context, memory.Scope) (persona.PersonaView, error)
	})
	if !ok {
		return
	}
	handle := func(read func(context.Context, memory.Scope) (persona.PersonaView, error)) http.HandlerFunc {
		return s.authorizeWithTimeout(90*time.Second, func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(95 * time.Second))
			view, err := read(r.Context(), scope)
			switch {
			case err == nil:
				writeJSON(w, http.StatusOK, view)
			case errors.Is(err, persona.ErrPersonaAIUnavailable):
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "provider_unavailable"})
			case errors.Is(err, persona.ErrPersonaRunInFlight):
				writeJSON(w, http.StatusConflict, map[string]string{"error": "persona_run_in_flight"})
			case errors.Is(err, persona.ErrPersonaRateLimited):
				writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "persona_rate_limited"})
			default:
				s.fail(w, err)
			}
		})
	}
	mux.HandleFunc("GET /v1/workspace/persona", handle(api.GetPersona))
	mux.HandleFunc("POST /v1/workspace/persona/refresh", handle(api.RefreshPersona))
}
