package projecthandover

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/soaringjerry/PCAS/internal/workspace"
)

// Fingerprint excludes event counters, access history and presentation state.
// Paid results decode Part.Content into maps. Normalize those and fresh items
// identically without changing the record sent to the model.
func Fingerprint(input Input) (string, error) {
	parts := make([]string, 0, len(input.Parts)+len(input.Deadlines))
	for _, part := range input.Parts {
		switch part.Evidence.Kind {
		case "memory", "documentVersion":
			part.Content = nil // ID and version identify each revision.
		case "run":
			// The live adoption is a struct, while a recovered one is a map.
			raw, err := json.Marshal(part.Content)
			if err != nil {
				return "", err
			}
			var run workspace.Run
			if err = json.Unmarshal(raw, &run); err != nil {
				return "", err
			}
			part.Content = []any{run.Output, run.Adopted, run.CreatedAt, run.FinishedAt}
		case "item":
			item, ok := part.Content.(workspace.Item)
			if !ok {
				raw, err := json.Marshal(part.Content)
				if err != nil {
					return "", err
				}
				if err = json.Unmarshal(raw, &item); err != nil {
					return "", err
				}
			}
			part.Content = workspace.ContentHash(item)
		}
		raw, err := json.Marshal(part)
		if err != nil {
			return "", err
		}
		parts = append(parts, string(raw))
	}
	for _, d := range input.Deadlines {
		raw, err := json.Marshal(d.Deadline)
		if err != nil {
			return "", err
		}
		parts = append(parts, string(raw))
	}
	sort.Strings(parts)
	data, err := json.Marshal([]any{workspace.ContentHash(input.Project), parts})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("v2:%x", sha256.Sum256(data)), nil
}

// A legacy row used the complete input with an empty hash. Reconstruct its
// original event count once so a counter-only change can upgrade it for free.
func unchanged(input Input, previous string, events int64) (string, bool, error) {
	hash, err := Fingerprint(input)
	if err != nil || len(previous) != 64 {
		return hash, hash == previous, err
	}
	input.Hash = ""
	input.Events = events
	data, err := json.Marshal(input)
	return hash, fmt.Sprintf("%x", sha256.Sum256(data)) == previous, err
}
