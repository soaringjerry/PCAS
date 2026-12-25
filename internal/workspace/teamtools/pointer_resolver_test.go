package teamtools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

type pointerStubStore struct {
	Store
	memories map[int64]workspace.Memory
	sources  map[int64]SourceDetail
}

func (p *pointerStubStore) ResolveMemoryByShortID(_ context.Context, _ memory.Scope, _ workspace.Agent, _ *string, shortID int64) (workspace.Memory, error) {
	if m, ok := p.memories[shortID]; ok {
		return m, nil
	}
	return workspace.Memory{}, memory.ErrNotFound
}

func (p *pointerStubStore) ResolveSourceByShortID(_ context.Context, _ memory.Scope, _ workspace.Agent, _ *string, shortID int64) (SourceDetail, []SourceDetail, error) {
	if s, ok := p.sources[shortID]; ok {
		return s, nil, nil
	}
	return SourceDetail{}, nil, memory.ErrNotFound
}

func (p *pointerStubStore) ClaimEvidenceSources(_ context.Context, _ memory.Scope, _ workspace.Agent, _ *string, claimID string, _ int) ([]SourceDetail, error) {
	for _, s := range p.sources {
		if claimID != "" {
			return []SourceDetail{s}, nil
		}
	}
	return nil, nil
}

func TestArchivistReadEvidenceResolvesCrossTurnPermanentPointers(t *testing.T) {
	now := time.Now().UTC()
	srcID := string(memory.NewID())
	claimID := string(memory.NewID())
	store := &pointerStubStore{
		memories: map[int64]workspace.Memory{
			1024: {ID: claimID, Version: 1, ShortID: 1024, ShortCode: "M1024", Text: "永久指针记忆内容"},
		},
		sources: map[int64]SourceDetail{
			4821: {ID: srcID, Version: 1, ShortID: 4821, Connector: "gmail", Title: "收据原文", Body: "实付金额 256 元", RecordedAt: now},
		},
	}
	deps := []memory.Ref{}
	sess := NewSession(SessionConfig{
		Deps:         Dependencies{Store: store},
		Scope:        memory.Scope{OwnerID: memory.NewID(), PrincipalID: "secretary"},
		Agent:        workspace.Agent{ID: "secretary"},
		Sent:         map[string]workspace.Memory{},
		Sources:      map[string]workspace.DeskSourceItem{},
		Dependencies: &deps,
	})

	outS, trS := sess.Execute(t.Context(), ai.ToolCall{
		Name:      "archivist_read_evidence",
		Arguments: json.RawMessage(`{"ref":"S4821"}`),
	})
	if trS.Error != "" || !strings.Contains(outS, `"ref":"S4821"`) || !strings.Contains(outS, "实付金额 256 元") {
		t.Fatalf("unexpected S4821 result: trace=%+v out=%s", trS, outS)
	}
	if _, ok := sess.cfg.Sources["S4821"]; !ok {
		t.Fatalf("expected S4821 registered in session Sources: %+v", sess.cfg.Sources)
	}

	outM, trM := sess.Execute(t.Context(), ai.ToolCall{
		Name:      "archivist_read_evidence",
		Arguments: json.RawMessage(`{"ref":"M1024"}`),
	})
	if trM.Error != "" || !strings.Contains(outM, `"memoryRef":"M1024"`) || !strings.Contains(outM, `"ref":"S4821"`) {
		t.Fatalf("unexpected M1024 result: trace=%+v out=%s", trM, outM)
	}
	if _, ok := sess.cfg.Sent["M1024"]; !ok {
		t.Fatalf("expected M1024 registered in session Sent: %+v", sess.cfg.Sent)
	}
}
