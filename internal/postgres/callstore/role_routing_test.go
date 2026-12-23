package callstore

import (
	"testing"

	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/worker"
)

func TestRoleRoutingReturnsOnlySavedPreferences(t *testing.T) {
	j := Journal{}
	for _, purpose := range []string{"organize", "alias_scan", "alias_confirm", "extraction", "date_tidy", "topic_project", "compare"} {
		h := j.RoleRouting(t.Context(), modelcall.Request{Function: purpose, Policy: worker.Job{}})
		if h.PreferredTier != "" || h.PreferredProvider != "" {
			t.Errorf("%s: %+v", purpose, h)
		}
	}
	for _, purpose := range []string{"secretary", "deputy", "organize", "handover"} {
		h := j.RoleRouting(t.Context(), modelcall.Request{Function: purpose, Policy: InteractiveCallPolicy{}})
		if h.PreferredTier != "" {
			t.Errorf("%s: %+v", purpose, h)
		}
	}
	if got := baseRoleKeyForRequest(modelcall.Request{Function: "dream_review", Stage: "dream.review:2026-12-23"}); got != "archivist" {
		t.Fatalf("expected dream_review to route under archivist (background), got %q", got)
	}
}
