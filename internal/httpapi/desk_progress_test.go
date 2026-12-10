package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestDeskProgressHubTracksLiveUpdatesAndEnforcesOwnerIsolation(t *testing.T) {
	ownerA := memory.NewID()
	ownerB := memory.NewID()
	hub := newDeskProgressHub()

	hub.Start(ownerA, "req-1")
	hub.Update(ownerA, "req-1", ai.ToolProgress{
		Round: 1,
		Phase: "calling",
		Calls: []ai.ToolTrace{{Tool: "archivist_read_evidence", Role: "archivist"}, {Tool: "scout_check_gmail", Role: "scout"}},
	})
	hub.Update(ownerA, "req-1", ai.ToolProgress{
		Round: 1,
		Phase: "done",
		Calls: []ai.ToolTrace{{Round: 1, Tool: "archivist_read_evidence", Role: "archivist", Summary: "翻看 1 份原文"}},
	})

	got, ok := hub.Get(ownerA, "req-1")
	if !ok || !got.Active || got.Round != 1 || !strings.Contains(got.Status, "司卷") || len(got.Steps) != 1 {
		t.Fatalf("unexpected progress entry for ownerA: ok=%v entry=%+v", ok, got)
	}
	if _, leaked := hub.Get(ownerB, "req-1"); leaked {
		t.Fatal("progress entry leaked across owners")
	}

	hub.Finish("req-1")
	after, ok := hub.Get(ownerA, "req-1")
	if !ok || after.Active {
		t.Fatalf("expected finished progress inactive, got ok=%v entry=%+v", ok, after)
	}
}

type progressDeskStub struct {
	workspace.API
	onTurn func(ctx context.Context, req workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error)
}

func (p progressDeskStub) DeskTurn(ctx context.Context, _ memory.Scope, req workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error) {
	return p.onTurn(ctx, req)
}

type staticAuth struct{ scope memory.Scope }

func (a staticAuth) Authenticate(*http.Request) (memory.Scope, bool) { return a.scope, true }

func TestHTTPDeskProgressEndpointReceivesLiveToolProgress(t *testing.T) {
	owner := memory.NewID()
	started := make(chan struct{})
	release := make(chan struct{})

	var srv http.Handler
	stub := progressDeskStub{
		onTurn: func(ctx context.Context, req workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error) {
			if cb := modelcall.Progress(ctx); cb != nil {
				cb(ai.ToolProgress{
					Round:    1,
					Phase:    "calling",
					Preamble: "我先让驿使去查下 Gmail～",
					Calls:    []ai.ToolTrace{{Tool: "scout_check_gmail", Role: "scout"}},
				})
			}
			close(started)
			<-release
			return workspace.DeskTurnResponse{
				ConversationID: "conv-1",
				Turn:           workspace.SecretaryTurn{ID: "t-1", Text: req.Text, Reply: "查好了"},
			}, nil
		},
	}
	srv = New(nil, nil, staticAuth{scope: memory.Scope{OwnerID: owner, PrincipalID: "owner", IsOwner: true}}, func(context.Context) error { return nil }, nil, Options{Workspace: stub})

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, "/v1/desk/turn", strings.NewReader(`{"requestId":"req-live-1","text":"查一下邮箱"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer test")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		done <- rec
	}()

	<-started
	pollReq := httptest.NewRequest(http.MethodGet, "/v1/desk/progress/req-live-1", nil)
	pollReq.Header.Set("Authorization", "Bearer test")
	pollRec := httptest.NewRecorder()
	srv.ServeHTTP(pollRec, pollReq)
	if pollRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on progress poll, got %d: %s", pollRec.Code, pollRec.Body.String())
	}
	var entry deskProgressEntry
	if err := json.Unmarshal(pollRec.Body.Bytes(), &entry); err != nil {
		t.Fatalf("decode progress: %v", err)
	}
	if !entry.Active || !strings.Contains(entry.Status, "我先让驿使去查下 Gmail") {
		t.Fatalf("unexpected live progress JSON: %+v", entry)
	}

	close(release)
	turnRec := <-done
	if turnRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on desk turn, got %d: %s", turnRec.Code, turnRec.Body.String())
	}
}
