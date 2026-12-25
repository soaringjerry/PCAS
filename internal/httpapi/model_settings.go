package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
)

func (s *Server) modelSettingsRoutes(mux *http.ServeMux) {
	s.embeddingShadowRoutes(mux)
	s.modelAccountRoutes(mux)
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
	mux.HandleFunc("DELETE /v1/models/openai/{role}", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		role := r.PathValue("role")
		if err := s.options.Models.DeleteConnection(role); err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, s.options.Models.ConnectionStatus(role))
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
		res, err := s.options.Gateway.ProbeProvider(r.Context(), scope.OwnerID, r.PathValue("id"))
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
	searchProbe := s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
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
		id := r.PathValue("id")
		if id == "" || (r.Body != nil && r.ContentLength != 0) {
			if !decode(w, r, &in) {
				return
			}
		}
		if id == "" {
			id = strings.TrimSpace(in.ID)
		}
		start := time.Now()
		hits, err := s.options.Gateway.ProbeWebSearch(r.Context(), scope.OwnerID, id, in.Query)
		if err != nil {
			s.fail(w, err)
			return
		}
		out := map[string]any{"ok": true, "count": len(hits), "hits": hits}
		if id != "" {
			out["latency_ms"] = time.Since(start).Milliseconds()
			for _, provider := range s.options.Models.SearchStatus().Providers {
				if provider.ID == id {
					out["provider"] = provider.Name
					break
				}
			}
		}
		writeJSON(w, 200, out)
	})
	mux.HandleFunc("POST /v1/models/search/providers/{id}/test", searchProbe)
	mux.HandleFunc("POST /v1/models/search/test", searchProbe)

	decision := s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		models := s.options.Models
		if models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		var status ai.DecisionStatus
		var err error
		switch r.Method {
		case http.MethodPost:
			writeJSON(w, http.StatusOK, s.options.Gateway.ProbeDecision(r.Context(), scope.OwnerID))
			return
		case http.MethodPut:
			var in struct {
				ai.DecisionSettings
				KeepKey bool `json:"keep_key"`
			}
			if !decode(w, r, &in) {
				return
			}
			status, err = models.SaveDecisionSettings(in.DecisionSettings, in.KeepKey)
		default:
			status, err = models.DecisionStatus()
		}
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, status)
	})
	mux.HandleFunc("GET /v1/models/decision", decision)
	mux.HandleFunc("PUT /v1/models/decision", decision)
	mux.HandleFunc("POST /v1/models/decision/test", decision)

	// Managed audio transcription (ASR) configuration & live connectivity probe.
	mux.HandleFunc("GET /v1/models/transcription", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		writeJSON(w, 200, s.options.Models.TranscriptionStatus())
	}))
	mux.HandleFunc("PUT /v1/models/transcription", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		var in ai.TranscriptionConfig
		if !decode(w, r, &in) {
			return
		}
		out, err := s.options.Models.SaveTranscriptionConfig(in)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("DELETE /v1/models/transcription", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		out, err := s.options.Models.DeleteTranscriptionConfig()
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("POST /v1/models/transcription/test", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(45 * time.Second))
		testCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
		defer cancel()
		res, err := s.options.Gateway.ProbeTranscription(testCtx, scope.OwnerID)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, ai.TranscriptionTestResult{OK: res.OK, Provider: res.ProviderName, Model: res.Model, Protocol: res.Protocol, LatencyMS: res.LatencyMS, TextPreview: res.ReplyPreview, Error: res.Error})
	}))

	// Full OpenRouter platform integration: shared API key, live credit status,
	// and live catalog discovery across chat, embedding, and ASR models.
	mux.HandleFunc("GET /v1/models/openrouter", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		check := r.URL.Query().Get("check") == "1" || r.URL.Query().Get("check") == "true"
		writeJSON(w, 200, s.options.Models.OpenRouterStatus(r.Context(), check))
	}))
	mux.HandleFunc("PUT /v1/models/openrouter", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		var in ai.OpenRouterConfig
		if !decode(w, r, &in) {
			return
		}
		out, err := s.options.Models.SaveOpenRouterConfig(in)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("DELETE /v1/models/openrouter", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		out, err := s.options.Models.DeleteOpenRouterConfig()
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("GET /v1/models/openrouter/catalog", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Models == nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		kind := r.URL.Query().Get("kind")
		q := r.URL.Query().Get("q")
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		res, err := s.options.Models.OpenRouterCatalog(r.Context(), kind, q, limit)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, res)
	}))
}
