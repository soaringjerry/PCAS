package httpapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/activity"
)

type cacheXRayReader interface {
	ModelCallCacheXRay(context.Context, memory.Scope, string, string) (activity.CacheXRayReport, error)
}

type replayReader interface {
	UsageCallReplay(context.Context, memory.Scope, string) (activity.ObserveReplayBundle, error)
}

func (s *Server) cacheXRay(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	if !scope.IsOwner {
		s.fail(w, memory.ErrForbidden)
		return
	}
	id, compare := r.PathValue("id"), r.URL.Query().Get("compareTo")
	if !memory.ID(id).Valid() || compare != "" && (!memory.ID(compare).Valid() || strings.EqualFold(id, compare)) {
		s.fail(w, memory.ErrInvalid)
		return
	}
	reader, ok := s.options.Workspace.(cacheXRayReader)
	if !ok {
		s.fail(w, memory.ErrUnavailable)
		return
	}
	report, err := reader.ModelCallCacheXRay(r.Context(), scope, id, compare)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) usageReplay(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	if !scope.IsOwner {
		s.fail(w, memory.ErrForbidden)
		return
	}
	id := r.PathValue("id")
	if !memory.ID(id).Valid() {
		s.fail(w, memory.ErrInvalid)
		return
	}
	reader, ok := s.options.Workspace.(replayReader)
	if !ok {
		s.fail(w, memory.ErrUnavailable)
		return
	}
	bundle, err := reader.UsageCallReplay(r.Context(), scope, id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, bundle)
}
