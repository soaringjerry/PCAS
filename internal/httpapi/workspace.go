package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/retrieval"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/butler"
)

// VoiceTranscriber routes web voice-memo audio through the unified model gateway.
type VoiceTranscriber interface {
	TranscribeVoice(ctx context.Context, scope memory.Scope, audio io.Reader, name string, seconds float64) (string, error)
}

type Options struct {
	EmbeddingShadow retrieval.ShadowStore
	MCP             MCPStore
	GoogleSender    *connectors.GoogleSenderManager
	Butler          butler.Review
	Patrol          butler.Patrol
	Continuity      memory.Continuity
	Connectors      connectors.API
	Google          *connectors.GoogleGmailManager
	Attachments     memory.Attachments
	Writer          memory.Writer
	Workspace       workspace.API
	Voice           VoiceTranscriber
	Editor          memory.Editor
	Activity        memory.Activity
	Models          *ai.Registry
	Gateway         *modelcall.Gateway
	SkinsDir        string
	WebDir          string
	PublicURL       string
}

func (s *Server) workspaceRoutes(mux *http.ServeMux) {
	s.libraryRoutes(mux)
	s.studioRoutes(mux)
	if reader, ok := s.options.Workspace.(interface {
		About(context.Context, memory.Scope, string) (workspace.About, error)
	}); ok {
		mux.HandleFunc("GET /v1/workspace/about", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			out, err := reader.About(r.Context(), scope, r.URL.Query().Get("key"))
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, 200, out)
		}))
	}
	if groups, ok := s.options.Workspace.(interface {
		SourceGroupItems(context.Context, memory.Scope, string, string, string, int) (workspace.SourceItems, error)
	}); ok {
		mux.HandleFunc("GET /v1/workspace/source-groups/{key}/items", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
			out, err := groups.SourceGroupItems(r.Context(), scope, r.PathValue("key"), r.URL.Query().Get("q"), r.URL.Query().Get("cursor"), limit)
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, 200, out)
		}))
	}
	if reader, ok := s.options.Workspace.(interface {
		ListMemories(context.Context, memory.Scope, workspace.MemoryQuery) (workspace.MemoryPage, error)
		GetMemory(context.Context, memory.Scope, string) (workspace.Memory, error)
		MemoryFacets(context.Context, memory.Scope) (workspace.MemoryFacets, error)
	}); ok {
		mux.HandleFunc("GET /v1/workspace/memories", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			values := r.URL.Query()
			q := workspace.MemoryQuery{Drawer: values.Get("drawer"), Q: values.Get("q"), Entity: values.Get("entity"), Nature: values.Get("nature"), Group: values.Get("group"), Category: values.Get("category"), From: values.Get("from"), To: values.Get("to"), Project: values.Get("project"), Epistemic: values.Get("epistemic"), Agent: values.Get("agent"), Cursor: values.Get("cursor")}
			q.Retired = values.Get("retired") == "1"
			q.Trust = values.Get("trust")
			q.RetiredBy = values.Get("retiredBy")
			if raw := values.Get("limit"); raw != "" {
				n, err := strconv.Atoi(raw)
				if err != nil || n < 1 {
					s.fail(w, memory.ErrInvalid)
					return
				}
				q.Limit = n
			}
			out, err := reader.ListMemories(r.Context(), scope, q)
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, 200, out)
		}))
		mux.HandleFunc("GET /v1/workspace/memories/{id}", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			out, err := reader.GetMemory(r.Context(), scope, r.PathValue("id"))
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, 200, out)
		}))
		mux.HandleFunc("GET /v1/workspace/memory-facets", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			out, err := reader.MemoryFacets(r.Context(), scope)
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, 200, out)
		}))
	}

	mux.HandleFunc("GET /v1/workspace/items/{id}/retained-writing", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		reader, ok := s.options.Workspace.(interface {
			RetainedWriting(context.Context, memory.Scope, string) ([]map[string]string, error)
		})
		if !ok {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		out, err := reader.RetainedWriting(r.Context(), scope, r.PathValue("id"))
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, out)
	}))
	if s.options.Attachments != nil {
		mux.HandleFunc("POST /v1/memory/attachments", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 21<<20)
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				s.fail(w, memory.ErrInvalid)
				return
			}
			defer r.MultipartForm.RemoveAll()
			file, header, err := r.FormFile("file")
			if err != nil {
				s.fail(w, memory.ErrInvalid)
				return
			}
			defer file.Close()
			media := header.Header.Get("Content-Type")
			if v, _, err := mime.ParseMediaType(media); err == nil {
				media = v
			}
			externalID := r.FormValue("external_id")
			if externalID == "" {
				externalID = string(memory.NewID())
			}
			out, err := s.options.Attachments.IngestAttachment(r.Context(), scope, memory.IngestRequest{Connector: "file-import", ExternalID: externalID, ExternalVersion: "1", Title: header.Filename, MediaType: media}, file)
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, 201, out)
		}))
		mux.HandleFunc("GET /v1/memory/sources/{id}/attachment", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			id := memory.ID(r.PathValue("id"))
			if !id.Valid() {
				s.fail(w, memory.ErrInvalid)
				return
			}
			version := 0
			if raw := r.URL.Query().Get("version"); raw != "" {
				var err error
				version, err = strconv.Atoi(raw)
				if err != nil || version < 1 {
					s.fail(w, memory.ErrInvalid)
					return
				}
			}
			file, name, media, err := s.options.Attachments.OpenAttachment(r.Context(), scope, id, version)
			if err != nil {
				s.fail(w, err)
				return
			}
			defer file.Close()
			w.Header().Set("Content-Type", media)
			disposition := "attachment"
			if r.URL.Query().Get("inline") == "true" && (strings.HasPrefix(media, "image/") || media == "application/pdf" || strings.HasPrefix(media, "text/")) {
				disposition = "inline"
				if strings.HasPrefix(media, "text/") {
					w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				}
				w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
			}
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
			_, _ = io.Copy(w, file)
		}))
	}
	if s.options.Writer != nil {
		mux.HandleFunc("POST /v1/memory/commit", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			var in memory.CommitRequest
			if !decode(w, r, &in) {
				return
			}
			out, err := s.options.Writer.Commit(r.Context(), scope, in)
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, 201, map[string]any{"refs": out})
		}))
	}

	if sessions, ok := s.auth.(*Sessions); ok {
		mux.HandleFunc("POST /v1/session", sessions.Login)
		mux.HandleFunc("DELETE /v1/session", sessions.Logout)
	}
	if s.options.Workspace != nil {
		mux.HandleFunc("GET /v1/workspace", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			ctx := r.Context()
			if zone := r.Header.Get("X-PCAS-Timezone"); zone != "" {
				var err error
				ctx, err = workspace.WithInitialTimezone(ctx, zone)
				if err != nil {
					s.fail(w, err)
					return
				}
			}
			if versioned, ok := s.options.Workspace.(interface {
				SnapshotETag(context.Context, memory.Scope) (string, error)
			}); ok {
				tag, err := versioned.SnapshotETag(ctx, scope)
				if err != nil {
					s.fail(w, err)
					return
				}
				if tag != "" {
					w.Header().Set("ETag", tag)
					w.Header().Set("Cache-Control", "private, no-cache")
				}
				for _, known := range strings.Split(r.Header.Get("If-None-Match"), ",") {
					if tag != "" && (strings.TrimSpace(known) == tag || strings.TrimSpace(known) == "W/"+tag) {
						w.WriteHeader(http.StatusNotModified)
						return
					}
				}
			}
			out, err := s.options.Workspace.Snapshot(ctx, scope)
			if err != nil {
				s.fail(w, err)
				return
			}
			if _, ok := s.options.Workspace.(interface {
				SnapshotETag(context.Context, memory.Scope) (string, error)
			}); ok {
				w.Header().Set("Cache-Control", "private, no-cache")
				w.Header().Set("ETag", fmt.Sprintf("\"workspace-%s-%d-%d-%d\"", scope.OwnerID, out.Revision, out.MemoryRevision, out.SnapshotRevision))
			}
			writeJSON(w, 200, out)
		}))
		mux.HandleFunc("POST /v1/workspace/commands", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			var in workspace.Command
			if !decode(w, r, &in) {
				return
			}
			out, err := s.options.Workspace.Execute(r.Context(), scope, in)
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, 200, out)
		}))
		mux.HandleFunc("GET /v1/workspace/export", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			training := r.URL.Query().Get("training") == "true"
			data, err := s.options.Workspace.Export(r.Context(), scope, training, r.URL.Query().Get("confirmedOnly") == "true")
			if err != nil {
				s.fail(w, err)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			name := "pcas-export.json"
			if training {
				name = "pcas-training.jsonl"
				w.Header().Set("Content-Type", "application/x-ndjson")
			}
			w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
			_, _ = w.Write(data)
		}))
	}
	if s.options.Editor != nil {
		mux.HandleFunc("POST /v1/memory/correct", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			var in memory.CorrectRequest
			if !decode(w, r, &in) {
				return
			}
			out, err := s.options.Editor.Correct(r.Context(), scope, in)
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, 200, out)
		}))
		mux.HandleFunc("POST /v1/memory/delete", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			var in memory.DeleteRequest
			if !decode(w, r, &in) {
				return
			}
			if err := s.options.Editor.Delete(r.Context(), scope, in); err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, 200, map[string]bool{"deleted": true})
		}))
	}
	if s.options.Activity != nil {
		mux.HandleFunc("POST /v1/memory/use", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			var in memory.UseEvent
			if !decode(w, r, &in) {
				return
			}
			if err := s.options.Activity.RecordUse(r.Context(), scope, in); err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, 200, map[string]bool{"recorded": true})
		}))
	}
	mux.HandleFunc("GET /v1/models", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		out := []map[string]any{}
		if s.options.Models != nil {
			for _, p := range s.options.Models.Providers() {
				out = append(out, map[string]any{"id": p.ID, "name": p.Name, "protocol": p.Protocol, "model": p.Model, "available": s.options.Models.Available(p.ID), "embedding": p.Embedding, "inputPrice": p.InputPerMillion, "outputPrice": p.OutputPerMillion, "maxOutput": p.MaxOutput})
			}
		}
		writeJSON(w, 200, map[string]any{"providers": out, "chatgptEnabled": s.options.Models != nil && s.options.Models.Codex != nil, "chatgptDirectEnabled": s.options.Models != nil && s.options.Models.ChatGPT != nil})
	}))
	mux.HandleFunc("POST /v1/desk/turn", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		desk, ok := s.options.Workspace.(interface {
			DeskTurn(context.Context, memory.Scope, workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error)
		})
		if !ok {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		var in workspace.DeskTurnRequest
		if !decode(w, r, &in) {
			return
		}
		if in.SmokeID != "" && (!scope.IsOwner || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")) {
			s.fail(w, memory.ErrForbidden)
			return
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(3 * time.Minute))
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 170*time.Second)
		defer cancel()
		if reqID := strings.TrimSpace(in.RequestID); reqID != "" && s.progress != nil {
			s.progress.Start(scope.OwnerID, reqID)
			defer s.progress.Finish(reqID)
			ctx = modelcall.WithProgress(ctx, func(p ai.ToolProgress) {
				s.progress.Update(scope.OwnerID, reqID, p)
			})
		}
		out, err := desk.DeskTurn(ctx, scope, in)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("GET /v1/desk/progress/{requestId}", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		reqID := strings.TrimSpace(r.PathValue("requestId"))
		if reqID == "" || s.progress == nil {
			writeJSON(w, 200, map[string]any{"active": false})
			return
		}
		entry, ok := s.progress.Get(scope.OwnerID, reqID)
		if !ok {
			writeJSON(w, 200, map[string]any{"active": false, "requestId": reqID})
			return
		}
		writeJSON(w, 200, entry)
	}))
	mux.HandleFunc("GET /v1/desk/turns", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		desk, ok := s.options.Workspace.(interface {
			DeskTurns(context.Context, memory.Scope, string) (workspace.DeskTurnsResponse, error)
		})
		if !ok {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		out, err := desk.DeskTurns(r.Context(), scope, r.URL.Query().Get("conversationId"))
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("POST /v1/workspace/transcribe", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if s.options.Voice == nil {
			writeJSON(w, 200, map[string]any{"text": "", "configured": false})
			return
		}
		const maxVoiceBytes = 20 << 20
		r.Body = http.MaxBytesReader(w, r.Body, maxVoiceBytes+(1<<20))
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				s.fail(w, workspace.ErrFileTooLarge)
				return
			}
			s.fail(w, memory.ErrInvalid)
			return
		}
		defer r.MultipartForm.RemoveAll()
		files := r.MultipartForm.File["audio"]
		if len(files) == 0 {
			files = r.MultipartForm.File["file"]
		}
		if len(files) != 1 {
			s.fail(w, memory.ErrInvalid)
			return
		}
		fh := files[0]
		f, err := fh.Open()
		if err != nil {
			s.fail(w, memory.ErrInvalid)
			return
		}
		data, err := io.ReadAll(io.LimitReader(f, maxVoiceBytes+1))
		_ = f.Close()
		if err != nil {
			s.fail(w, memory.ErrInvalid)
			return
		}
		if len(data) == 0 {
			s.fail(w, workspace.ErrFileEmpty)
			return
		}
		if len(data) > maxVoiceBytes {
			s.fail(w, workspace.ErrFileTooLarge)
			return
		}
		filename := strings.TrimSpace(fh.Filename)
		if filename == "" {
			filename = "voice-memo.webm"
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Minute))
		workCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 90*time.Second)
		defer cancel()
		seconds := probeVoiceDurationSeconds(workCtx, data, filename)
		text, err := s.options.Voice.TranscribeVoice(workCtx, scope, bytes.NewReader(data), filename, seconds)
		if errors.Is(err, memory.ErrUnavailable) {
			writeJSON(w, 200, map[string]any{"text": "", "configured": false})
			return
		}
		if errors.Is(err, workspace.ErrBudget) {
			s.fail(w, err)
			return
		}
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{
				"error":   "transcription_failed",
				"message": "语音转写失败，请检查语音识别模型配置、余额或网络连接后重试",
			})
			return
		}
		writeJSON(w, 200, map[string]any{
			"text":             strings.TrimSpace(text),
			"configured":       true,
			"duration_seconds": math.Round(seconds*10) / 10,
		})
	}))
	for _, route := range []string{"GET /v1/chatgpt/account", "POST /v1/chatgpt/login", "POST /v1/chatgpt/logout", "GET /v1/chatgpt/limits", "GET /v1/chatgpt/models"} {
		mux.HandleFunc(route, s.authorize(s.chatgpt))
	}
	s.directChatGPTRoutes(mux)
	s.modelSettingsRoutes(mux)
	if s.options.WebDir != "" {
		mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/v1/") {
				http.NotFound(w, r)
				return
			}
			rel := filepath.Clean("/" + r.URL.Path)
			path := filepath.Join(s.options.WebDir, rel)
			if info, err := os.Stat(path); err != nil || info.IsDir() {
				path = filepath.Join(s.options.WebDir, "index.html")
			}
			// The page names its scripts by content, so a fresh page is what picks
			// up a new release; it must be checked with the server every time.
			if filepath.Base(path) == "index.html" {
				w.Header().Set("Cache-Control", "no-cache")
			}
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Referrer-Policy", "same-origin")
			http.ServeFile(w, r, path)
		})
	}
}
func (s *Server) chatgpt(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	if !scope.IsOwner {
		s.fail(w, memory.ErrForbidden)
		return
	}
	if s.options.Models == nil || s.options.Models.Codex == nil {
		s.fail(w, memory.ErrUnavailable)
		return
	}
	c := s.options.Models.Codex
	switch r.URL.Path {
	case "/v1/chatgpt/account":
		result, err := c.Account(r.Context())
		if err != nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		writeJSON(w, 200, result)
	case "/v1/chatgpt/login":
		result, err := c.Login(r.Context())
		if err != nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		writeJSON(w, 200, result)
	case "/v1/chatgpt/logout":
		if err := c.Logout(r.Context()); err != nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		writeJSON(w, 200, map[string]bool{"signedOut": true})
	case "/v1/chatgpt/limits":
		result, err := c.Limits(r.Context())
		if err != nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		writeJSON(w, 200, result)
	case "/v1/chatgpt/models":
		result, err := c.Models(r.Context())
		if err != nil {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		writeJSON(w, 200, result)
	}
}

// probeVoiceDurationSeconds measures uploaded audio length with ffprobe when
// available, falling back to a conservative bitrate estimate for streaming
// MediaRecorder blobs (such as Chrome audio/webm) that omit a duration header.
func probeVoiceDurationSeconds(ctx context.Context, data []byte, filename string) float64 {
	fallback := math.Max(1.0, float64(len(data))/8000.0)
	if fallback > 4*3600 {
		fallback = 4 * 3600
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		return fallback
	}
	dir, err := os.MkdirTemp("", "pcas-voice-probe-")
	if err != nil {
		return fallback
	}
	defer os.RemoveAll(dir)
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))
	if len(ext) > 8 || strings.ContainsAny(ext, `/\ `) {
		ext = ".webm"
	}
	if ext == "" {
		ext = ".webm"
	}
	path := filepath.Join(dir, "clip"+ext)
	if err := os.WriteFile(path, data, 0600); err != nil {
		return fallback
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(probeCtx, ffprobe, "-v", "error", "-show_entries", "format=duration", "-of", "default=noprint_wrappers=1:nokey=1", path).Output()
	if err != nil {
		return fallback
	}
	sec, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil || math.IsNaN(sec) || math.IsInf(sec, 0) || sec <= 0 {
		return fallback
	}
	if sec < 0.5 {
		sec = 0.5
	}
	if sec > 4*3600 {
		sec = 4 * 3600
	}
	return sec
}
