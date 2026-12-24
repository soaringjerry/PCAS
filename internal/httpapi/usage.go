package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/soaringjerry/PCAS/internal/memory"
)

type usageReader interface {
	UsageSummary(context.Context, memory.Scope, string, string) (json.RawMessage, error)
	UsageCalls(context.Context, memory.Scope, int, string) (json.RawMessage, error)
}

type usageCallByIDReader interface {
	UsageCallByID(context.Context, memory.Scope, string) (json.RawMessage, error)
}

type usageCallTraceReader interface {
	UsageCallTrace(context.Context, memory.Scope, string) (json.RawMessage, error)
}

type modelCallPayloadReader interface {
	ModelCallPayload(context.Context, memory.Scope, string) (json.RawMessage, error)
}

type usageCallsByRunReader interface {
	UsageCallsByRun(context.Context, memory.Scope, string) (json.RawMessage, error)
}

type dayActivityReader interface {
	DayActivity(context.Context, memory.Scope, string, int, int) (json.RawMessage, error)
}

type dayActivityHourReader interface {
	DayActivityHour(context.Context, memory.Scope, string, int, int, int) (json.RawMessage, error)
}

type tidyDecisionsReader interface {
	TidyDecisions(context.Context, memory.Scope, string, int, int) (json.RawMessage, error)
}

type inputCoverageReader interface {
	InputCoverage(context.Context, memory.Scope) (json.RawMessage, error)
}

func (s *Server) usageRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/workspace/model-calls/{id}/cache-xray", s.authorize(s.cacheXRay))
	mux.HandleFunc("GET /v1/workspace/usage/calls/{id}/replay", s.authorize(s.usageReplay))
	mux.HandleFunc("GET /v1/workspace/usage/calls/{id}/replay/guard/{drawer}", s.authorize(s.usageReplayGuard))
	mux.HandleFunc("GET /v1/workspace/usage/calls/{id}/replay/diary/{round}", s.authorize(s.usageReplayDiary))
	mux.HandleFunc("POST /v1/workspace/usage/calls/{id}/replay/memory", s.authorize(s.usageReplayMemory))
	mux.HandleFunc("GET /v1/workspace/usage", s.authorize(s.usageSummary))
	mux.HandleFunc("GET /v1/workspace/usage/calls", s.authorize(s.usageCalls))
	mux.HandleFunc("GET /v1/workspace/usage/calls/{id}", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		reader, ok := s.options.Workspace.(usageCallByIDReader)
		if !ok {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		out, err := reader.UsageCallByID(r.Context(), scope, r.PathValue("id"))
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("GET /v1/workspace/usage/calls/{id}/trace", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		reader, ok := s.options.Workspace.(usageCallTraceReader)
		if !ok {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		out, err := reader.UsageCallTrace(r.Context(), scope, r.PathValue("id"))
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("GET /v1/workspace/model-calls/{id}/payload", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		reader, ok := s.options.Workspace.(modelCallPayloadReader)
		if !ok {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		out, err := reader.ModelCallPayload(r.Context(), scope, r.PathValue("id"))
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
	// One local day of recorded work: events, cost, and reasons.
	mux.HandleFunc("GET /v1/workspace/activity/day", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		reader, ok := s.options.Workspace.(dayActivityReader)
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		if !ok {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		limit, offset, hour := 0, 0, -1
		for name, target := range map[string]*int{"limit": &limit, "offset": &offset} {
			if raw := r.URL.Query().Get(name); raw != "" {
				value, err := strconv.Atoi(raw)
				if err != nil || value < 0 {
					s.fail(w, memory.ErrInvalid)
					return
				}
				*target = value
			}
		}
		if raw := r.URL.Query().Get("hour"); raw != "" {
			value, err := strconv.Atoi(raw)
			if err != nil || value < 0 || value > 24 {
				s.fail(w, memory.ErrInvalid)
				return
			}
			hour = value
		}
		// One response holds at most 2000 events. The response reports the
		// number that it leaves out, and offset reads them.
		limit = min(limit, 2000)
		var out json.RawMessage
		var err error
		if hour >= 0 {
			hr, ok := s.options.Workspace.(dayActivityHourReader)
			if !ok {
				s.fail(w, memory.ErrUnavailable)
				return
			}
			out, err = hr.DayActivityHour(r.Context(), scope, r.URL.Query().Get("date"), hour, limit, offset)
		} else {
			out, err = reader.DayActivity(r.Context(), scope, r.URL.Query().Get("date"), limit, offset)
		}
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("GET /v1/workspace/tidy-decisions", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		reader, ok := s.options.Workspace.(tidyDecisionsReader)
		if !ok {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		limit, offset := 40, 0
		for name, target := range map[string]*int{"limit": &limit, "offset": &offset} {
			if raw := r.URL.Query().Get(name); raw != "" {
				value, err := strconv.Atoi(raw)
				if err != nil || value < 0 {
					s.fail(w, memory.ErrInvalid)
					return
				}
				*target = value
			}
		}
		out, err := reader.TidyDecisions(r.Context(), scope, r.URL.Query().Get("decision"), limit, offset)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("GET /v1/workspace/input-coverage", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		reader, ok := s.options.Workspace.(inputCoverageReader)
		if !ok {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		out, err := reader.InputCoverage(r.Context(), scope)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
}

func (s *Server) usageReader(w http.ResponseWriter, scope memory.Scope) (usageReader, bool) {
	if !scope.IsOwner {
		s.fail(w, memory.ErrForbidden)
		return nil, false
	}
	reader, ok := s.options.Workspace.(usageReader)
	if !ok {
		s.fail(w, memory.ErrUnavailable)
	}
	return reader, ok
}

func (s *Server) usageSummary(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	reader, ok := s.usageReader(w, scope)
	if !ok {
		return
	}
	out, err := reader.UsageSummary(r.Context(), scope, r.URL.Query().Get("from"), r.URL.Query().Get("to"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) usageCalls(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	if runID := r.URL.Query().Get("runId"); runID != "" {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		byRun, ok := s.options.Workspace.(usageCallsByRunReader)
		if !ok {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		out, err := byRun.UsageCallsByRun(r.Context(), scope, runID)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	reader, ok := s.usageReader(w, scope)
	if !ok {
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		var err error
		limit, err = strconv.Atoi(raw)
		if err != nil || limit < 1 {
			s.fail(w, memory.ErrInvalid)
			return
		}
	}
	if limit > 100 {
		limit = 100
	}
	out, err := reader.UsageCalls(r.Context(), scope, limit, r.URL.Query().Get("before"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
