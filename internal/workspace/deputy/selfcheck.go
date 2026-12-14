package deputy

import (
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/workspace/secretary"
)

// selfcheckLimit is the longest time of a self-check. The self-check also
// gets no more time than the answer took, so that a run stays inside its
// wall clock budget.
const selfcheckLimit = 30 * time.Second

// Selfchecks reports whether a run of this memory tier checks its own draft.
// A light run does not.
func Selfchecks(tier string) bool { return tier != "light" }

// SelfcheckBudget is the time that the self-check of a run gets.
func SelfcheckBudget(answer time.Duration) time.Duration { return min(answer, selfcheckLimit) }

// SelfcheckInput is the model input of a self-check: the brief of the run
// and the draft.
func SelfcheckInput(brief, draft string) string { return brief + "\n待自查草稿：\n" + draft }

// SelfcheckPrompt builds the cache-preserving self-check prompt by keeping the
// exact brief + draft prefix and appending the deputy-selfcheck directive at
// the end.
func SelfcheckPrompt(brief, draft string) string {
	return brief + "\n待自查草稿：\n" + draft + "\n\n" + strings.TrimSpace(prompts.Part("deputy-selfcheck"))
}

// AcceptSelfcheck keeps the draft if the review failed, added commentary,
// returned no text, or changed the number of checklist entries.
func AcceptSelfcheck(draft, checked string, err error) (text, fallback string) {
	if err != nil {
		return draft, secretary.ErrorType("selfcheck", err)
	}
	if strings.TrimSpace(checked) == "" || secretary.HasEditorialLeak("", draft, checked) ||
		len(Checklist(checked)) != len(Checklist(draft)) {
		return draft, "selfcheck_output_rejected"
	}
	return checked, ""
}

// SettledCost is the cost of a run's answer call. A recorded bill replaces
// the reported cost. A call whose outcome is not known costs its reservation
// at least.
func SettledCost(reported float64, billed *float64, unknown bool, reserved float64) float64 {
	cost := reported
	if billed != nil {
		cost = *billed
	}
	if unknown {
		cost = max(cost, reserved)
	}
	return cost
}
