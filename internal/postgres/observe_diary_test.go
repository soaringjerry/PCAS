package postgres

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/callstore"
	"github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
	"github.com/soaringjerry/PCAS/internal/workspace/teamtools"
)

func TestObserveDiaryRequiresExactLiveSelfRead(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), t.Context()
	day := selfmemory.SelfMemory{
		Kind: selfmemory.DreamJournal, SourceTitle: "Synthetic diary",
		Text:   strings.Repeat("Synthetic passage ", 35) + "end of unabridged diary",
		Lesson: "Excluded lesson",
	}
	entry, err := s.CreateSelfMemory(ctx, scope, day)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CreateSelfMemory(ctx, scope, selfmemory.SelfMemory{Kind: selfmemory.CuriosityNote, Text: "Unrelated note"}); err != nil {
		t.Fatal(err)
	}
	var counter atomic.Int32
	secretaryModel(t, s, func(w http.ResponseWriter, r *http.Request) {
		if counter.Add(1) == 1 {
			fmt.Fprint(w, `{"choices":[{"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"a","type":"function","function":{"name":"self_read_diary","arguments":"{\"kind\":\"dream_journal\"}"}}]}}],"usage":{"prompt_tokens":20,"completion_tokens":5}}`)
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil || !strings.Contains(string(raw), "SELF1") || strings.Contains(string(raw), string(entry.ID)) ||
			strings.Contains(string(raw), "diaryRefs") || strings.Contains(string(raw), "end of unabridged diary") {
			t.Error("unexpected model tool output", err)
		}
		secretaryModelReply(w, "Fictitious reply.")
	})
	request := admittedInteractiveRequest(t, s, scope, "model")
	session := teamtools.NewSession(teamtools.SessionConfig{Scope: scope, Deps: teamtools.Dependencies{Store: teamToolsStore{store: s}}})
	request.Tools = []ai.ToolDef{{Name: "self_read_diary"}}
	request.Execute = session.Execute
	request.OnProgress = func(p ai.ToolProgress) {
		for _, tr := range p.Calls {
			if tr.DiaryRefs != nil || tr.MemoryRefs != nil {
				t.Error("private receipt reached progress")
			}
		}
	}
	paid, err := s.Gateway().Call(ctx, request)
	if err != nil || counter.Load() != 2 {
		t.Fatal(err, counter.Load())
	}
	usage := string(request.Policy.(callstore.InteractiveCallPolicy).Usage.ID)
	read := func() {
		t.Helper()
		got, err := s.UsageReplayDiary(ctx, scope, usage, 1)
		if err != nil || got.Round != 1 || len(got.Items) != 1 || got.Items[0].Title != entry.SourceTitle ||
			got.Items[0].Text != entry.Text || got.Items[0].Version != entry.Version {
			t.Fatal("expected the one recorded version only", err)
		}
	}
	read()
	// A later entry of the same kind must not change the answer.
	if _, err := s.CreateSelfMemory(ctx, scope, selfmemory.SelfMemory{Kind: day.Kind, Text: "Later note"}); err != nil {
		t.Fatal(err)
	}
	read()
	replay, err := s.UsageCallReplay(ctx, scope, usage)
	if err != nil || len(replay.SelfNotes) != 1 || replay.SelfNotes[0].Round != 1 || len(replay.WithGraphKeys().MemoryDetails) != 0 {
		t.Fatal("diary must remain a private terminal note", err)
	}
	trace, err := s.UsageCallTrace(ctx, scope, usage)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []any{replay, replay.WithGraphKeys(), trace, paid.ToolTraces} {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{string(entry.ID), "diaryRefs", entry.SourceTitle, "Synthetic passage", day.Lesson, "Unrelated note"} {
			if strings.Contains(string(raw), forbidden) {
				t.Fatalf("diary detail in %T", v)
			}
		}
	}

	deny := func(caller memory.Scope, round int, want error) {
		t.Helper()
		got, err := s.UsageReplayDiary(ctx, caller, usage, round)
		if !errors.Is(err, want) || len(got.Items) != 0 {
			t.Fatalf("expected no diary text and %v, got %v", want, err)
		}
	}
	guest, foreign := scope, scope
	guest.IsOwner, foreign.OwnerID = false, memory.NewID()
	deny(guest, 1, memory.ErrForbidden)
	deny(foreign, 1, memory.ErrNotFound)
	deny(scope, 2, memory.ErrNotFound)
	deny(scope, 0, memory.ErrInvalid)
	mutate := func(query string, args ...any) {
		t.Helper()
		if tag, err := s.Pool.Exec(ctx, query, args...); err != nil || tag.RowsAffected() != 1 {
			t.Fatal("fixture update failed", err)
		}
	}
	// The receipt alone does not authorize a changed tool dispatch.
	callID := string(paid.InvocationID)
	mutate(`UPDATE model_call_payloads SET request_meta=jsonb_set(request_meta,'{toolTraces,0,round}','2') WHERE call_id=$1`, callID)
	deny(scope, 1, memory.ErrNotFound)
	mutate(`UPDATE model_call_payloads SET request_meta=jsonb_set(request_meta,'{toolTraces,0,round}','1') WHERE call_id=$1`, callID)
	read()
	mutate(`UPDATE model_calls SET result_receipt=jsonb_set(result_receipt,'{diaryRefs,0,0,version}','2') WHERE id=$1`, callID)
	deny(scope, 1, memory.ErrNotFound)
	mutate(`UPDATE model_calls SET result_receipt=jsonb_set(result_receipt,'{diaryRefs,0,0,version}','1') WHERE id=$1`, callID)
	source := b3Source(t, s, scope, "Ordinary record", time.Now())
	claim := b3Claim(t, s, scope, b3ClaimSpec{Subject: b3Entity(t, s, scope, "project", "Review"), Text: entry.Text, Source: source})
	setID := `UPDATE model_calls SET result_receipt=jsonb_set(result_receipt,'{diaryRefs,0,0,id}',to_jsonb($2::text)) WHERE id=$1`
	mutate(setID, callID, string(claim.ID))
	deny(scope, 1, memory.ErrNotFound)
	mutate(setID, callID, string(entry.ID))
	read()
	mutate(`UPDATE memory_records SET privacy_drawer='vault' WHERE id=$1`, string(entry.ID))
	deny(scope, 1, memory.ErrNotFound)
	mutate(`UPDATE memory_records SET privacy_drawer='work' WHERE id=$1`, string(entry.ID))
	read()
	if _, err := s.ResetSelfMemory(ctx, scope, "all", nil); err != nil {
		t.Fatal(err)
	}
	deny(scope, 1, memory.ErrNotFound)
}

func TestObserveDiaryEmptyReadSurvivesRecoveryUntilInputErasure(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), t.Context()
	var counter atomic.Int32
	secretaryModel(t, s, func(w http.ResponseWriter, r *http.Request) {
		if counter.Add(1) == 1 {
			fmt.Fprint(w, `{"choices":[{"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"a","type":"function","function":{"name":"self_read_diary","arguments":"{}"}}]}}],"usage":{"prompt_tokens":20,"completion_tokens":5}}`)
			return
		}
		secretaryModelReply(w, "Fictitious reply.")
	})
	request := admittedInteractiveRequest(t, s, scope, "model")
	ref := organizeTestMemory(t, s, scope, "Synthetic input")
	request.Refs = []memory.Ref{ref}
	session := teamtools.NewSession(teamtools.SessionConfig{Scope: scope, Deps: teamtools.Dependencies{Store: teamToolsStore{store: s}}})
	request.Tools = []ai.ToolDef{{Name: "self_read_diary"}}
	request.Execute = session.Execute
	paid, err := s.Gateway().Call(ctx, request)
	if err != nil || len(paid.ToolTraces) != 1 || counter.Load() != 2 {
		t.Fatal(err, counter.Load())
	}
	usage := string(request.Policy.(callstore.InteractiveCallPolicy).Usage.ID)
	// A recovered paid result lacks the transient references. Its original
	// receipt must still distinguish an empty read from an unverified read.
	paid.ToolTraces[0].DiaryRefs = nil
	if err := s.Journal().Save(ctx, request, paid); err != nil {
		t.Fatal(err)
	}
	got, err := s.UsageReplayDiary(ctx, scope, usage, 1)
	if err != nil || got.Round != 1 || got.Items == nil || len(got.Items) != 0 {
		t.Fatal("empty read lost its receipt", err)
	}
	if err := s.Delete(ctx, scope, memory.DeleteRequest{Targets: []memory.Ref{ref}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UsageReplayDiary(ctx, scope, usage, 1); !errors.Is(err, memory.ErrNotFound) {
		t.Fatal("purged call was still inspectable", err)
	}
	var retained bool
	if err := s.Pool.QueryRow(ctx, `SELECT result_receipt ? 'diaryRefs' FROM model_calls WHERE id=$1`, string(paid.InvocationID)).Scan(&retained); err != nil || retained {
		t.Fatal("purged call retained its diary receipt", err)
	}
}
