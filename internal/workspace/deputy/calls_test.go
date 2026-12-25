package deputy

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestARunReservesTheInstructionsItIsAnsweredWith(t *testing.T) {
	for _, kind := range []string{"breakdown", "revise"} {
		request := AnswerRequest("o", "t", Snapshot{Run: workspace.Run{ID: "r", Kind: kind, Brief: "简报"}})
		if CostInput(kind, "简报") != request.Instructions.Text()+"简报" {
			t.Fatalf("%s reserves other instructions than its answer uses", kind)
		}
	}
	if instruction, _ := Instructions("revise"); instruction.Text() != prompts.Must("document-revise").Text() {
		t.Fatal("a revision is not answered with its own instructions")
	}
}

func TestSavedRunRetainsAnswerAndSelfcheckByteBoundaries(t *testing.T) {
	const prefix = "示例项目交接\n"
	run := workspace.Run{Brief: prefix + "事项：校对", CachePrefixBytes: len(prefix)}
	finished := Finish(t.Context(), current(), workspace.Run{}, run, End{}, at)
	raw, err := json.Marshal(finished.Run)
	if err != nil {
		t.Fatal(err)
	}
	var saved workspace.Run
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	answer := AnswerRequest("owner", "token", Snapshot{Run: saved, RawPrompt: saved.Brief})
	if answer.CachePrefixBytes != len(prefix) || answer.StaticPrefixBytes != len(prefix) || !strings.HasPrefix(answer.ModelInput, prefix) {
		t.Fatalf("answer prefix has %d/%d bytes, want %d", answer.CachePrefixBytes, answer.StaticPrefixBytes, len(prefix))
	}
	check := SelfcheckRequest("owner", "token", saved, "初稿")
	if check.CachePrefixBytes != len(prefix) || check.StaticPrefixBytes != len(prefix) || !strings.HasPrefix(check.ModelInput, run.Brief) {
		t.Fatalf("self-check did not preserve static prefix %d (got %d/%d) over full brief", len(prefix), check.CachePrefixBytes, check.StaticPrefixBytes)
	}
}
