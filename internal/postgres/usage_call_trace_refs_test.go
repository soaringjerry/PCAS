package postgres

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
)

func TestUsageCallTraceResolvesActiveReferencesAndEpisodeSourceVersions(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), t.Context()
	in := memory.IngestRequest{Connector: "manual", ExternalID: "meeting", ExternalVersion: "1", Title: "Draft", Text: "First draft"}
	first := mustIngest(t, s, scope, in)
	memberBody := strings.Repeat("会议", 70)
	in.ExternalVersion, in.Title, in.Text = "2", "Meeting notes", memberBody
	member := mustIngest(t, s, scope, in)
	if err := s.ProcessChunks(ctx, leaseStage(t, s, scope, member.Ref, "source.chunk")); err != nil {
		t.Fatal(err)
	}
	chunk := memory.Ref{Kind: memory.ChunkKind}
	if err := s.Pool.QueryRow(ctx, `SELECT id::text,version FROM chunks
		WHERE owner_id=$1 AND source_id=$2 AND source_version=$3 AND ordinal=0`,
		scope.OwnerID, member.ID, member.Version).Scan(&chunk.ID, &chunk.Version); err != nil {
		t.Fatal(err)
	}

	// Prefer the latest titled member even when a newer member has no title.
	in.ExternalVersion, in.Title, in.Text = "3", "", "Latest body"
	latest := mustIngest(t, s, scope, in)
	revision := func(kind memory.Kind) memory.Revision {
		return memory.Revision{Ref: memory.Ref{ID: memory.NewID(), Kind: kind, Version: 1}}
	}
	entity := memory.Entity{Revision: revision(memory.EntityKind), Name: "River Walk", Type: "project"}
	claim := memory.Claim{Revision: revision(memory.ClaimKind), SubjectID: entity.ID, Predicate: "status",
		Value: kernel.JSON("approved"), Nature: "fact", Acquisition: "direct", Confirmation: "confirmed"}
	titled := memory.Episode{Revision: revision(memory.EpisodeKind), Title: "Planning", Members: []memory.Ref{member.Ref}}
	legacy := memory.Episode{Revision: revision(memory.EpisodeKind), Title: "Legacy", Members: []memory.Ref{first.Ref, member.Ref, latest.Ref}}
	graph := memory.CommitRequest{RequestID: memory.NewID(), Entities: []memory.Entity{entity},
		Claims: []memory.Claim{claim}, Episodes: []memory.Episode{titled, legacy}}
	for _, target := range []memory.Ref{claim.Ref, titled.Ref, legacy.Ref} {
		graph.Evidence = append(graph.Evidence, memory.Evidence{Source: member.Ref, Target: target, Acquisition: "direct", Stance: "supports"})
	}
	if _, err := s.Commit(ctx, scope, graph); err != nil {
		t.Fatal(err)
	}
	// Current writes require titles. Reproduce an untitled legacy row.
	if _, err := s.Pool.Exec(ctx, `UPDATE episodes SET title='' WHERE owner_id=$1 AND id=$2 AND version=$3`,
		scope.OwnerID, legacy.ID, legacy.Version); err != nil {
		t.Fatal(err)
	}
	summary, err := s.Summarize(ctx, scope, memory.SummaryRequest{ID: latest.ID})
	if err != nil || summary.Text == "" {
		t.Fatalf("summary %q, error %v", summary.Text, err)
	}
	titleOnly, err := s.Ingest(ctx, scope, memory.IngestRequest{
		Connector: "manual", ExternalID: "attachment", ExternalVersion: "1", Title: "Agenda", MediaType: "application/pdf",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		ref     memory.Ref
		text    string
		source  memory.Ref
		deleted bool
	}{
		{ref: chunk, text: memberBody, source: member.Ref},
		{ref: titled.Ref, text: titled.Title, source: member.Ref},
		{ref: legacy.Ref, text: "Meeting notes", source: member.Ref},
		{ref: summary.Ref, text: summary.Text},
		{ref: entity.Ref, text: entity.Name},
		{ref: claim.Ref, text: "approved"},
		{ref: first.Ref, text: "Latest body"},
		{ref: titleOnly.Ref, text: "Agenda"},
		{ref: revision(memory.EpisodeKind).Ref, deleted: true},
	}
	usage := modelcall.Usage{ID: memory.NewID(), OwnerID: scope.OwnerID, Purpose: "embedding", Model: "test"}
	for _, row := range want {
		usage.MemoryRefs = append(usage.MemoryRefs, row.ref)
	}
	if err := s.RecordUsage(ctx, usage); err != nil {
		t.Fatal(err)
	}

	type call struct {
		Refs []struct {
			memory.Ref
			Text          string    `json:"text"`
			Deleted       *bool     `json:"deleted"`
			SourceID      memory.ID `json:"sourceId"`
			SourceVersion int       `json:"sourceVersion"`
		} `json:"refs"`
	}
	var trace struct{ Call call }
	raw, err := s.UsageCallTrace(ctx, scope, string(usage.ID))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &trace); err != nil {
		t.Fatal(err)
	}
	var detail call
	raw, err = s.UsageCallByID(ctx, scope, string(usage.ID))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &detail); err != nil {
		t.Fatal(err)
	}

	check := func(name string, got call, limit int) {
		t.Helper()
		if len(got.Refs) != len(want) {
			t.Fatalf("%s returned %d references, want %d", name, len(got.Refs), len(want))
		}
		for i, ref := range got.Refs {
			row := want[i]
			text := []rune(row.text)
			preview := string(text[:min(len(text), limit)])
			if ref.Ref != row.ref || ref.Deleted == nil || *ref.Deleted != row.deleted || ref.Text != preview {
				t.Errorf("%s reference %d: got %+v, want %+v with text %q and deleted=%t", name, i, ref, row.ref, preview, row.deleted)
			}
			if ref.SourceID != row.source.ID || ref.SourceVersion != row.source.Version {
				t.Errorf("%s reference %d links to %s v%d, want %s v%d", name, i, ref.SourceID, ref.SourceVersion, row.source.ID, row.source.Version)
			}
		}
	}
	check("trace", trace.Call, 120)
	check("usage", detail, 80)
}
