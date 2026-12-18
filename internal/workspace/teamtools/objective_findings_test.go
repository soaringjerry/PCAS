package teamtools

import (
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
)

func TestObjectiveFindingsKeepEvidenceWithoutPrivateToolOutput(t *testing.T) {
	var session Session
	session.recordFinding(ai.ToolTrace{Tool: "self_read_diary"}, "private diary")
	session.recordFinding(ai.ToolTrace{Tool: "archivist_read_persona"}, "private persona")
	session.recordFinding(ai.ToolTrace{Tool: "archivist_read_evidence"}, "Thursday")
	got := session.ObjectiveFindings()
	if strings.Contains(got, "private") || !strings.Contains(got, "Thursday") || !strings.Contains(session.FindingsContext(), "private diary") {
		t.Fatal(got)
	}
}
