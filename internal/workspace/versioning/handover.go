package versioning

import (
	"encoding/json"
	"reflect"
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/projecthandover"
)

// Keep the text and citations of each project sentence together. A section
// cannot silently lose a sentence when both writers fill the remaining slots.
func MergeProjectHandover(base, current, incoming workspace.ProjectHandover) (workspace.ProjectHandover, workspace.ProjectHandover, bool) {
	a, b := current, current
	conflict := false
	merge := func(x, y, z []workspace.ProjectSentence) ([]workspace.ProjectSentence, []workspace.ProjectSentence) {
		pack := func(lines []workspace.ProjectSentence) []string {
			var out []string
			for _, s := range lines {
				out = append(out, encoded(s))
			}
			return out
		}
		unpack := func(s string) []workspace.ProjectSentence {
			out := []workspace.ProjectSentence{}
			if s != "" {
				for part := range strings.SplitSeq(s, "\x00") {
					var sentence workspace.ProjectSentence
					// Every token is the intact encoding of a typed sentence.
					_ = json.Unmarshal([]byte(part), &sentence)
					out = append(out, sentence)
				}
			}
			return out
		}
		first := mergeParts(pack(x), pack(y), pack(z), "\x00", "sentence")
		left := unpack(first.MergedText)
		right := left
		if first.HasConflicts {
			conflict = true
			right = unpack(mergeParts(pack(x), pack(z), pack(y), "\x00", "sentence").MergedText)
		}
		if len(left) > projecthandover.SectionSentences || len(right) > projecthandover.SectionSentences {
			conflict = true
			return y, z
		}
		return left, right
	}
	a.Conclusion, b.Conclusion = merge(base.Conclusion, current.Conclusion, incoming.Conclusion)
	a.Blockers, b.Blockers = merge(base.Blockers, current.Blockers, incoming.Blockers)
	a.NextSteps, b.NextSteps = merge(base.NextSteps, current.NextSteps, incoming.NextSteps)
	return a, b, conflict
}

func ProjectCandidate(meta VersionMeta, h workspace.ProjectHandover) ConflictCandidate {
	raw, _ := json.Marshal(map[string]any{"body": h})
	return ConflictCandidate{VersionMeta: meta, Text: RenderSnapshot(ProjectHandover, raw), Project: &h}
}

func resolveProject(raw json.RawMessage, c ConflictRecord, choice, text string) (json.RawMessage, error) {
	var current workspace.ProjectHandover
	if json.Unmarshal(raw, &current) != nil || !reflect.DeepEqual(&current, c.CurrentCandidate.Project) {
		return nil, memory.ErrConflict
	}
	incoming := c.IncomingCandidate.Project
	if incoming == nil || incoming.ProjectID != current.ProjectID {
		return nil, memory.ErrInvalid
	}
	if choice == "incoming" {
		return json.Marshal(incoming)
	}
	// Owner-written lines have no automatic evidence. Keep the original
	// evidence for every unchanged line the owner selects.
	byText := map[string]workspace.ProjectSentence{}
	for _, h := range []*workspace.ProjectHandover{incoming, &current} {
		for _, part := range [][]workspace.ProjectSentence{h.Conclusion, h.Blockers, h.NextSteps} {
			for _, sentence := range part {
				byText[sentence.Text] = sentence
			}
		}
	}
	out := projecthandover.Empty(current.ProjectID)
	var section *[]workspace.ProjectSentence
	for line := range strings.SplitSeq(text, "\n") {
		switch strings.TrimSpace(line) {
		case "## 结论":
			section = &out.Conclusion
		case "## 阻碍":
			section = &out.Blockers
		case "## 下一步":
			section = &out.NextSteps
		case "":
		default:
			if section == nil || len(*section) >= projecthandover.SectionSentences {
				return nil, memory.ErrInvalid
			}
			s, ok := byText[line]
			if !ok {
				s = workspace.ProjectSentence{Text: line, Evidence: []workspace.ProjectEvidence{}}
			}
			*section = append(*section, s)
		}
	}
	if len(out.Conclusion)+len(out.Blockers)+len(out.NextSteps) == 0 {
		return nil, memory.ErrInvalid
	}
	return json.Marshal(out)
}
