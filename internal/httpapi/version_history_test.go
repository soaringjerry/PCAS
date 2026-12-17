package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	v "github.com/soaringjerry/PCAS/internal/workspace/versioning"
)

type historyAPI interface{ v.API }
type historyWorkspace struct {
	workspace.API
	historyAPI
}

func (h historyWorkspace) ListVersions(_ context.Context, s memory.Scope, k v.ObjectKind, id string, n int) ([]v.VersionEntry, error) {
	if !s.IsOwner || string(s.OwnerID) != id || k != v.GlobalHandover || n != 5 {
		return nil, memory.ErrInvalid
	}
	return []v.VersionEntry{{Version: 4}}, nil
}
func TestHistoryRequiresOwnerAndValidVersionNumbers(t *testing.T) {
	owner := memory.NewID()
	server := New(nil, nil, NewOwnerToken("synthetic", owner), nil, slog.Default(), Options{Workspace: historyWorkspace{}})
	path := "/v1/workspace/versions/global_handover/self"
	for _, tc := range []struct {
		method, path, body string
		auth               bool
		code               int
	}{
		{"GET", path, "", false, 401}, {"GET", path + "?limit=5", "", true, 200}, {"GET", path + "?limit=-1", "", true, 400},
		{"GET", path + "/diff?from=0&to=1", "", true, 400}, {"POST", path + "/restore", `{"version":-3}`, true, 400},
		{"POST", "/v1/workspace/conflicts/" + string(memory.NewID()) + "/resolve", `{"choice":"custom"}`, true, 400},
		{"GET", "/v1/workspace/versions/global_handover/" + string(memory.NewID()), "", true, 400},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		if tc.auth {
			r.Header.Set("Authorization", "Bearer synthetic")
		}
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		if w.Code != tc.code || w.Code == http.StatusOK && !strings.Contains(w.Body.String(), `"version":4`) {
			t.Fatal(tc, w.Code, w.Body.String())
		}
	}
}

func (historyWorkspace) CompareVersions(_ context.Context, _ memory.Scope, k v.ObjectKind, id string, a, b int) ([]v.DiffChange, error) {
	if k != v.WorkItem || id == "" || a != 7 || b != 2 {
		return nil, memory.ErrInvalid
	}
	return v.DiffText("current", "old"), nil
}
func (historyWorkspace) RestoreVersion(_ context.Context, _ memory.Scope, _ v.ObjectKind, _ string, n int, reason string) (v.VersionEntry, error) {
	if n != 2 || reason != "recover" {
		return v.VersionEntry{}, memory.ErrInvalid
	}
	return v.VersionEntry{Version: 8}, nil
}
func (historyWorkspace) ListConflicts(_ context.Context, _ memory.Scope, k v.ObjectKind, id, state string) ([]v.ConflictRecord, error) {
	if k != v.WorkItem || id == "" || state != "open" {
		return nil, memory.ErrInvalid
	}
	return []v.ConflictRecord{{FieldPath: "title"}}, nil
}
func (historyWorkspace) ResolveConflict(_ context.Context, _ memory.Scope, id, choice, custom string) (v.ConflictRecord, error) {
	if choice != "custom" || custom != "final" {
		return v.ConflictRecord{}, memory.ErrInvalid
	}
	return v.ConflictRecord{ID: id, State: "resolved_custom"}, nil
}
func TestVersionRoutesForwardComparisonsRestoresAndConflictChoices(t *testing.T) {
	server := New(nil, nil, NewOwnerToken("synthetic", memory.NewID()), nil, slog.Default(), Options{Workspace: historyWorkspace{}})
	id := string(memory.NewID())
	path := "/v1/workspace/versions/work_item/" + id
	for _, tc := range []struct{ method, path, body, want string }{
		{"GET", path + "/diff?from=7&to=2", "", `"kind":"change"`},
		{"POST", path + "/restore", `{"version":2,"reason":"recover"}`, `"version":8`},
		{"GET", "/v1/workspace/conflicts?kind=work_item&id=" + id, "", `"fieldPath":"title"`},
		{"POST", "/v1/workspace/conflicts/" + id + "/resolve", `{"choice":"custom","customText":"final"}`, `"state":"resolved_custom"`},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		r.Header.Set("Authorization", "Bearer synthetic")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		if w.Code != 200 || !strings.Contains(w.Body.String(), tc.want) {
			t.Fatal(tc, w.Code, w.Body.String())
		}
	}
}
