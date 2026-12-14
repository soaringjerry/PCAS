package teamtools

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestProjectInspectionUsesOnlyAgentVisibleFields(t *testing.T) {
	id := string(memory.NewID())
	st := &fakeToolsStore{projects: map[string]ProjectInspection{id: {
		Project: workspace.Item{ID: id, Title: "visible", Goal: "approved"},
		Tasks:   []workspace.Item{{Title: "task"}},
	}}}
	s := NewSession(SessionConfig{Deps: Dependencies{Store: st}, Projects: []workspace.Item{{ID: id, Title: "private title", Goal: "private goal"}}})
	call := ai.ToolCall{Name: "shopkeeper_inspect", Arguments: json.RawMessage(`{"project":"P1"}`)}
	out, tr := s.Execute(t.Context(), call)
	if tr.Error != "" || strings.Contains(out+tr.Summary, "private") || !strings.Contains(out, "approved") || !strings.Contains(tr.Summary, "visible") {
		t.Fatalf("out=%s trace=%+v", out, tr)
	}
	st.projectErr = memory.ErrForbidden
	out, tr = s.Execute(t.Context(), call)
	if tr.Error == "" || strings.Contains(out, "approved") || strings.Contains(out, "private") {
		t.Fatalf("out=%s trace=%+v", out, tr)
	}
}
