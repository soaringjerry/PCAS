package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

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

	if aiAuditor, hasAI := s.options.Workspace.(workspace.OntologyAIAuditor); hasAI {
		mux.HandleFunc("POST /v1/workspace/knowledge/audit/ai", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			out, err := aiAuditor.AuditOntologyWithAI(r.Context(), scope)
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

	mux.HandleFunc("POST /v1/workspace/knowledge/proposals/apply-batch", ownerAction(func(r *http.Request, scope memory.Scope) (any, error) {
		var req workspace.OntologyBatchApplyRequest
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&req)
		}
		return mgr.ApplyOntologyProposalsBatch(r.Context(), scope, req)
	}))

	mux.HandleFunc("POST /v1/workspace/knowledge/proposals/{id}/dismiss", ownerAction(func(r *http.Request, scope memory.Scope) (any, error) {
		return mgr.DismissOntologyProposal(r.Context(), scope, r.PathValue("id"))
	}))

	mux.HandleFunc("POST /v1/workspace/knowledge/proposals/{id}/undo", ownerAction(func(r *http.Request, scope memory.Scope) (any, error) {
		return mgr.UndoOntologyProposal(r.Context(), scope, r.PathValue("id"))
	}))

	mux.HandleFunc("POST /v1/workspace/knowledge/entities/{id}/reparent", ownerAction(func(r *http.Request, scope memory.Scope) (any, error) {
		var req workspace.EntityReparentRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return nil, memory.ErrInvalid
		}
		if err := mgr.ReparentEntity(r.Context(), scope, r.PathValue("id"), req); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	}))

	mux.HandleFunc("POST /v1/workspace/knowledge/entities/{id}/merge", ownerAction(func(r *http.Request, scope memory.Scope) (any, error) {
		var req workspace.EntityMergeRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return nil, memory.ErrInvalid
		}
		return mgr.MergeEntityGovernance(r.Context(), scope, r.PathValue("id"), req)
	}))

	mux.HandleFunc("POST /v1/workspace/knowledge/entities/{id}/retype", ownerAction(func(r *http.Request, scope memory.Scope) (any, error) {
		var req workspace.EntityRetypeRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return nil, memory.ErrInvalid
		}
		return mgr.RetypeEntity(r.Context(), scope, r.PathValue("id"), req)
	}))

	mux.HandleFunc("POST /v1/workspace/knowledge/entities/{id}/visibility", ownerAction(func(r *http.Request, scope memory.Scope) (any, error) {
		var req struct {
			Hidden bool `json:"hidden"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return nil, memory.ErrInvalid
		}
		if err := mgr.SetEntityVisibility(r.Context(), scope, r.PathValue("id"), req.Hidden); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "hidden": req.Hidden}, nil
	}))

	mux.HandleFunc("POST /v1/workspace/knowledge/entities/{id}/split-by-source", ownerAction(func(r *http.Request, scope memory.Scope) (any, error) {
		return mgr.SplitEntityBySource(r.Context(), scope, r.PathValue("id"))
	}))
}
