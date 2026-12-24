package secretary

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestInputMarksFollowActualRenderingNotReviewOrPermissionAlone(t *testing.T) {
	for _, direct := range []bool{true, false} {
		u := reviewFixture()
		rule := recalled(string(memory.NewID()), "长期要求 "+string(memory.NewID()))
		u.memories[0].ID = string(memory.NewID())
		u.excerpts[0].ID, u.excerpts[1].ID = memory.NewID(), memory.NewID()
		if direct {
			u.excerpts = u.excerpts[:1]
		}
		permission := memory.Ref{ID: memory.NewID(), Kind: memory.ClaimKind, Version: 1}
		stable, dynamic := claim("M1", rule).Ref, claim("M2", u.memories[0]).Ref
		u.use = contextbuilder.UseContext{Ready: true, Rules: []workspace.Memory{rule}, Supplemental: u.memories, Dependencies: []memory.Ref{permission, stable, dynamic}}
		f := &fakeAsk{answer: `{"keep":["M2","S2"],"open":["S2"],"reason":"核对"}`}
		a := asker(f)
		input, c, _ := u.compose(t, workspace.DeskTurnRequest{Text: "核对"}, a.judgeEvidence)
		paths := map[memory.Ref]string{}
		for i, ref := range c.Dependencies {
			paths[ref] = c.Use.ReviewPaths[i]
		}
		if paths[stable] != "stable" || direct && (paths[dynamic] != "direct" || paths[u.excerpts[0].Ref] != "direct") ||
			!direct && (paths[dynamic] != "" || paths[u.excerpts[1].Ref] != "") {
			t.Fatal("incorrect review route", paths)
		}
		forms := map[memory.Ref][]string{}
		for _, mark := range c.Use.InputMarks {
			if !mark.Matches(input) || mark.Slot < 1 || mark.Slot > len(c.Dependencies) {
				t.Fatal(mark, c.Dependencies)
			}
			ref := c.Dependencies[mark.Slot-1]
			if (ref == stable) != (mark.Start < c.CachePrefixBytes) {
				t.Fatal("unexpected prefix assignment", ref, mark)
			}
			forms[ref] = append(forms[ref], mark.Form)
		}
		if len(forms[permission]) > 0 || strings.Join(forms[stable], ",") != "other" {
			t.Fatal("incorrect persistent or permission-only placement", forms)
		}
		if direct {
			if len(f.calls) != 0 || strings.Join(forms[dynamic], ",") != "other" || strings.Join(forms[u.excerpts[0].Ref], ",") != "source" {
				t.Fatal(forms, f.calls)
			}
		} else if len(f.calls) != 1 || strings.Join(forms[dynamic], ",") != "summary" || len(forms[u.excerpts[0].Ref]) > 0 ||
			strings.Join(forms[u.excerpts[1].Ref], ",") != "summary,source" {
			t.Fatal(forms, f.calls)
		}
		raw, err := json.Marshal(c.Use.InputMarks)
		if err != nil || strings.Contains(string(raw), string(stable.ID)) || strings.Contains(string(raw), rule.Text) {
			t.Fatal("a placement retained an identity or body")
		}
	}
}

func TestOnlyWrittenEvidenceAnchorLinksToTheClaim(t *testing.T) {
	claimRef := memory.Ref{ID: memory.NewID(), Kind: memory.ClaimKind, Version: 2}
	source := memory.Ref{ID: memory.NewID(), Kind: memory.SourceKind, Version: 1}
	neighbor := memory.Ref{ID: memory.NewID(), Kind: memory.SourceKind, Version: 2}
	proof := memory.Ref{ID: memory.NewID(), Kind: memory.SourceKind, Version: 1}
	group := contextbuilder.EvidenceGroup{Label: "M1", Window: memory.ConversationResult{ProofRefs: []memory.Ref{proof}, Messages: []memory.ConversationMessage{
		{Ref: source, Text: "核实内容", Anchor: true}, {Ref: neighbor, Text: "邻接内容"},
	}}}
	var written inputWrites
	text, _ := renderEvidence([]contextbuilder.EvidenceGroup{group}, nil, time.UTC, map[string]workspace.DeskSourceItem{}, &written, map[string]workspace.Memory{"M1": recalled(string(claimRef.ID), "核实")})
	refs := []memory.Ref{claimRef, source, neighbor, proof}
	if marks := written.bind(text, refs); len(marks) != 2 || marks[0].Slot != 2 || marks[0].AnchorFor != 1 || marks[1].Slot != 3 || marks[1].AnchorFor != 0 {
		t.Fatal(marks)
	}
	if marks := written.bind(text+text, refs); len(marks) > 0 {
		t.Fatal("duplicated prompt lines cannot prove a unique placement", marks)
	}
}
