package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/secretary"
)

func TestTurnCorrectionOnlyCompletesItsPendingOwnerTurn(t *testing.T) {
	ctx := t.Context()
	db := testStore(t)
	scope := owner()
	if _, err := db.Snapshot(ctx, scope); err != nil {
		t.Fatal(err)
	}
	saver, ok := db.DeskStore().(secretary.TurnCorrectionSaver)
	if !ok {
		t.Fatal("desk store lacks correction persistence")
	}
	for _, correction := range []string{"Thursday.", ""} {
		id, conv := string(memory.NewID()), string(memory.NewID())
		if _, err := db.Pool.Exec(ctx, `INSERT INTO desk_turns(owner_id,id,agent_id,question,answer,conversation_id,response)
 VALUES($1,$2,'assistant','question','reply',$3,
 '{"turn":{"auditPending":true,"reply":"reply","outdated":true},"attachmentContext":"keep"}')`, scope.OwnerID, id, conv); err != nil {
			t.Fatal(err)
		}
		if err := saver.SaveTurnCorrection(ctx, owner(), id, "other"); !errors.Is(err, memory.ErrNotFound) {
			t.Fatal(err)
		}
		if err := saver.SaveTurnCorrection(ctx, scope, id, correction); err != nil {
			t.Fatal(err)
		}
		if err := saver.SaveTurnCorrection(ctx, scope, id, "duplicate"); !errors.Is(err, memory.ErrNotFound) {
			t.Fatal(err)
		}
		history, err := db.DeskTurns(ctx, scope, conv)
		if err != nil || len(history.Turns) != 1 || history.Turns[0].Correction != correction || history.Turns[0].AuditPending || history.Turns[0].Reply != "reply" {
			t.Fatal(history, err)
		}
		var preserved bool
		if err := db.Pool.QueryRow(ctx, `SELECT response #>> '{turn,outdated}'='true' AND response->>'attachmentContext'='keep'
 AND response #>> '{turn,auditPending}'='false' FROM desk_turns WHERE owner_id=$1 AND id=$2`, scope.OwnerID, id).Scan(&preserved); err != nil || !preserved {
			t.Fatal(preserved, err)
		}
	}
}

func TestDeskTurnReturnsBeforeCrossVendorAuditPersistsCorrection(t *testing.T) {
	db, scope := testStore(t), owner()
	const fact = "虚构星桥汇报定在周四。"
	const reply = "星桥汇报在周三。"
	const correction = "更正一下，星桥汇报在周四。"
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model    string
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		switch req.Model {
		case "gpt-5":
			secretaryModelReply(w, secretary.Output{Reply: reply, Used: []string{"M1"}})
		case "google/gemini-2.5-flash":
			if !slices.ContainsFunc(req.Messages, func(m struct{ Role, Content string }) bool {
				return m.Role == "user" && strings.Contains(m.Content, fact) && strings.Contains(m.Content, reply)
			}) {
				t.Error("auditor did not receive the recalled evidence and draft")
			}
			started <- struct{}{}
			select {
			case <-release:
				secretaryModelReply(w, secretary.AuditVerdict{Severity: "hard", Issue: "date", Correction: correction})
			case <-r.Context().Done():
				t.Error("audit expired before the turn returned")
			}
		default:
			t.Errorf("unexpected model %q", req.Model)
		}
	}))
	defer server.Close()
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()

	// Loopback URLs share the local vendor family. Redirect only the HTTP
	// transport so the real router sees the two distinct model families.
	target, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: stabilizationTimeTransport{target: target, delegate: server.Client().Transport}}
	db.SetModels(&ai.Registry{HTTP: client, Config: ai.Configuration{Extraction: "gpt-primary", Providers: []ai.Provider{
		{ID: "gpt-primary", Name: "Primary", Protocol: "openai", BaseURL: "https://primary.example/v1", Model: "gpt-5", MaxOutput: 256, CostMode: "free"},
		{ID: "gemini-fast", Name: "Auditor", Protocol: "openai", BaseURL: "https://audit.example/v1", Model: "google/gemini-2.5-flash", Tier: "fast", MaxOutput: 256, CostMode: "free"},
	}}})
	b4Memory(t, db, scope, fact)
	req := turnRequest("虚构星桥汇报定在周几？")
	req.AgentID = "gpt-primary"
	delivered := make(chan string, 1)
	ctx := secretary.WithCorrectionCallback(t.Context(), func(_ context.Context, _, _, text string) { delivered <- text })
	out, err := db.DeskTurn(ctx, scope, req)
	if err != nil || !out.Turn.AuditPending || out.Turn.Reply != reply || out.Turn.Correction != "" {
		t.Fatalf("initial turn=%+v err=%v", out.Turn, err)
	}
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("auditor did not start")
	}
	unblock()
	select {
	case got := <-delivered:
		if got != correction {
			t.Fatalf("unexpected correction %q", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("correction was not delivered")
	}

	history, err := db.DeskTurns(ctx, scope, out.ConversationID)
	if err != nil || len(history.Turns) != 1 {
		t.Fatal(history, err)
	}
	turn := history.Turns[0]
	if turn.ID != out.Turn.ID || turn.AuditPending || turn.Correction != correction || turn.Reply != reply {
		t.Fatalf("stored turn=%+v", turn)
	}
	var answer, audit string
	err = db.Pool.QueryRow(ctx, `SELECT a.provider_id, c.provider_id
 FROM model_calls a JOIN model_calls c USING (owner_id, execution_id)
 WHERE a.owner_id=$1 AND a.execution_id=$2 AND a.stage='answer' AND c.stage='auditor_check'
 AND a.outcome='returned' AND c.outcome='returned'`, scope.OwnerID, req.RequestID).Scan(&answer, &audit)
	if err != nil || answer != "gpt-primary" || audit != "gemini-fast" {
		t.Fatalf("answer=%q audit=%q err=%v", answer, audit, err)
	}
}
