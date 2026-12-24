package postgres

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/postgres/callstore"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/activity"
)

func TestObserveReadsOnlyExactCurrentRecordsAndAuthorizedEvidence(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), t.Context()
	now := time.Now()
	original := b3Source(t, s, scope, "Meeting minutes for the review", now)
	private := b3Source(t, s, scope, "Private remarks", now)
	workspaceCommand(t, s, scope, workspace.Command{Type: "setMemoryPrivacyDrawer", ID: string(private.ID), Drawer: "private"})
	text := strings.Repeat("合成评审安排 ", 80) + "End of document"
	claim := b3Claim(t, s, scope, b3ClaimSpec{Subject: b3Entity(t, s, scope, "project", "Review"), Text: text, Source: original, Agents: []string{}})
	workspaceCommand(t, s, scope, workspace.Command{Type: "setMemoryPrivacyDrawer", ID: string(claim.ID), Drawer: "public"})
	save := func() string {
		usage := modelcall.Usage{ID: memory.NewID(), OwnerID: scope.OwnerID, Purpose: "reader", Model: "sample", MemoryRefs: []memory.Ref{claim, private}}
		if err := s.RecordUsage(ctx, usage); err != nil {
			t.Fatal(err)
		}
		return string(usage.ID)
	}
	id := save()
	b, err := s.UsageCallReplay(ctx, scope, id)
	if err != nil || len(b.WithGraphKeys().MemoryDetails) != 1 {
		t.Fatal(err, b.WithGraphKeys().MemoryDetails)
	}
	for _, bundle := range []activity.ObserveReplayBundle{b, b.WithGraphKeys()} {
		raw, err := json.Marshal(bundle)
		if err != nil || strings.Contains(string(raw), "Private remarks") || strings.Contains(string(raw), string(private.ID)) ||
			strings.Contains(string(raw), "End of document") || strings.Contains(string(raw), "detailKey") != (len(bundle.MemoryDetails) > 0) {
			t.Fatal("record data leaked into replay", err)
		}
	}
	req := activity.ReplayRecordRequest{DetailKey: b.WithGraphKeys().MemoryDetails[0].DetailKey}
	out, err := s.UsageReplayMemory(ctx, scope, id, req)
	if err != nil || !req.Valid() || out.Text != text || out.Version != 1 || out.Kind != "claim" || len(out.Sources) != 1 ||
		out.Sources[0].Excerpt != "Meeting minutes for the review" || out.Sources[0].Stance != "supports" {
		t.Fatal(err, out)
	}
	if _, err := s.UsageReplayMemory(ctx, scope, save(), req); !errors.Is(err, memory.ErrNotFound) {
		t.Fatal("record key transferred across invocations", err)
	}
	guest := scope
	guest.IsOwner = false
	if _, err := s.UsageReplayMemory(ctx, guest, id, req); !errors.Is(err, memory.ErrForbidden) {
		t.Fatal(err)
	}
	list, err := s.UsageReplayGuard(ctx, scope, id, "private")
	if err != nil || list.CurrentCount != 1 || list.RecordedCount != 0 || len(list.Items) != 1 || list.Items[0].Source != "current" {
		t.Fatal(list, err)
	}
	guardReq := activity.ReplayRecordRequest{DetailKey: list.Items[0].DetailKey}
	if _, err := s.UsageReplayMemory(ctx, scope, id, guardReq); !errors.Is(err, memory.ErrForbidden) {
		t.Fatal("implicit protected read", err)
	}
	guardReq.Reveal = true
	if rec, err := s.UsageReplayMemory(ctx, scope, id, guardReq); err != nil || rec.Text != "Private remarks" || rec.Drawer != "private" {
		t.Fatal(rec, err)
	}
	workspaceCommand(t, s, scope, workspace.Command{Type: "setMemoryPrivacyDrawer", ID: string(original.ID), Drawer: "private"})
	if rec, err := s.UsageReplayMemory(ctx, scope, id, req); err != nil || len(rec.Sources) != 0 {
		t.Fatal("claim disclosed a protected source", rec, err)
	}
	workspaceCommand(t, s, scope, workspace.Command{Type: "setMemoryPrivacyDrawer", ID: string(original.ID), Drawer: "vault"})
	req.Reveal = true
	if _, err := s.UsageReplayMemory(ctx, scope, id, req); !errors.Is(err, memory.ErrNotFound) {
		t.Fatal("old selector survived vault inheritance", err)
	}
}

func TestObserveVaultFilterReceiptNeverReachesTheModelOrPortableReplay(t *testing.T) {
	s, scope := testStore(t), owner()
	ctx := modelcall.WithPrivacyTracking(t.Context())
	original := b3Source(t, s, scope, "Synthetic withheld original", time.Now())
	unrelated := b3Source(t, s, scope, "Synthetic unrelated original", time.Now())
	for _, r := range []memory.Ref{original, unrelated} {
		workspaceCommand(t, s, scope, workspace.Command{Type: "setMemoryPrivacyDrawer", ID: string(r.ID), Drawer: "vault"})
	}
	secretaryModel(t, s, func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil || strings.Contains(string(raw), string(original.ID)) || strings.Contains(string(raw), "withheld") {
			t.Error("filtered reference sent to model", err)
		}
		secretaryModelReply(w, "Synthetic response")
	})
	request := admittedInteractiveRequest(t, s, scope, "model")
	if err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		refs := []memory.Ref{original, original}
		blocked, err := memoryread.VaultRefsTx(ctx, tx, nil, scope.OwnerID, "cloud", refs)
		if err == nil && len(memoryread.FilterVaultRefs(ctx, refs, blocked)) != 0 {
			t.Error("expected filtered source")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	paid, err := s.Gateway().Call(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	id := string(request.Policy.(callstore.InteractiveCallPolicy).Usage.ID)
	list, err := s.UsageReplayGuard(ctx, scope, id, "vault")
	if err != nil || list.RecordedCount != 2 || list.CurrentCount != 0 || len(list.Items) != 1 || list.Items[0].Source != "recorded" {
		t.Fatal(list, err)
	}
	b, err := s.UsageCallReplay(ctx, scope, id)
	if err != nil {
		t.Fatal(err)
	}
	var metadata string
	if err := s.Pool.QueryRow(ctx, `SELECT request_meta::text FROM model_call_payloads WHERE owner_id=$1 AND call_id=$2`, scope.OwnerID, paid.InvocationID).Scan(&metadata); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal([]any{b, b.WithGraphKeys(), list, metadata})
	if err != nil || strings.Contains(string(raw), "Synthetic withheld") || strings.Contains(string(raw), string(original.ID)) ||
		strings.Contains(string(raw), string(unrelated.ID)) || strings.Count(string(raw), list.Items[0].DetailKey) != 1 {
		t.Fatal("protected record data disclosed before owner confirmation", err)
	}
	req := activity.ReplayRecordRequest{DetailKey: list.Items[0].DetailKey, Reveal: true}
	rec, err := s.UsageReplayMemory(ctx, scope, id, req)
	if err != nil || rec.Text != "Synthetic withheld original" || rec.Drawer != "vault" || rec.Title != "秘书原话" {
		t.Fatal(rec, err)
	}
	// A legacy count without the exact internal evidence cannot select a
	// record, even if there are only a few possible vault candidates.
	b3Exec(t, s, `UPDATE model_calls SET result_receipt=result_receipt-'privacy' WHERE owner_id=$1 AND id=$2`, scope.OwnerID, paid.InvocationID)
	list, err = s.UsageReplayGuard(ctx, scope, id, "vault")
	if err != nil || list.RecordedCount != 2 || len(list.Items) != 0 {
		t.Fatal(list, err)
	}
	if _, err := s.UsageReplayMemory(ctx, scope, id, req); !errors.Is(err, memory.ErrNotFound) {
		t.Fatal("stale selector read an unverified document", err)
	}
}
