package postgres

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/itemstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/statestore"
	"github.com/soaringjerry/PCAS/internal/postgres/workspacestore"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/dream"
	"github.com/soaringjerry/PCAS/internal/workspace/roles"
	sm "github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

type dreamSignalCaptureGen struct {
	calls int
	last  dream.Input
}

func (g *dreamSignalCaptureGen) GenerateForJob(_ context.Context, _ worker.Job, _ string, _ prompts.Definition, _ string, in json.RawMessage, _ []memory.Ref) (json.RawMessage, string, error) {
	g.calls++
	_ = json.Unmarshal(in, &g.last)
	return in, `{"ownerLedger":{"dailySummary":"","contradictions":[]},"selfLedger":{"diaryEntries":[{"kind":"independent_view","text":"半夜连赞两条并发吐槽，嘴上倒是一句没提。","draftExcerpt":"","ownerRevision":"","lesson":"","mentionedEntities":["Alex"]}],"stateCard":{"mood":"带着一点看好戏的清醒","concerns":[],"activeOpinions":[{"topic":"并发复杂度","stance":"宁可慢半拍也别堆锁"}],"recentSpark":"看穿嘴硬","bucketSummary":"夜里翻到他悄悄赞了几条吐槽。"}}}` + "\n", nil
}

func TestDreamReviewSeesXAndGmailSignalsAndAllowsRetryAfterSkipped(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), t.Context()
	if _, err := s.UpsertSelfSettings(ctx, scope, sm.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	alex := b3Entity(t, s, scope, "person", "Alex")

	// First manual run on a completely quiet day finishes as skipped.
	if n, err := s.EnqueueManualDreamReview(ctx, scope); err != nil || n != 1 {
		t.Fatalf("first enqueue: n=%d err=%v", n, err)
	}
	gen := &dreamSignalCaptureGen{}
	if err := (dream.Service{Store: s, Generator: gen}).Process(ctx, leaseQueuedReview(t, s, scope, dream.Stage)); err != nil {
		t.Fatal(err)
	}
	st, err := s.ListDreamStatus(ctx, scope)
	if err != nil || st.Status != "skipped" || gen.calls != 0 {
		t.Fatalf("expected skipped quiet review, got %+v calls=%d err=%v", st, gen.calls, err)
	}

	// Sync new X like + Gmail message with zero chat turns, then manual re-run on the same day.
	_ = b1Source(t, s, scope, "X Like", "Concurrency locks are overrated https://x.com/i/status/42", "x")
	_ = b1Source(t, s, scope, "Project Schedule Update", "Alex moved the milestone review to Friday.", "gmail")

	if n, err := s.EnqueueManualDreamReview(ctx, scope); err != nil || n != 1 {
		t.Fatalf("expected manual retry after skipped to enqueue 1 job, got n=%d err=%v", n, err)
	}
	if err := (dream.Service{Store: s, Generator: gen}).Process(ctx, leaseQueuedReview(t, s, scope, dream.Stage)); err != nil {
		t.Fatal(err)
	}
	if gen.calls != 1 || len(gen.last.XSignals) != 1 || len(gen.last.MailHighlights) != 1 {
		t.Fatalf("expected X and Gmail signals in dream input, got calls=%d x=%d mail=%d", gen.calls, len(gen.last.XSignals), len(gen.last.MailHighlights))
	}
	notes, err := s.SearchSelfMemories(ctx, scope, sm.Query{Kind: sm.IndependentView, EntityID: alex})
	if err != nil || len(notes) != 1 || len(notes[0].Entities) != 1 || notes[0].Entities[0].Name != "Alex" {
		t.Fatalf("expected 1-hop entity-linked independent_view note, got %+v err=%v", notes, err)
	}
}

func TestSelfMemoryAutoLinksGraphEntitiesAndStaysInDynamicTailOnly(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), t.Context()
	if _, err := s.UpsertSelfSettings(ctx, scope, sm.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	person := b3Entity(t, s, scope, "person", "Jordan")

	// Manual / hook creation without explicit EntityIDs auto-matches active shared entity names.
	note, err := s.CreateSelfMemory(ctx, scope, sm.SelfMemory{
		Kind: sm.SharedExperience,
		Text: "上次陪 Jordan 一起把部署脚本砍掉了一半冗余步骤。",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(note.EntityIDs) != 1 || note.EntityIDs[0] != person || len(note.Entities) != 1 || note.Entities[0].Name != "Jordan" {
		t.Fatalf("expected auto-linked Jordan entity on self memory, got %+v", note)
	}

	// Verify 1-hop recall enters FormatContextAnchorDynamic ONLY and never touches FormatContextAnchorStatic.
	if err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		baseAccess := statestore.EvidenceAccess{Scope: scope}
		anchorIdle, err := baseAccess.ReadContextAnchorTx(ctx, tx, "secretary", "")
		if err != nil {
			return err
		}
		focusAccess := statestore.EvidenceAccess{Scope: scope, FocusQuery: "今天 Jordan 那边进展怎么样？"}
		anchorFocus, err := focusAccess.ReadContextAnchorTx(ctx, tx, "secretary", "")
		if err != nil {
			return err
		}
		staticIdle := roles.FormatContextAnchorStatic(anchorIdle)
		staticFocus := roles.FormatContextAnchorStatic(anchorFocus)
		if staticIdle != staticFocus {
			t.Fatalf("1-hop self memory recall mutated static prefix cache:\nidle=%q\nfocus=%q", staticIdle, staticFocus)
		}
		dynamicFocus := roles.FormatContextAnchorDynamic(anchorFocus)
		if !strings.Contains(dynamicFocus, "Jordan") || !strings.Contains(dynamicFocus, "部署脚本") {
			t.Fatalf("expected 1-hop self memory note in dynamic tail, got %q", dynamicFocus)
		}
		if len(anchorFocus.Refs) != len(anchorIdle.Refs) {
			t.Fatalf("self memory must never enter owner evidence refs: %+v", anchorFocus.Refs)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Verify 0-LLM real-time feedback_taste hook when user revises an AI document.
	docID := string(memory.NewID())
	proj := workspace.NewItem("project", "周会项目")
	if err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := s.EnsureOwner(ctx, tx, scope); err != nil {
			return err
		}
		if err := itemstore.SaveItem(ctx, tx, scope, proj); err != nil {
			return err
		}
		aiDoc := workspace.Doc{ID: docID, ThingID: proj.ID, Version: 1, Title: "周会提纲", Body: "各位好，以下是非常冗长的背景铺垫与客套开场白。", By: "secretary", CreatedAt: kernel.Stamp()}
		if err := workspacestore.SaveDoc(ctx, tx, scope, aiDoc); err != nil {
			return err
		}
		userDoc := workspace.Doc{ID: docID, ThingID: proj.ID, Version: 2, Title: "周会提纲", Body: "直接看三件事：排期、风险、负责人。", By: "user", CreatedAt: kernel.Stamp()}
		return workspacestore.SaveDoc(ctx, tx, scope, userDoc)
	}); err != nil {
		t.Fatal(err)
	}
	tastes, err := s.SearchSelfMemories(ctx, scope, sm.Query{Kind: sm.FeedbackTaste})
	if err != nil || len(tastes) != 1 || !strings.Contains(tastes[0].OwnerRevision, "直接看三件事") {
		t.Fatalf("expected real-time feedback_taste note from document revision, got %+v err=%v", tastes, err)
	}
}
