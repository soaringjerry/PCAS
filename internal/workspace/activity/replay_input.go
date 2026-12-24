package activity

import (
	"slices"
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
)

type replayInputMark struct {
	segment, form string
	pointer       string
	source        memory.Ref
}

// LocateInputMarks validates formatter receipts against the captured model
// input. The caller has already checked the ordered dependency list against
// this answer's manifest. The replay never contains these offsets or hashes.
func (in *ReplayInput) LocateInputMarks(call CacheCall, refs []memory.Ref, marks []memory.InputMark) {
	if in.CacheXRay == nil {
		return
	}
	in.inputMarks = make(map[memory.Ref][]replayInputMark)
	for _, mark := range marks {
		if mark.Slot < 1 || mark.Slot > len(refs) || !mark.Matches(call.ModelInput) {
			continue
		}
		ref := refs[mark.Slot-1]
		if !ref.ID.Valid() || ref.Version < 1 || ref.Kind != memory.SourceKind && ref.Kind != memory.ClaimKind {
			continue
		}
		switch mark.Form {
		case "summary", "other":
		case "source":
			if ref.Kind != memory.SourceKind {
				continue
			}
		default:
			continue
		}
		for _, seg := range in.CacheXRay.Segments.Current {
			if seg.Role != "tail" && seg.Role != "bp2" && seg.Role != "bp3" ||
				seg.StartByte > len(call.Instructions)+mark.Start || seg.EndByte < len(call.Instructions)+mark.End {
				continue
			}
			receipt := replayInputMark{segment: seg.ID, form: mark.Form}
			if mark.Form == "summary" {
				if alias, _, ok := strings.Cut(call.ModelInput[mark.Start:mark.End], " | "); ok && replayAlias.MatchString(alias) {
					receipt.pointer = alias
				}
			}
			in.inputMarks[ref] = append(in.inputMarks[ref], receipt)
			if mark.Form == "source" && mark.AnchorFor > 0 && mark.AnchorFor <= len(refs) {
				if claim := refs[mark.AnchorFor-1]; claim.Kind == memory.ClaimKind && claim.ID.Valid() && claim.Version > 0 {
					receipt.source = ref
					in.inputMarks[claim] = append(in.inputMarks[claim], receipt)
				}
			}
			break
		}
	}
}

func (in *ReplayInput) attachPlacement(item *ReplayMemoryDetail, r ReplayReference, d ReplayJEVDecision, visible map[memory.Ref]bool) {
	if item.Source != "reference" || item.Status != "visible" || !visible[r.RecallRef] {
		return
	}
	// Older reader journals can prove that the exact pointer line was sent,
	// independently of the reader's positive verdict. An open verdict alone
	// cannot prove a source was returned or that any text fit the budget.
	if d.SegmentID != "" && (d.Decision == "keep" || d.Decision == "open") {
		item.InputSegmentID, item.InputForm = d.SegmentID, "summary"
		if d.Decision == "open" && in.openSources[item.Alias] && item.Kind == "source" {
			item.InputForm = "source"
		}
	}
	for _, receipt := range in.inputMarks[r.RecallRef] {
		if receipt.source.ID != "" && !visible[receipt.source] {
			continue
		}
		// A failed review still emits its original candidate summaries.
		// Bind only an authenticated summary span, never a verdict or a
		// second placeholder for the same known alias.
		if item.ReviewPath == "fallback" && item.Alias == "" && receipt.pointer != "" && slices.Contains(in.candidateAliases, receipt.pointer) {
			item.Alias = receipt.pointer
		}
		if item.InputForm == "" || receipt.form == "source" || item.InputForm == "summary" && receipt.form == "other" {
			item.InputSegmentID, item.InputForm = receipt.segment, receipt.form
		}
	}
}

// Legacy S* pointers render a nonempty original directly after the exact
// candidate line. M* originals have separate source aliases and need a
// formatter receipt to prove which claim's context they belong to.
func originalFollows(input string, end int, alias string) bool {
	if !strings.HasPrefix(alias, "S") || end < 0 || end >= len(input) {
		return false
	}
	rest, ok := strings.CutPrefix(input[end:], "\n["+alias+"] ")
	first, _, _ := strings.Cut(rest, "\n")
	return ok && strings.TrimSpace(first) != ""
}
