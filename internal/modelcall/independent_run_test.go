package modelcall

import (
	"context"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestIndependentRunContextIsolatesTurnAndPrivacyWithoutDroppingCancellation(t *testing.T) {
	type key struct{}
	base, cancel := context.WithCancel(context.WithValue(t.Context(), key{}, "history"))
	defer cancel()
	g := memory.NewContextGateway()
	parent := memory.WithProbe(memory.WithContextGateway(base, g), 2, 7, "reader")
	parent = WithExecution(parent, Request{ContextGateway: g, RequireLocal: true})
	CountFiltered(parent, 2)
	child := IndependentRunContext(parent)
	if _, ok := Execution(child); ok || memory.GatewayFrom(child) != nil || memory.ProbeFrom(child) != (memory.ContextEvent{}) || child.Value(key{}) != "history" {
		t.Fatal("delegation retained parent execution or lost history")
	}
	CountFilteredRef(child, memory.Ref{ID: "independent", Kind: memory.ClaimKind, Version: 1})
	if len(g.Events()) != 0 || privacyEvents(parent, "answer")[0].Count != 2 || privacyEvents(child, "answer")[0].Count != 1 || memory.GatewayFrom(parent) != g || memory.ProbeFrom(parent).ToolIndex != 7 {
		t.Fatal("parent and child shared receipts")
	}
	cancel()
	if child.Err() != context.Canceled {
		t.Fatal("caller cancellation lost")
	}
}
