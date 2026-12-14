package harvest

import (
	"encoding/json"
	"strings"

	"github.com/soaringjerry/PCAS/internal/interpretation/extraction"
)

// RecordedClaim is a current claim joined to its exact evidence span.
// Database ordering cannot establish which item survived application.
type RecordedClaim struct {
	Claim
	ID    string
	Text  string
	Quote string
}

func (t *Trace) MatchClaims(claims []RecordedClaim) {
	t.Claims = nil
	out, valid := extraction.ParseOutput(t.Output)
	if !valid {
		return
	}
	used := map[string]bool{}
	var matched []Claim
	for _, item := range out.Items {
		var match *RecordedClaim
		for i, c := range claims {
			if strings.TrimSpace(c.Text) == strings.TrimSpace(item.Text) && c.Quote == item.Quote {
				if match != nil && match.ID != c.ID {
					return
				}
				match = &claims[i]
			}
		}
		if match == nil || used[match.ID] {
			return
		}
		used[match.ID] = true
		matched = append(matched, match.Claim)
	}
	t.Claims = matched
}

// An extraction can include earlier source or desk messages omitted from
// memoryRefs. Require evidence for each, even when the current source is safe.
func (t Trace) HasAdjacentLineage() bool {
	var input struct {
		Adjacent []struct{ ID, Role string } `json:"adjacent_messages"`
	}
	if json.Unmarshal([]byte(t.Prompt.Raw), &input) != nil {
		return false
	}
	for _, a := range input.Adjacent {
		found := false
		for _, ref := range t.Lineage {
			if ref.ID == a.ID {
				found = true
				break
			}
		}
		if !found || a.ID == "" || clean(a.Role) == "x_reference" {
			return false
		}
	}
	return true
}
