package postgres

import (
	"errors"
	"testing"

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
