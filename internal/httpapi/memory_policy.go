package httpapi

import (
	"context"
	"net/http"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/memorypolicy"
)

type memoryPolicyStore interface {
	MemoryPolicySnapshot(context.Context, memory.Scope) (memorypolicy.SnapshotResponse, error)
	UpsertMemoryPolicy(context.Context, memory.Scope, memorypolicy.Policy, bool) error
}

func (s *Server) memoryPolicyRoutes(mux *http.ServeMux) {
	store, ok := s.options.Workspace.(memoryPolicyStore)
	if !ok {
		return
	}
	mux.HandleFunc("GET /v1/workspace/memory-policy", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		snap, err := store.MemoryPolicySnapshot(r.Context(), scope)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, snap)
	}))

	mux.HandleFunc("PUT /v1/workspace/memory-policy", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		var in memorypolicy.UpdateInput
		if !decode(w, r, &in) {
			return
		}
		validated, err := memorypolicy.Validate(in)
		if err != nil {
			s.fail(w, err)
			return
		}
		if err := store.UpsertMemoryPolicy(r.Context(), scope, validated, in.SyncAgents); err != nil {
			s.fail(w, err)
			return
		}
		snap, err := store.MemoryPolicySnapshot(r.Context(), scope)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, snap)
	}))
}
