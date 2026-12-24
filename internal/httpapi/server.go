package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/ai/siwc"
	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/notify"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/skins"
)

type Server struct {
	sources   memory.Sources
	retriever memory.Retriever
	auth      Authenticator
	ready     func(context.Context) error
	logger    *slog.Logger
	options   Options
	x         *connectors.XManager
	progress  *deskProgressHub
	skins     *skins.Loader
}

func New(sources memory.Sources, retriever memory.Retriever, auth Authenticator, ready func(context.Context) error, logger *slog.Logger, options ...Options) http.Handler {
	s := &Server{sources: sources, retriever: retriever, auth: auth, ready: ready, logger: logger, progress: newDeskProgressHub()}
	if len(options) > 0 {
		s.options = options[0]
	}
	if models := s.options.Models; models != nil && s.options.Gateway == nil {
		// Standalone handlers have no database. The service supplies app.Gateway.
		s.options.Gateway = modelcall.New(models, nil, nil, nil).WithDirectCalls(models, standaloneJournal{})
	}
	if s.options.Google == nil {
		s.options.Google = connectors.NewGoogleGmailManager("")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := s.ready(ctx); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	mux.HandleFunc("GET /v1/memory/capabilities", s.authorize(s.capabilities))
	mux.HandleFunc("POST /v1/memory/sources", s.authorize(s.ingest))
	mux.HandleFunc("GET /v1/memory/sources/{id}", s.authorize(s.getSource))
	mux.HandleFunc("GET /v1/memory/sources/{id}/conversation", s.authorize(s.sourceConversation))
	mux.HandleFunc("POST /v1/memory/recall", s.authorize(s.recall))
	mux.HandleFunc("POST /v1/memory/expand", s.authorize(s.expand))
	s.workspaceRoutes(mux)
	s.versionRoutes(mux)
	s.selfMemoryRoutes(mux)
	s.smokeRoutes(mux)
	s.usageRoutes(mux)
	s.connectorRoutes(mux)
	s.notifyRoutes(mux)
	s.phase5Routes(mux)
	s.googleOAuthRoutes(mux)
	s.butlerRoutes(mux)
	if provider, ok := s.options.Workspace.(interface{ XManager() *connectors.XManager }); ok {
		s.x = provider.XManager()
	}
	if s.x == nil {
		s.x = connectors.NewXManager("")
	}
	s.xOAuthRoutes(mux)
	s.skins = skins.NewLoader(s.options.SkinsDir)
	s.skinRoutes(mux)
	s.roleAndSituationRoutes(mux)
	s.ordersAndDossierRoutes(mux)
	s.memoryPolicyRoutes(mux)
	s.mcpRoutes(mux)
	return guardSkinPaths(mux)
}

type standaloneJournal struct{}

func (standaloneJournal) Begin(context.Context, modelcall.DirectRequest) (modelcall.DirectCall, error) {
	return modelcall.DirectCall{InvocationID: memory.NewID()}, nil
}
func (standaloneJournal) Finish(context.Context, modelcall.DirectRequest, modelcall.DirectCall, ai.Result, error) error {
	return nil
}

type endpoint func(http.ResponseWriter, *http.Request, memory.Scope)

func (s *Server) authorize(next endpoint) http.HandlerFunc {
	return s.authorizeWithTimeout(25*time.Second, next)
}

func (s *Server) authorizeWithTimeout(timeout time.Duration, next endpoint) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		scope, ok := s.auth.Authenticate(r)
		if !ok || !scope.Valid() {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		checkOrigin := sameOrigin
		if sessions, ok := s.auth.(interface{ SameOrigin(*http.Request) bool }); ok {
			checkOrigin = sessions.SameOrigin
		}
		if r.Method != "GET" && r.Method != "HEAD" && r.Header.Get("Authorization") == "" && !checkOrigin(r) {
			s.fail(w, memory.ErrForbidden)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		next(w, r.WithContext(ctx), scope)
	}
}

func (s *Server) capabilities(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	available := func(on bool) string {
		if on {
			return "available"
		}
		return "not_configured"
	}
	extraction, embedding, transcription := false, false, false
	if s.options.Models != nil {
		extraction = s.options.Models.Available(s.options.Models.ExtractionID())
		embedding = s.options.Models.Available(s.options.Models.EmbeddingID())
		transcription = s.options.Models.Available(s.options.Models.TranscriptionID())
	}
	writeJSON(w, http.StatusOK, map[string]any{"architecture": "1.0", "stage": "service", "capabilities": map[string]string{
		"text_ingestion": "available", "source_versions": "available", "source_read": "available", "transactional_queue": "available", "text_chunking": "available",
		"recall": available(s.retriever != nil), "expand": available(s.retriever != nil), "structured_write": available(s.options.Writer != nil), "extraction": available(extraction), "embedding": available(embedding), "transcription": available(transcription), "tokenization": available(s.retriever != nil), "attachments": available(s.options.Attachments != nil),
		"correction": available(s.options.Editor != nil), "deletion": available(s.options.Editor != nil), "activity": available(s.options.Activity != nil), "connectors": available(s.options.Connectors != nil), "derived_summaries": available(s.options.Continuity != nil), "wakeups": available(s.options.Workspace != nil), "agent_credentials": "available",
	}})
}

func (s *Server) ingest(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	var in memory.IngestRequest
	if !decode(w, r, &in) {
		return
	}
	result, err := s.sources.Ingest(r.Context(), scope, in)
	if err != nil {
		s.fail(w, err)
		return
	}
	status := http.StatusCreated
	if result.Duplicate {
		status = http.StatusOK
	}
	writeJSON(w, status, result)
}

func (s *Server) getSource(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	version := 0
	if raw := r.URL.Query().Get("version"); raw != "" {
		var err error
		version, err = strconv.Atoi(raw)
		if err != nil || version < 1 {
			s.fail(w, memory.ErrInvalid)
			return
		}
	}
	result, err := s.sources.GetSource(r.Context(), scope, memory.ID(r.PathValue("id")), version)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) sourceConversation(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	reader, ok := s.sources.(memory.ConversationReader)
	if !ok {
		s.fail(w, memory.ErrUnavailable)
		return
	}
	in := memory.ConversationRequest{ID: memory.ID(r.PathValue("id")), Before: memory.ID(r.URL.Query().Get("before")), After: memory.ID(r.URL.Query().Get("after"))}
	for _, field := range []struct {
		name   string
		target *int
	}{{"version", &in.Version}, {"limit", &in.Limit}} {
		if raw := r.URL.Query().Get(field.name); raw != "" {
			v, err := strconv.Atoi(raw)
			if err != nil || v < 1 {
				s.fail(w, memory.ErrInvalid)
				return
			}
			*field.target = v
		}
	}
	out, err := reader.SourceConversation(r.Context(), scope, in)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) recall(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	if s.retriever == nil {
		s.fail(w, memory.ErrUnavailable)
		return
	}
	var in memory.RecallRequest
	if !decode(w, r, &in) {
		return
	}
	result, err := s.retriever.Recall(r.Context(), scope, in)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) expand(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	if s.retriever == nil {
		s.fail(w, memory.ErrUnavailable)
		return
	}
	var in memory.ExpandRequest
	if !decode(w, r, &in) {
		return
	}
	result, err := s.retriever.Expand(r.Context(), scope, in)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func decode(w http.ResponseWriter, r *http.Request, out any) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "application/json required"})
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	err = decoder.Decode(out)
	if err == nil {
		var extra any
		if decoder.Decode(&extra) != io.EOF {
			err = memory.ErrInvalid
		}
	}
	if err != nil {
		status := http.StatusBadRequest
		var size *http.MaxBytesError
		if errors.As(err, &size) {
			status = http.StatusRequestEntityTooLarge
		}
		writeJSON(w, status, map[string]string{"error": "invalid_json"})
		return false
	}
	return true
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	var provider *siwc.ProviderError
	if errors.As(err, &provider) {
		// Upstream 401 is a model-account problem, not a PCAS login failure.
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "chatgpt_provider_error", "message": provider.Message(), "provider": provider, "usage_url": siwc.UsageURL})
		return
	}
	status, code := http.StatusInternalServerError, "internal_error"
	switch {
	case errors.Is(err, workspace.ErrFileTooLarge):
		s.logger.Warn("project file upload rejected", "stage", "file_upload", "error_type", "file_too_large")
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "file_too_large", "message": "文件超过现有附件20MiB上限，请拆分后上传；原有文件不受影响"})
		return
	case errors.Is(err, workspace.ErrFileEmpty):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "file_empty", "message": "文件为空，请选择有内容的文件"})
		return
	case errors.Is(err, workspace.ErrFileConfirmation):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "file_confirmation_required", "message": "请确认删除文件及其派生内容，再提交 confirmed=true"})
		return
	case errors.Is(err, workspace.ErrTimezone):
		status, code = http.StatusBadRequest, "invalid_timezone"
		s.logger.Warn("workspace timezone validation failed", "stage", "workspace_settings", "error_type", code)
	case errors.Is(err, notify.ErrTelegramTokenInvalid):
		status, code = http.StatusBadRequest, "telegram_token_invalid"
	case errors.Is(err, notify.ErrTelegramWebhookActive):
		status, code = http.StatusBadRequest, "telegram_webhook_active"
	case errors.Is(err, notify.ErrTelegramNoChat):
		status, code = http.StatusBadRequest, "telegram_no_chat"
	case errors.Is(err, notify.ErrTelegramSendFailed):
		status, code = http.StatusBadRequest, "telegram_send_failed"
	case errors.Is(err, memory.ErrInvalid):
		status, code = http.StatusBadRequest, "invalid_input"
	case errors.Is(err, memory.ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, memory.ErrConflict):
		status, code = http.StatusConflict, "version_conflict"
	case errors.Is(err, modelcall.ErrVaultCloudBlocked):
		status, code = http.StatusForbidden, modelcall.ErrVaultCloudBlocked.Error()
	case errors.Is(err, memory.ErrForbidden):
		status, code = http.StatusForbidden, "forbidden"
	case errors.Is(err, memory.ErrBlocked):
		status, code = http.StatusGone, "reimport_blocked"
	case errors.Is(err, memory.ErrUnavailable):
		status, code = http.StatusNotImplemented, "capability_not_configured"
	case errors.Is(err, workspace.ErrNewerAction):
		status, code = http.StatusConflict, "newer_action"
	case errors.Is(err, workspace.ErrChangedSince):
		status, code = http.StatusConflict, "changed_since"
	case errors.Is(err, workspace.ErrWorkStarted):
		status, code = http.StatusConflict, "work_started"
	case errors.Is(err, workspace.ErrAlreadyUndone):
		status, code = http.StatusConflict, "already_undone"
	case errors.Is(err, workspace.ErrExpired):
		status, code = http.StatusConflict, "expired"
	case errors.Is(err, workspace.ErrBudget):
		status, code = http.StatusPaymentRequired, "daily_budget_exceeded"
	default:
		s.logger.Error("memory request failed") // no source text, token or SQL details
	}
	writeJSON(w, status, map[string]string{"error": code})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
