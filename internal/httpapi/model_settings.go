package httpapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
)

func (s *Server) modelSettingsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/models/openai", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		models := s.options.Models
		if models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		writeJSON(w, 200, map[string]any{"editable": models.SettingsPath != "", "text": models.ConnectionStatus("text"), "embedding": models.ConnectionStatus("embedding")})
	}))
	mux.HandleFunc("POST /v1/models/openai/{role}", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		var in ai.Connection
		if !decode(w, r, &in) {
			return
		}
		if err := s.options.Models.SaveConnection(r.PathValue("role"), in); err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, s.options.Models.ConnectionStatus(r.PathValue("role")))
	}))
	mux.HandleFunc("POST /v1/models/embeddings/rebuild", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		queue, ok := s.options.Workspace.(interface {
			QueueEmbeddingBackfill(context.Context, memory.Scope) (int64, error)
		})
		if !ok {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		count, err := queue.QueueEmbeddingBackfill(r.Context(), scope)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, map[string]int64{"queued": count})
	}))

	// Phase 5: Multi-model pool and automatic model routing APIs.
	mux.HandleFunc("GET /v1/models/pool", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		writeJSON(w, 200, s.options.Models.PoolStatus())
	}))
	mux.HandleFunc("POST /v1/models/pool", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		var in ai.PoolProvider
		if !decode(w, r, &in) {
			return
		}
		out, err := s.options.Models.SavePoolProvider(in)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("DELETE /v1/models/pool/{id}", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		id := r.PathValue("id")
		out, err := s.options.Models.DeletePoolProvider(id)
		if err != nil {
			s.fail(w, err)
			return
		}
		if cleaner, ok := s.options.Workspace.(interface {
			CleanupDeletedAgent(context.Context, memory.Scope, string) error
		}); ok {
			_ = cleaner.CleanupDeletedAgent(r.Context(), scope, id)
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("POST /v1/models/pool/{id}/test", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		res, err := s.options.Models.TestProvider(r.Context(), r.PathValue("id"))
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, res)
	}))
	mux.HandleFunc("PUT /v1/models/routing", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		var in ai.RoutingPolicy
		if !decode(w, r, &in) {
			return
		}
		out, err := s.options.Models.SaveRoutingPolicy(in)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("POST /v1/models/routing/preview", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		var in ai.SelectionRequest
		if !decode(w, r, &in) {
			return
		}
		writeJSON(w, 200, s.options.Models.SelectProvider(in))
	}))

	// Web search provider configuration & connectivity test.
	mux.HandleFunc("GET /v1/models/search", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		writeJSON(w, 200, s.options.Models.SearchStatus())
	}))
	mux.HandleFunc("PUT /v1/models/search", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		var in ai.SearchConfig
		if !decode(w, r, &in) {
			return
		}
		out, err := s.options.Models.SaveSearchConfig(in)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("POST /v1/models/search/providers", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		var in ai.SearchConfig
		if !decode(w, r, &in) {
			return
		}
		out, err := s.options.Models.UpsertSearchProvider(in)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("DELETE /v1/models/search/providers/{id}", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		out, err := s.options.Models.DeleteSearchProvider(r.PathValue("id"))
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("POST /v1/models/search/providers/{id}/test", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		var in struct {
			Query string `json:"query"`
		}
		if r.Body != nil && r.ContentLength != 0 {
			if !decode(w, r, &in) {
				return
			}
		}
		if in.Query == "" {
			in.Query = "OpenAI"
		}
		hits, name, latencyMs, err := s.options.Models.TestSearchProvider(r.Context(), r.PathValue("id"), in.Query, 3)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "provider": name, "latency_ms": latencyMs, "count": len(hits), "hits": hits})
	}))
	mux.HandleFunc("POST /v1/models/search/test", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		var in struct {
			ID    string `json:"id"`
			Query string `json:"query"`
		}
		if !decode(w, r, &in) {
			return
		}
		if in.Query == "" {
			in.Query = "OpenAI"
		}
		if strings.TrimSpace(in.ID) != "" {
			hits, name, latencyMs, err := s.options.Models.TestSearchProvider(r.Context(), in.ID, in.Query, 3)
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true, "provider": name, "latency_ms": latencyMs, "count": len(hits), "hits": hits})
			return
		}
		hits, err := s.options.Models.WebSearch(r.Context(), in.Query, 3)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "count": len(hits), "hits": hits})
	}))
}
