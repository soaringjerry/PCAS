package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/roles"
)

type roleRosterStore interface {
	RoleRosterData(context.Context, memory.Scope) (map[string]roles.StoredOverride, []roles.ShopRef, []roles.AreaRef, []roles.PurposeStats, error)
	UpsertRoleProfile(context.Context, memory.Scope, roles.StoredOverride) error
}

type situationStore interface {
	OwnerSituationData(context.Context, memory.Scope, string, string) (roles.RawSituation, error)
	UpsertOwnerSituation(context.Context, memory.Scope, roles.SituationPin) error
}

func (s *Server) roleRoster(ctx context.Context, scope memory.Scope, store roleRosterStore) (roles.RosterResponse, error) {
	overrides, shops, areas, stats, err := store.RoleRosterData(ctx, scope)
	if err != nil {
		return roles.RosterResponse{}, err
	}
	pack, keys, err := s.activeSkin(ctx, scope)
	if err != nil {
		return roles.RosterResponse{}, err
	}
	return roles.BuildRosterWithSkin(pack, keys, overrides, shops, areas, stats), nil
}

func (s *Server) roleAndSituationRoutes(mux *http.ServeMux) {
	if store, ok := s.options.Workspace.(roleRosterStore); ok {
		mux.HandleFunc("GET /v1/workspace/roles", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			roster, err := s.roleRoster(r.Context(), scope, store)
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, http.StatusOK, roster)
		}))

		mux.HandleFunc("GET /v1/workspace/roles/{key}", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			key := strings.TrimSpace(r.PathValue("key"))
			if !roles.ValidRoleKey(key) {
				s.fail(w, memory.ErrInvalid)
				return
			}
			roster, err := s.roleRoster(r.Context(), scope, store)
			if err != nil {
				s.fail(w, err)
				return
			}

			for _, p := range roster.Core {
				if p.Key == key {
					writeJSON(w, http.StatusOK, p)
					return
				}
			}
			for _, p := range roster.Shopkeepers {
				if p.Key == key {
					writeJSON(w, http.StatusOK, p)
					return
				}
			}
			for _, p := range roster.Areas {
				if p.Key == key {
					writeJSON(w, http.StatusOK, p)
					return
				}
			}
			s.fail(w, memory.ErrNotFound)
		}))

		mux.HandleFunc("PUT /v1/workspace/roles/{key}", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			key := strings.TrimSpace(r.PathValue("key"))
			var in roles.UpdateInput
			if !decode(w, r, &in) {
				return
			}
			validated, err := roles.ValidateUpdate(key, in)
			if err != nil {
				s.fail(w, err)
				return
			}
			if err := store.UpsertRoleProfile(r.Context(), scope, validated); err != nil {
				s.fail(w, err)
				return
			}
			roster, err := s.roleRoster(r.Context(), scope, store)
			if err != nil {
				s.fail(w, err)
				return
			}

			for _, p := range append(append(roster.Core, roster.Shopkeepers...), roster.Areas...) {
				if p.Key == key {
					writeJSON(w, http.StatusOK, p)
					return
				}
			}
			writeJSON(w, http.StatusOK, roster)
		}))
	}

	if store, ok := s.options.Workspace.(situationStore); ok {
		mux.HandleFunc("GET /v1/workspace/situation", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			roleKey := strings.TrimSpace(r.URL.Query().Get("role"))
			projectID := strings.TrimSpace(r.URL.Query().Get("projectId"))
			raw, err := store.OwnerSituationData(r.Context(), scope, roleKey, projectID)
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, http.StatusOK, roles.SynthesizeSituation(raw, time.Now()))
		}))

		mux.HandleFunc("PUT /v1/workspace/situation", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			var in roles.SituationPin
			if !decode(w, r, &in) {
				return
			}
			pin, err := roles.ValidateSituationPin(in)
			if err != nil {
				s.fail(w, err)
				return
			}
			if err := store.UpsertOwnerSituation(r.Context(), scope, pin); err != nil {
				s.fail(w, err)
				return
			}
			raw, err := store.OwnerSituationData(r.Context(), scope, "", "")
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, http.StatusOK, roles.SynthesizeSituation(raw, time.Now()))
		}))
	}
}
