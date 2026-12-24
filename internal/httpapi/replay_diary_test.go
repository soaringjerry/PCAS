package httpapi

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/activity"
)

type observeDiaryWorkspace struct{ observeWorkspace }

func (o observeDiaryWorkspace) UsageReplayDiary(_ context.Context, scope memory.Scope, usage string, round int) (activity.ReplayDiary, error) {
	if scope.OwnerID != o.owner || usage != o.usage || round != 2 {
		return activity.ReplayDiary{}, memory.ErrNotFound
	}
	return activity.ReplayDiary{Round: 2, Items: []activity.ReplayDiaryItem{{Text: "Synthetic entry", Version: 3}}}, nil
}

func TestObserveDiaryRequiresOwnerAndRecordedRound(t *testing.T) {
	o := observeDiaryWorkspace{observeWorkspace{owner: memory.NewID(), usage: string(memory.NewID())}}
	owner := memory.Scope{OwnerID: o.owner, PrincipalID: "owner", IsOwner: true}
	guest, foreign := owner, owner
	guest.IsOwner, foreign.OwnerID = false, memory.NewID()
	for _, tc := range []struct {
		scope        memory.Scope
		usage, round string
		code         int
	}{
		{owner, o.usage, "2", 200},
		{guest, o.usage, "2", 403},
		{foreign, o.usage, "2", 404},
		{owner, o.usage, "1", 404},
		{owner, string(memory.NewID()), "2", 404},
		{owner, "invalid", "2", 400},
		{owner, o.usage, "0", 400},
		{owner, o.usage, "-1", 400},
		{owner, o.usage, "02", 400},
		{owner, o.usage, "SELF1", 400},
	} {
		server := New(nil, nil, staticAuth{tc.scope}, nil, slog.Default(), Options{Workspace: o})
		req := httptest.NewRequest("GET", "/v1/workspace/usage/calls/"+tc.usage+"/replay/diary/"+tc.round, nil)
		w := httptest.NewRecorder()
		server.ServeHTTP(w, req)
		if w.Code != tc.code || w.Header().Get("Cache-Control") != "no-store" ||
			strings.Contains(w.Body.String(), "Synthetic entry") != (tc.code == 200) {
			t.Fatal(tc.round, tc.code, w.Code, w.Body.String())
		}
	}
}
