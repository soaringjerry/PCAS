package httpapi

import (
	"net/http"
	"strconv"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	sm "github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

func (s *Server) selfMemoryRoutes(mux *http.ServeMux) {
	register := func(pattern string, h endpoint) {
		mux.HandleFunc(pattern, s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			h(w, r, scope)
		}))
	}
	result := func(w http.ResponseWriter, out any, err error) {
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
	s.selfDreamRoutes(register, result)
	s.selfCuriosityRoutes(register, result)
	api, ok := s.options.Workspace.(sm.API)
	if !ok {
		return
	}
	const base = "/v1/workspace/self/"
	register("GET "+base+"memories", func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		params := r.URL.Query()
		q := sm.Query{Text: params.Get("q"), Kind: sm.SelfKind(params.Get("kind")), EntityID: memory.ID(params.Get("entityId")), ProjectID: memory.ID(params.Get("projectId"))}
		if params.Has("since") {
			since, err := time.Parse(time.RFC3339, params.Get("since"))
			if err != nil {
				s.fail(w, memory.ErrInvalid)
				return
			}
			q.Since = &since
		}
		if params.Has("limit") {
			n, err := strconv.Atoi(params.Get("limit"))
			if err != nil || n < 1 {
				s.fail(w, memory.ErrInvalid)
				return
			}
			q.Limit = n
		}
		if !q.Valid() {
			s.fail(w, memory.ErrInvalid)
			return
		}
		items, err := api.SearchSelfMemories(r.Context(), scope, q)
		result(w, map[string]any{"items": items}, err)
	})
	register("POST "+base+"memories", func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		var in sm.SelfMemory
		if !decode(w, r, &in) {
			return
		}
		if !in.Valid() {
			s.fail(w, memory.ErrInvalid)
			return
		}
		out, err := api.CreateSelfMemory(r.Context(), scope, in)
		result(w, out, err)
	})
	register("GET "+base+"state", func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		out, err := api.GetStateCard(r.Context(), scope)
		result(w, out, err)
	})
	register("PUT "+base+"state", func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		var in sm.StateCard
		if !decode(w, r, &in) {
			return
		}
		if !in.Valid() {
			s.fail(w, memory.ErrInvalid)
			return
		}
		out, err := api.UpsertStateCard(r.Context(), scope, in)
		result(w, out, err)
	})
	register("GET "+base+"settings", func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		out, err := api.GetSelfSettings(r.Context(), scope)
		result(w, out, err)
	})
	register("PUT "+base+"settings", func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		in, err := api.GetSelfSettings(r.Context(), scope)
		if err != nil {
			in = sm.DefaultSettings()
		}
		if !decode(w, r, &in) {
			return
		}
		if !in.Valid() {
			s.fail(w, memory.ErrInvalid)
			return
		}
		if s.skins != nil {
			if _, ok := s.skins.Get(in.ActiveSkinID); !ok {
				s.fail(w, memory.ErrInvalid)
				return
			}
		}
		out, err := api.UpsertSelfSettings(r.Context(), scope, in)
		result(w, out, err)
	})
	register("POST "+base+"reset", func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		var in struct {
			Mode  string     `json:"mode"`
			Since *time.Time `json:"since"`
		}
		if !decode(w, r, &in) {
			return
		}
		if !sm.ValidReset(in.Mode, in.Since) {
			s.fail(w, memory.ErrInvalid)
			return
		}
		out, err := api.ResetSelfMemory(r.Context(), scope, in.Mode, in.Since)
		result(w, out, err)
	})
}
