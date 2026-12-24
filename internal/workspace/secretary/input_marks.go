package secretary

import (
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
)

type inputWrite struct {
	ref, anchorFor memory.Ref
	form, text     string
}

type inputWrites []inputWrite

// Capture at the formatter, not from a search through the model's output
// or the dependency list, which can also include permission-only records.
func (w *inputWrites) add(ref memory.Ref, form, line string) {
	if w != nil {
		*w = append(*w, inputWrite{ref: ref, form: form, text: line})
	}
}

// Masking changes offsets. Verify a complete, unique line in the exact text
// that will be submitted, after masking and budget limits were applied.
func (w inputWrites) bind(input string, refs []memory.Ref) []memory.InputMark {
	slots := make(map[memory.Ref]int, len(refs))
	for i, ref := range refs {
		if ref.ID.Valid() && ref.Version > 0 {
			slots[ref] = i + 1
		}
	}
	var marks []memory.InputMark
	for _, row := range w {
		if slots[row.ref] == 0 {
			continue
		}
		text := strings.TrimSuffix(HideIdentifiers(row.text), "\n")
		at := strings.Index(input, text)
		if text == "" || at < 0 || at != strings.LastIndex(input, text) {
			continue
		}
		mark := memory.InputMark{Slot: slots[row.ref], AnchorFor: slots[row.anchorFor], Form: row.form, Start: at, End: at + len(text), Digest: memory.InputDigest(text)}
		if mark.Matches(input) {
			marks = append(marks, mark)
		}
	}
	return marks
}
