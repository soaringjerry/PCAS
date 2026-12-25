package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
)

func (s *Server) modelAccountRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/models/accounts", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		writeJSON(w, 200, s.options.Models.AccountsStatus())
	}))

	mux.HandleFunc("POST /v1/models/accounts", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		var in ai.ProviderAccount
		if !decode(w, r, &in) {
			return
		}
		out, err := s.options.Models.SaveAccount(in)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, out)
	}))

	mux.HandleFunc("DELETE /v1/models/accounts/{id}", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		id := strings.TrimSpace(r.PathValue("id"))
		cascade := r.URL.Query().Get("cascade") == "1" || strings.EqualFold(r.URL.Query().Get("cascade"), "true")
		out, removedModels, err := s.options.Models.DeleteAccount(id, cascade)
		if err != nil {
			if errors.Is(err, memory.ErrConflict) {
				writeJSON(w, http.StatusConflict, map[string]any{
					"error":            "account_has_models",
					"dependent_models": removedModels,
				})
				return
			}
			s.fail(w, err)
			return
		}
		if len(removedModels) > 0 {
			if cleaner, ok := s.options.Workspace.(interface {
				CleanupDeletedAgent(context.Context, memory.Scope, string) error
			}); ok {
				for _, modelID := range removedModels {
					_ = cleaner.CleanupDeletedAgent(r.Context(), scope, modelID)
				}
			}
		}
		writeJSON(w, 200, out)
	}))

	mux.HandleFunc("GET /v1/models/accounts/{id}/models", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		id := strings.TrimSpace(r.PathValue("id"))
		modality := r.URL.Query().Get("modality")
		q := r.URL.Query().Get("q")
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		res, err := s.options.Models.DiscoverAccountModels(r.Context(), id, modality, q, limit)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, res)
	}))
}
