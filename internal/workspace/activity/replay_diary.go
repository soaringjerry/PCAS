package activity

import (
	"encoding/json"

	"github.com/soaringjerry/PCAS/internal/memory"
)

// ReplayDiary is an explicit owner read, never part of ObserveReplayBundle.
type ReplayDiary struct {
	Round int               `json:"round"`
	Items []ReplayDiaryItem `json:"items"`
}

type ReplayDiaryItem struct {
	Title   string `json:"title,omitempty"`
	Version int    `json:"version"`
	Text    string `json:"text"`
}

// ReplayDiaryRefs selects exactly one successful self_read_diary dispatch.
// No match by alias, query, tool transcript, nearest round or current search.
func ReplayDiaryRefs(round int, tracesJSON, refsJSON json.RawMessage) ([]memory.Ref, error) {
	var traces []replayToolTrace
	var reads [][]memory.Ref
	if round < 1 || json.Unmarshal(tracesJSON, &traces) != nil ||
		json.Unmarshal(refsJSON, &reads) != nil || len(reads) != len(traces) {
		return nil, memory.ErrNotFound
	}
	var refs []memory.Ref
	for i, tr := range traces {
		if reads[i] != nil && tr.Tool != "self_read_diary" {
			return nil, memory.ErrNotFound
		}
		if tr.Round != round || !tr.self() {
			continue
		}
		if refs != nil || tr.Tool != "self_read_diary" || tr.Error != "" || reads[i] == nil {
			return nil, memory.ErrNotFound
		}
		refs = reads[i]
		count := 0 // ToolTrace omits the zero count.
		if tr.Count != nil {
			count = *tr.Count
		}
		if len(refs) != count || count > 12 {
			return nil, memory.ErrNotFound
		}
	}
	if refs == nil {
		return nil, memory.ErrNotFound
	}
	seen := make(map[memory.ID]bool, len(refs))
	for _, ref := range refs {
		if !ref.ID.Valid() || ref.Version < 1 || ref.Kind != memory.ClaimKind || seen[ref.ID] {
			return nil, memory.ErrNotFound
		}
		seen[ref.ID] = true
	}
	return refs, nil
}
