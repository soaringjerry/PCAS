package postgres

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestSupersededTurnReleasesOrderAndAttachmentWithoutCapture(t *testing.T) {
	s, scope, _ := m1Setup(t)
	ref := m1Upload(t, s, scope)
	if _, err := s.readAttachment(t.Context(), scope, ref, nil); err != nil {
		t.Fatal(err)
	}

	entered := make(chan struct{}, 1)
	secretaryModel(t, s, func(w http.ResponseWriter, r *http.Request) {
		if orderedCurrentInput(r) == "first" {
			entered <- struct{}{}
			select {
			case <-r.Context().Done():
			case <-time.After(8 * time.Second):
				t.Error("generation did not observe cancellation")
			}
			return
		}
		secretaryModelReply(w, `{"reply":"OK","actions":[]}`)
	})
	conversation := string(memory.NewID())
	req := turnRequest("first")
	req.ConversationID = &conversation
	req.Attachments = []memory.Ref{ref}
	ctx, ctrl := workspace.WithSupersede(t.Context())
	result := orderedTurnStart(s, ctx, scope, req)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("generation did not start")
	}
	if !ctrl.TrySupersede() {
		t.Fatal("already writing")
	}
	if got := orderedTurnGet(t, result); !errors.Is(got.err, workspace.ErrSuperseded) {
		t.Fatalf("aborted turn returned %v", got.err)
	}
	orderedTicketStatus(t, s, scope, req.RequestID, "canceled")
	if _, err := s.DeskTurnByRequest(t.Context(), scope, req.RequestID); !errors.Is(err, memory.ErrNotFound) {
		t.Fatalf("unexpected saved turn: %v", err)
	}
	var sources int
	if err := s.Pool.QueryRow(t.Context(), "SELECT count(*) FROM sources WHERE owner_id=$1 AND external_id=$2", scope.OwnerID, req.RequestID).Scan(&sources); err != nil || sources != 0 {
		t.Fatalf("unexpected captured sources=%d, err=%v", sources, err)
	}

	req.RequestID = string(memory.NewID())
	req.Text = "merged"
	next, write := workspace.WithSupersede(t.Context())
	got := orderedTurnGet(t, orderedTurnStart(s, next, scope, req))
	if got.err != nil || got.out.Turn.Reply != "OK" || write.TrySupersede() {
		t.Fatalf("merged turn failed: %v %+v", got.err, got.out.Turn)
	}
	orderedTicketStatus(t, s, scope, req.RequestID, "done")
}
