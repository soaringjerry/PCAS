package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func (s *Server) ontologyRoutes(mux *http.ServeMux) {
	mgr, ok := s.options.Workspace.(workspace.OntologyManager)
	if !ok {
		return
	}
	ownerAction := func(fn func(*http.Request, memory.Scope) (any, error)) http.HandlerFunc {
		return s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			out, err := fn(r, scope)
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, http.StatusOK, out)
		})
	}

	mux.HandleFunc("GET /v1/workspace/knowledge/audit", ownerAction(func(r *http.Request, scope memory.Scope) (any, error) {
		refresh := r.URL.Query().Get("refresh") == "true" || r.URL.Query().Get("refresh") == "1"
		return mgr.AuditOntology(r.Context(), scope, refresh)
	}))

	if sweeper, ok := s.options.Workspace.(workspace.OntologyUnknownSweeper); ok {
		mux.HandleFunc("POST /v1/workspace/knowledge/audit/unknowns", s.authorizeWithTimeout(9*time.Minute, func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			opts := workspace.OntologyUnknownSweepOptions{UseAI: true}
			if !decodeOptionalJSON(w, r, &opts) {
				return
			}
			// Several sequential gateway calls can exceed the server's default 30s.
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(10 * time.Minute))
			out, err := sweeper.SweepOntologyUnknowns(r.Context(), scope, opts)
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, http.StatusOK, out)
		}))
	}

	if aiAuditor, hasAI := s.options.Workspace.(workspace.OntologyAIAuditor); hasAI {
		mux.HandleFunc("POST /v1/workspace/knowledge/audit/ai", s.authorizeWithTimeout(95*time.Second, func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(95 * time.Second))
			ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
			defer cancel()
			out, err := aiAuditor.AuditOntologyWithAI(ctx, scope)
			if err != nil {
				if errors.Is(err, workspace.ErrOntologyAIUnavailable) {
					writeJSON(w, http.StatusServiceUnavailable, map[string]string{
						"error":   "provider_unavailable",
						"message": "当前未配置可用的生产 AI 模型，请先在「接入 / 设置」配置模型",
					})
					return
				}
				s.fail(w, err)
				return
			}
			writeJSON(w, http.StatusOK, out)
		}))
	}

	mux.HandleFunc("POST /v1/workspace/knowledge/proposals/{id}/apply", ownerAction(func(r *http.Request, scope memory.Scope) (any, error) {
		return mgr.ApplyOntologyProposal(r.Context(), scope, r.PathValue("id"))
	}))

	mux.HandleFunc("POST /v1/workspace/knowledge/proposals/apply-batch", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		var req workspace.OntologyBatchApplyRequest
		if !decodeOptionalJSON(w, r, &req) {
			return
		}
		out, err := mgr.ApplyOntologyProposalsBatch(r.Context(), scope, req)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))

	mux.HandleFunc("POST /v1/workspace/knowledge/proposals/{id}/dismiss", ownerAction(func(r *http.Request, scope memory.Scope) (any, error) {
		return mgr.DismissOntologyProposal(r.Context(), scope, r.PathValue("id"))
	}))

	mux.HandleFunc("POST /v1/workspace/knowledge/proposals/{id}/undo", ownerAction(func(r *http.Request, scope memory.Scope) (any, error) {
		return mgr.UndoOntologyProposal(r.Context(), scope, r.PathValue("id"))
	}))

	mux.HandleFunc("POST /v1/workspace/knowledge/entities/{id}/reparent", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		var req workspace.EntityReparentRequest
		if !decodeOptionalJSON(w, r, &req) {
			return
		}
		if err := mgr.ReparentEntity(r.Context(), scope, r.PathValue("id"), req); err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}))

	mux.HandleFunc("POST /v1/workspace/knowledge/entities/{id}/merge", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		var req workspace.EntityMergeRequest
		if !decodeOptionalJSON(w, r, &req) {
			return
		}
		out, err := mgr.MergeEntityGovernance(r.Context(), scope, r.PathValue("id"), req)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))

	mux.HandleFunc("POST /v1/workspace/knowledge/entities/{id}/retype", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		var req workspace.EntityRetypeRequest
		if !decodeOptionalJSON(w, r, &req) {
			return
		}
		out, err := mgr.RetypeEntity(r.Context(), scope, r.PathValue("id"), req)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))

	mux.HandleFunc("POST /v1/workspace/knowledge/entities/{id}/visibility", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		var req struct {
			Hidden bool `json:"hidden"`
		}
		if !decodeOptionalJSON(w, r, &req) {
			return
		}
		if err := mgr.SetEntityVisibility(r.Context(), scope, r.PathValue("id"), req.Hidden); err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "hidden": req.Hidden})
	}))

	mux.HandleFunc("POST /v1/workspace/knowledge/entities/{id}/split-by-source", ownerAction(func(r *http.Request, scope memory.Scope) (any, error) {
		return mgr.SplitEntityBySource(r.Context(), scope, r.PathValue("id"))
	}))
}
