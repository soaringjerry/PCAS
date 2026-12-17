package httpapi

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/curiosity"
	"github.com/soaringjerry/PCAS/internal/workspace/dream"
)

type reviewWorkspace struct{ diaryWorkspace }

func (reviewWorkspace) ListDreamStatus(context.Context, memory.Scope) (dream.Status, error) {
	return dream.Status{Status: "done"}, nil
}

func (reviewWorkspace) GetCuriosityStatus(context.Context, memory.Scope) (curiosity.Status, error) {
	return curiosity.Status{Status: "done"}, nil
}

func (reviewWorkspace) EnqueueManualDreamReview(context.Context, memory.Scope) (int, error) {
	return 1, nil
}

func (reviewWorkspace) EnqueueManualCuriosity(_ context.Context, _ memory.Scope, topic string) (int, error) {
	if topic != "language" {
		return 0, memory.ErrInvalid
	}
	return 1, nil
}

func (reviewWorkspace) ResolveDreamClarification(_ context.Context, _ memory.Scope, id memory.ID, state string) error {
	if !id.Valid() || state != "resolved" {
		return memory.ErrInvalid
	}
	return nil
}

func (reviewWorkspace) RespondCuriosityNudge(_ context.Context, _ memory.Scope, id memory.ID, state string) error {
	if !id.Valid() || state != "liked" {
		return memory.ErrInvalid
	}
	return nil
}

func TestReviewRoutesRequireOwnerForStatusRunAndResponse(t *testing.T) {
	id := string(memory.NewID())
	for _, owner := range []bool{true, false} {
		server := New(nil, nil, scopedAuth{memory.Scope{OwnerID: memory.NewID(), PrincipalID: "test", IsOwner: owner}}, nil, slog.Default(), Options{Workspace: reviewWorkspace{}})
		for _, tc := range []struct{ method, path, body string }{
			{"GET", "dream/status", ""}, {"GET", "curiosity/status", ""},
			{"POST", "dream/run", ""}, {"POST", "curiosity/run", `{"topic":"language"}`},
			{"POST", "dream/clarifications/" + id, `{"state":"resolved"}`},
			{"POST", "curiosity/nudges/" + id, `{"state":"liked"}`},
		} {
			r := httptest.NewRequest(tc.method, "/v1/workspace/self/"+tc.path, strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Authorization", "Bearer synthetic")
			w := httptest.NewRecorder()
			server.ServeHTTP(w, r)
			if owner && w.Code != 200 || !owner && w.Code != 403 {
				t.Fatal(tc.path, owner, w.Code, w.Body.String())
			}
		}
	}
}
