package deputy

import (
	"context"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

type isolatedRequest struct {
	*requestStore
	checked bool
}

func (s *isolatedRequest) Recall(ctx context.Context, _ string, _ memory.RecallRequest, _ memory.Budget, _ []string) (memory.RecallResult, error) {
	s.checked = true
	if memory.GatewayFrom(ctx) != nil || memory.ProbeFrom(ctx).ToolIndex != 0 {
		return memory.RecallResult{}, memory.ErrForbidden
	}
	return s.recall, nil
}

func TestDelegatedRequestDoesNotUseSecretaryAdmissions(t *testing.T) {
	g := memory.NewContextGateway()
	g.Block(memory.ContextEvent{Ref: memory.Ref{ID: "private", Kind: memory.ClaimKind, Version: 1}, Actor: "privacy_guard", Reason: "mcp_denied"})
	ctx := memory.WithProbe(memory.WithContextGateway(t.Context(), g), 2, 4, "reader")
	store := &isolatedRequest{requestStore: newRequestStore()}
	now := time.Now()
	err := Request(ctx, store, workspace.Command{Type: "requestRun", ThingID: requestItem, AgentID: "a", Kind: "draft", Prompt: "准备草稿"}, nil, now, now)
	if err != nil || !store.checked || store.inserted == nil || len(g.Events()) != 1 {
		t.Fatal(err, g.Events())
	}
}
