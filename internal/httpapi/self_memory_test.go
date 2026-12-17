package httpapi

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	sm "github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
	v "github.com/soaringjerry/PCAS/internal/workspace/versioning"
)

type diaryWorkspace struct {
	workspace.API
	historyAPI
}

func (diaryWorkspace) ListVersions(_ context.Context, scope memory.Scope, k v.ObjectKind, id string, _ int) ([]v.VersionEntry, error) {
	if k != v.SelfState || id != string(scope.OwnerID) {
		return nil, memory.ErrInvalid
	}
	return []v.VersionEntry{{Version: 1}}, nil
}
func (diaryWorkspace) GetStateCard(context.Context, memory.Scope) (sm.StateCard, error) {
	return sm.StateCard{Mood: "quiet"}, nil
}
func (diaryWorkspace) UpsertStateCard(_ context.Context, _ memory.Scope, in sm.StateCard) (sm.StateCard, error) {
	return in, nil
}
func (diaryWorkspace) GetSelfSettings(context.Context, memory.Scope) (sm.SelfSettings, error) {
	return sm.DefaultSettings(), nil
}
func (diaryWorkspace) UpsertSelfSettings(_ context.Context, _ memory.Scope, in sm.SelfSettings) (sm.SelfSettings, error) {
	return in, nil
}
func (diaryWorkspace) CreateSelfMemory(_ context.Context, _ memory.Scope, in sm.SelfMemory) (sm.SelfMemory, error) {
	return in, nil
}
func (diaryWorkspace) SearchSelfMemories(_ context.Context, _ memory.Scope, q sm.Query) ([]sm.SelfMemory, error) {
	if q.Since == nil || q.Kind != sm.DreamJournal || q.Text != "note" || q.Limit != 12 {
		return nil, memory.ErrInvalid
	}
	return []sm.SelfMemory{{Kind: q.Kind}}, nil
}
func (diaryWorkspace) ResetSelfMemory(_ context.Context, _ memory.Scope, mode string, since *time.Time) (sm.ResetResult, error) {
	if mode != "since" || since == nil {
		return sm.ResetResult{}, memory.ErrInvalid
	}
	return sm.ResetResult{Withdrawn: 2}, nil
}

func TestSelfMemoryRoutesRequireOwnerAndValidateFilters(t *testing.T) {
	server := New(nil, nil, NewOwnerToken("synthetic", memory.NewID()), nil, slog.Default(), Options{Workspace: diaryWorkspace{}})
	for _, tc := range []struct {
		method, path, body, want string
		code                     int
	}{
		{"GET", "state", "", "quiet", 200},
		{"PUT", "state", `{"mood":"bright"}`, "bright", 200},
		{"GET", "settings", "", "default-minimal", 200},
		{"PUT", "settings", `{"dreamHour":6}`, `"dreamHour":6`, 200},
		{"PUT", "settings", `{"dreamHour":24}`, "", 400},
		{"GET", "memories?q=note&kind=dream_journal&limit=12&since=2026-02-01T00:00:00Z", "", "dream_journal", 200},
		{"GET", "memories?entityId=bad", "", "", 400},
		{"GET", "memories?since=bad", "", "", 400},
		{"POST", "memories", `{"kind":"independent_view","text":"note"}`, "note", 200},
		{"POST", "memories", `{"kind":"other","text":"note"}`, "", 400},
		{"POST", "reset", `{"mode":"since"}`, "", 400},
		{"POST", "reset", `{"mode":"since","since":"2026-01-01T00:00:00Z"}`, `"withdrawn":2`, 200},
		{"GET", "versions/self_state/self", "", `"version":1`, 200},
		{"GET", "versions/self_state/" + string(memory.NewID()), "", "", 400},
	} {
		path := "/v1/workspace/self/" + tc.path
		if strings.HasPrefix(tc.path, "versions/") {
			path = "/v1/workspace/" + tc.path
		}
		for _, auth := range []bool{false, true} {
			r := httptest.NewRequest(tc.method, path, strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/json")
			code := 401
			if auth {
				r.Header.Set("Authorization", "Bearer synthetic")
				code = tc.code
			}
			w := httptest.NewRecorder()
			server.ServeHTTP(w, r)
			if w.Code != code || auth && !strings.Contains(w.Body.String(), tc.want) {
				t.Fatal(tc, w.Code, w.Body.String())
			}
		}
	}
}

func TestSelfMemoryRoutesDenyAgentScopes(t *testing.T) {
	server := New(nil, nil, scopedAuth{memory.Scope{OwnerID: memory.NewID(), PrincipalID: "agent"}}, nil, slog.Default(), Options{Workspace: diaryWorkspace{}})
	for _, path := range []string{"memories", "state", "settings", "reset"} {
		method := "GET"
		if path == "reset" {
			method = "POST"
		}
		w := httptest.NewRecorder()
		server.ServeHTTP(w, httptest.NewRequest(method, "/v1/workspace/self/"+path, nil))
		if w.Code != 403 {
			t.Fatal(path, w.Code)
		}
	}
}
