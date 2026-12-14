package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

type sweepWorkspace struct {
	workspace.API
	workspace.LibraryReader
	workspace.OntologyManager
	calls []workspace.OntologyUnknownSweepOptions
}

func (s *sweepWorkspace) SweepOntologyUnknowns(_ context.Context, _ memory.Scope, opts workspace.OntologyUnknownSweepOptions) (workspace.OntologyUnknownSweepResult, error) {
	s.calls = append(s.calls, opts)
	return workspace.OntologyUnknownSweepResult{DryRun: opts.DryRun}, nil
}

func TestUnknownSweepRequiresOwnerAndForwardsPreviewOptions(t *testing.T) {
	stub := &sweepWorkspace{}
	for _, test := range []struct {
		owner  bool
		body   string
		status int
	}{
		{false, `{}`, 403}, {true, `{"maxBatches":"bad"}`, 400}, {true, `{"dryRun":true,"useAI":false,"maxBatches":2}`, 200}, {true, `{"autoApply":true}`, 200},
	} {
		auth := staticAuth{scope: memory.Scope{OwnerID: memory.NewID(), PrincipalID: "user", IsOwner: test.owner}}
		srv := New(nil, nil, auth, nil, nil, Options{Workspace: stub})
		req := httptest.NewRequest(http.MethodPost, "/v1/workspace/knowledge/audit/unknowns", strings.NewReader(test.body))
		req.Header.Set("Authorization", "Bearer test")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != test.status {
			t.Fatal(rec.Code, rec.Body.String())
		}
	}
	if len(stub.calls) != 2 || stub.calls[0] != (workspace.OntologyUnknownSweepOptions{DryRun: true, MaxBatches: 2}) || stub.calls[1] != (workspace.OntologyUnknownSweepOptions{UseAI: true, AutoApply: true}) {
		t.Fatal(stub.calls)
	}
}
