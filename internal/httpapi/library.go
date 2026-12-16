package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
)

func (s *Server) libraryRoutes(mux *http.ServeMux) {
	s.personaRoutes(mux)
	reader, ok := s.options.Workspace.(workspace.LibraryReader)
	if !ok {
		return
	}
	ownerRead := func(read func(*http.Request, memory.Scope) (any, error)) http.HandlerFunc {
		return s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			out, err := read(r, scope)
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, http.StatusOK, out)
		})
	}
	if health, ok := s.options.Workspace.(interface {
		BackgroundHealth(context.Context, memory.Scope) (json.RawMessage, error)
	}); ok {
		mux.HandleFunc("GET /v1/workspace/background", ownerRead(func(r *http.Request, scope memory.Scope) (any, error) {
			return health.BackgroundHealth(r.Context(), scope)
		}))
	}
	if schedule, ok := s.options.Workspace.(workspace.ScheduleReader); ok {
		mux.HandleFunc("GET /v1/workspace/schedule", ownerRead(func(r *http.Request, scope memory.Scope) (any, error) {
			return schedule.ListSchedule(r.Context(), scope, workspace.ScheduleQuery{From: r.URL.Query().Get("from"), To: r.URL.Query().Get("to")})
		}))
		mux.HandleFunc("GET /v1/workspace/in-progress", ownerRead(func(r *http.Request, scope memory.Scope) (any, error) {
			return schedule.ListInProgress(r.Context(), scope)
		}))
	}
	mux.HandleFunc("GET /v1/workspace/handover", ownerRead(func(r *http.Request, scope memory.Scope) (any, error) {
		return reader.ReadHandover(r.Context(), scope)
	}))
	mux.HandleFunc("GET /v1/workspace/deadlines", ownerRead(func(r *http.Request, scope memory.Scope) (any, error) {
		q := workspace.DeadlineQuery{}
		if values, present := r.URL.Query()["expired"]; present {
			if len(values) != 1 || (values[0] != "true" && values[0] != "false") {
				return nil, memory.ErrInvalid
			}
			expired := values[0] == "true"
			q.Expired = &expired
		}
		return reader.ListDeadlines(r.Context(), scope, q)
	}))
	mux.HandleFunc("GET /v1/workspace/assistant-requirements", ownerRead(func(r *http.Request, scope memory.Scope) (any, error) {
		return reader.ListAssistantRequirements(r.Context(), scope)
	}))
	mux.HandleFunc("GET /v1/workspace/memory-groups", ownerRead(func(r *http.Request, scope memory.Scope) (any, error) {
		return reader.ListMemoryGroups(r.Context(), scope)
	}))
	mux.HandleFunc("GET /v1/workspace/memory-groups/{key}/memories", ownerRead(func(r *http.Request, scope memory.Scope) (any, error) {
		q := workspace.GroupMemoryQuery{Cursor: r.URL.Query().Get("cursor")}
		if raw := r.URL.Query().Get("limit"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 || n > 100 {
				return nil, memory.ErrInvalid
			}
			q.Limit = n
		}
		return reader.ListGroupMemories(r.Context(), scope, r.PathValue("key"), q)
	}))
	if kr, ok := s.options.Workspace.(workspace.KnowledgeRepoReader); ok {
		mux.HandleFunc("GET /v1/workspace/knowledge/tree", ownerRead(func(r *http.Request, scope memory.Scope) (any, error) {
			return kr.ReadKnowledgeTree(r.Context(), scope)
		}))
		mux.HandleFunc("GET /v1/workspace/knowledge/graph", ownerRead(func(r *http.Request, scope memory.Scope) (any, error) {
			limit := 95
			if raw := r.URL.Query().Get("limit"); raw != "" {
				n, err := strconv.Atoi(raw)
				if err != nil || n < 20 || n > 180 {
					return nil, memory.ErrInvalid
				}
				limit = n
			}
			if intel, ok := s.options.Workspace.(workspace.KnowledgeIntelReader); ok {
				inc := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("includeSelf")))
				until := strings.TrimSpace(r.URL.Query().Get("until"))
				if until != "" {
					if _, err := time.Parse("2006-01", until); err != nil {
						return nil, memory.ErrInvalid
					}
				}
				return intel.ReadKnowledgeGraphWithOptions(r.Context(), scope, workspace.KnowledgeGraphOptions{
					MaxNodes:    limit,
					IncludeSelf: inc == "1" || inc == "true",
					UntilMonth:  until,
				})
			}
			return kr.ReadKnowledgeGraph(r.Context(), scope, limit)
		}))
		if intel, ok := s.options.Workspace.(workspace.KnowledgeIntelReader); ok {
			mux.HandleFunc("GET /v1/workspace/knowledge/subgraph", ownerRead(func(r *http.Request, scope memory.Scope) (any, error) {
				key := strings.TrimSpace(r.URL.Query().Get("key"))
				if key == "" {
					return nil, memory.ErrInvalid
				}
				hops := 2
				if raw := r.URL.Query().Get("hops"); raw != "" {
					n, err := strconv.Atoi(raw)
					if err != nil || n < 1 || n > 2 {
						return nil, memory.ErrInvalid
					}
					hops = n
				}
				limit := 60
				if raw := r.URL.Query().Get("limit"); raw != "" {
					n, err := strconv.Atoi(raw)
					if err != nil || n < 10 || n > 120 {
						return nil, memory.ErrInvalid
					}
					limit = n
				}
				return intel.ReadKnowledgeSubgraph(r.Context(), scope, key, hops, limit)
			}))
			mux.HandleFunc("GET /v1/workspace/knowledge/path", ownerRead(func(r *http.Request, scope memory.Scope) (any, error) {
				from := strings.TrimSpace(r.URL.Query().Get("from"))
				to := strings.TrimSpace(r.URL.Query().Get("to"))
				if from == "" || to == "" {
					return nil, memory.ErrInvalid
				}
				return intel.ReadKnowledgePath(r.Context(), scope, from, to)
			}))
			mux.HandleFunc("GET /v1/workspace/knowledge/search", ownerRead(func(r *http.Request, scope memory.Scope) (any, error) {
				q := strings.TrimSpace(r.URL.Query().Get("q"))
				limit := 12
				if raw := r.URL.Query().Get("limit"); raw != "" {
					n, err := strconv.Atoi(raw)
					if err != nil || n < 1 || n > 25 {
						return nil, memory.ErrInvalid
					}
					limit = n
				}
				items, err := intel.SearchKnowledgeEntities(r.Context(), scope, q, limit)
				if err != nil {
					return nil, err
				}
				return map[string]any{"items": items}, nil
			}))
			mux.HandleFunc("POST /v1/workspace/knowledge/edge-evidence", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
				if !scope.IsOwner {
					s.fail(w, memory.ErrForbidden)
					return
				}
				var req struct {
					ClaimIDs  []string `json:"claimIds"`
					SourceIDs []string `json:"sourceIds"`
				}
				if !decodeOptionalJSON(w, r, &req) {
					return
				}
				items, err := intel.ReadEdgeEvidence(r.Context(), scope, req.ClaimIDs, req.SourceIDs)
				if err != nil {
					s.fail(w, err)
					return
				}
				writeJSON(w, http.StatusOK, map[string]any{"items": items})
			}))
		}
		if editor, ok := s.options.Workspace.(interface {
			CorrectGraphRelation(context.Context, memory.Scope, string, string, string, string, string) error
		}); ok {
			mux.HandleFunc("POST /v1/workspace/knowledge/relations/{id}", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
				if !scope.IsOwner {
					s.fail(w, memory.ErrForbidden)
					return
				}
				var req struct {
					Action       string `json:"action"`
					RelationType string `json:"relationType"`
					Label        string `json:"label"`
					ValidTo      string `json:"validTo"`
				}
				if !decodeOptionalJSON(w, r, &req) {
					return
				}
				if err := editor.CorrectGraphRelation(r.Context(), scope, r.PathValue("id"), req.Action, req.RelationType, req.Label, req.ValidTo); err != nil {
					s.fail(w, err)
					return
				}
				writeJSON(w, http.StatusOK, map[string]any{"ok": true})
			}))
		}
		if insights, ok := s.options.Workspace.(interface {
			ListInsights(context.Context, memory.Scope, string) ([]graphintel.Insight, error)
			SubmitInsightFeedback(context.Context, memory.Scope, string, string, string) (graphintel.Insight, error)
		}); ok {
			mux.HandleFunc("GET /v1/workspace/knowledge/insights", ownerRead(func(r *http.Request, scope memory.Scope) (any, error) {
				state := strings.TrimSpace(r.URL.Query().Get("state"))
				list, err := insights.ListInsights(r.Context(), scope, state)
				if err != nil {
					return nil, err
				}
				return map[string]any{"insights": list}, nil
			}))
			mux.HandleFunc("POST /v1/workspace/knowledge/insights/{id}/feedback", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
				if !scope.IsOwner {
					s.fail(w, memory.ErrForbidden)
					return
				}
				var req struct {
					Action  string `json:"action"`
					Verdict string `json:"verdict"`
					Note    string `json:"note"`
				}
				if !decodeOptionalJSON(w, r, &req) {
					return
				}
				act := strings.TrimSpace(req.Action)
				if act == "" {
					act = strings.TrimSpace(req.Verdict)
				}
				out, err := insights.SubmitInsightFeedback(r.Context(), scope, r.PathValue("id"), act, req.Note)
				if err != nil {
					s.fail(w, err)
					return
				}
				writeJSON(w, http.StatusOK, out)
			}))
		}
		if promoter, ok := s.options.Workspace.(interface {
			PromoteInsightToTask(context.Context, memory.Scope, string) (graphintel.Insight, workspace.Item, error)
		}); ok {
			mux.HandleFunc("POST /v1/workspace/knowledge/insights/{id}/act", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
				if !scope.IsOwner {
					s.fail(w, memory.ErrForbidden)
					return
				}
				ins, item, err := promoter.PromoteInsightToTask(r.Context(), scope, r.PathValue("id"))
				if err != nil {
					s.fail(w, err)
					return
				}
				writeJSON(w, http.StatusOK, map[string]any{"insight": ins, "item": item})
			}))
		}
		if runner, ok := s.options.Workspace.(interface {
			WeaveGraph(context.Context, memory.Scope, string) (graphintel.WeaveApplySummary, error)
			RunGraphDetective(context.Context, memory.Scope) (graphintel.DetectiveRunResult, error)
		}); ok {
			mux.HandleFunc("POST /v1/workspace/knowledge/weave", s.authorizeWithTimeout(95*time.Second, func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
				if !scope.IsOwner {
					s.fail(w, memory.ErrForbidden)
					return
				}
				_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(95 * time.Second))
				var req struct {
					FocusKey string `json:"focusKey"`
				}
				if !decodeOptionalJSON(w, r, &req) {
					return
				}
				ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
				defer cancel()
				out, err := runner.WeaveGraph(ctx, scope, strings.TrimSpace(req.FocusKey))
				if err != nil {
					if errors.Is(err, graphintel.ErrGraphAIUnavailable) {
						writeJSON(w, http.StatusServiceUnavailable, map[string]string{
							"error":   "provider_unavailable",
							"message": "当前未配置可用的生产 AI 模型，请先在「接入 / 设置」配置模型",
						})
						return
					}
					if errors.Is(err, graphintel.ErrGraphRunInFlight) {
						writeJSON(w, http.StatusConflict, map[string]string{
							"error":   "already_running",
							"message": "AI 织网正在进行中，请稍候片刻再试",
						})
						return
					}
					if errors.Is(err, graphintel.ErrGraphRateLimited) {
						writeJSON(w, http.StatusTooManyRequests, map[string]string{
							"error":   "rate_limited",
							"message": "本小时 AI 织网调用已达上限，请稍后再试",
						})
						return
					}
					s.fail(w, err)
					return
				}
				writeJSON(w, http.StatusOK, out)
			}))
			mux.HandleFunc("POST /v1/workspace/knowledge/detective/run", s.authorizeWithTimeout(95*time.Second, func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
				if !scope.IsOwner {
					s.fail(w, memory.ErrForbidden)
					return
				}
				_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(95 * time.Second))
				ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
				defer cancel()
				out, err := runner.RunGraphDetective(ctx, scope)
				if err != nil {
					if errors.Is(err, graphintel.ErrGraphAIUnavailable) {
						writeJSON(w, http.StatusServiceUnavailable, map[string]string{
							"error":   "provider_unavailable",
							"message": "当前未配置可用的生产 AI 模型，请先在「接入 / 设置」配置模型",
						})
						return
					}
					if errors.Is(err, graphintel.ErrGraphRunInFlight) {
						writeJSON(w, http.StatusConflict, map[string]string{
							"error":   "already_running",
							"message": "侦探扫描正在进行中，请稍候片刻再试",
						})
						return
					}
					if errors.Is(err, graphintel.ErrGraphRateLimited) {
						writeJSON(w, http.StatusTooManyRequests, map[string]string{
							"error":   "rate_limited",
							"message": "本小时侦探扫描调用已达上限，请稍后再试",
						})
						return
					}
					s.fail(w, err)
					return
				}
				writeJSON(w, http.StatusOK, out)
			}))
		}
		mux.HandleFunc("GET /v1/workspace/knowledge/node", ownerRead(func(r *http.Request, scope memory.Scope) (any, error) {
			key := r.URL.Query().Get("key")
			if key == "" {
				return nil, memory.ErrInvalid
			}
			limit := 40
			if raw := r.URL.Query().Get("limit"); raw != "" {
				n, err := strconv.Atoi(raw)
				if err != nil || n < 1 || n > 100 {
					return nil, memory.ErrInvalid
				}
				limit = n
			}
			return kr.ReadKnowledgeNode(r.Context(), scope, key, limit)
		}))
		mux.HandleFunc("GET /v1/workspace/knowledge/export.zip", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			bundle, err := kr.ReadKnowledgeExport(r.Context(), scope)
			if err != nil {
				s.fail(w, err)
				return
			}
			archive, err := workspace.ExportKnowledgeZip(bundle)
			if err != nil {
				s.fail(w, err)
				return
			}
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Disposition", `attachment; filename="pcas-knowledge-repo.zip"`)
			_, _ = w.Write(archive)
		}))
	}
	s.ontologyRoutes(mux)
}
