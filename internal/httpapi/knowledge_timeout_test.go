package httpapi

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
)

type knowledgeTimeoutAPI struct {
	workspace.API
	workspace.LibraryReader
	workspace.KnowledgeRepoReader
	workspace.OntologyManager
	remaining time.Duration
}

func (a *knowledgeTimeoutAPI) record(ctx context.Context) {
	deadline, _ := ctx.Deadline()
	a.remaining = time.Until(deadline)
}
func (a *knowledgeTimeoutAPI) WeaveGraph(ctx context.Context, _ memory.Scope, _ string) (graphintel.WeaveApplySummary, error) {
	a.record(ctx)
	return graphintel.WeaveApplySummary{}, nil
}
func (a *knowledgeTimeoutAPI) RunGraphDetective(ctx context.Context, _ memory.Scope) (graphintel.DetectiveRunResult, error) {
	a.record(ctx)
	return graphintel.DetectiveRunResult{}, nil
}
func (a *knowledgeTimeoutAPI) AuditOntologyWithAI(ctx context.Context, _ memory.Scope) (workspace.OntologyAIAuditResult, error) {
	a.record(ctx)
	return workspace.OntologyAIAuditResult{}, nil
}

func TestKnowledgeAIRequestsReceiveFullNinetySecondDeadline(t *testing.T) {
	auth := &scopedAuth{memory.Scope{OwnerID: memory.NewID(), PrincipalID: "owner", IsOwner: true}}
	api := &knowledgeTimeoutAPI{}
	h := New(nil, nil, auth, nil, slog.Default(), Options{Workspace: api})
	for _, route := range []string{"weave", "detective/run", "audit/ai"} {
		api.remaining = 0
		r := httptest.NewRequest("POST", "/v1/workspace/knowledge/"+route, nil)
		r.Header.Set("Authorization", "Bearer test")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 || api.remaining < 85*time.Second || api.remaining > 90*time.Second {
			t.Errorf("%s: HTTP %d with %s remaining", route, w.Code, api.remaining)
		}
	}
}
