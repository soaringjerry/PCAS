package httpapi

import (
	"context"
	"net/http"
	"strconv"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/activity"
)

type replayDiaryReader interface {
	UsageReplayDiary(context.Context, memory.Scope, string, int) (activity.ReplayDiary, error)
}

func (s *Server) usageReplayDiary(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
	if !scope.IsOwner {
		s.fail(w, memory.ErrForbidden)
		return
	}
	id, raw := r.PathValue("id"), r.PathValue("round")
	round, err := strconv.Atoi(raw)
	if !memory.ID(id).Valid() || err != nil || round < 1 || strconv.Itoa(round) != raw {
		s.fail(w, memory.ErrInvalid)
		return
	}
	reader, ok := s.options.Workspace.(replayDiaryReader)
	if !ok {
		s.fail(w, memory.ErrUnavailable)
		return
	}
	result, err := reader.UsageReplayDiary(r.Context(), scope, id, round)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
