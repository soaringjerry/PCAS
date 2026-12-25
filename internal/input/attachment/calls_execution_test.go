package attachment

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/worker"
)

type captureDirect struct {
	begun []modelcall.DirectRequest
}

func (c *captureDirect) Available(string) bool { return true }
func (c *captureDirect) EmbedProviderUsage(context.Context, ai.Provider, []string) ([]memory.Embedding, ai.Result, error) {
	return nil, ai.Result{}, nil
}
func (c *captureDirect) Vision(context.Context, string, string, ai.Image) (ai.Result, error) {
	return ai.Result{Text: "虚构识图文字", InputTokens: 10, OutputTokens: 5}, nil
}
func (c *captureDirect) TranscribeProviderUsage(context.Context, ai.Provider, io.Reader, string, bool) (ai.Result, error) {
	return ai.Result{Text: "虚构转写文字", InputTokens: 10, OutputTokens: 5}, nil
}
func (c *captureDirect) Begin(_ context.Context, r modelcall.DirectRequest) (modelcall.DirectCall, error) {
	c.begun = append(c.begun, r)
	return modelcall.DirectCall{InvocationID: memory.NewID(), Reservation: "res"}, nil
}
func (c *captureDirect) Finish(context.Context, modelcall.DirectRequest, modelcall.DirectCall, ai.Result, error) error {
	return nil
}

type noopReceipts struct{}

func (noopReceipts) Saved(context.Context, string, string) (string, bool, error) {
	return "", false, nil
}
func (noopReceipts) Save(context.Context, string, *modelcall.PaidResult) error { return nil }

func TestInlineAttachmentCallsInheritTurnRootExecution(t *testing.T) {
	direct := &captureDirect{}
	gateway := (&modelcall.Gateway{}).WithDirectCalls(direct, direct)
	reg := &ai.Registry{
		Config: ai.Configuration{
			Extraction:    "vis",
			Transcription: "aud",
			Providers: []ai.Provider{
				{ID: "vis", Protocol: "openai", BaseURL: "http://127.0.0.1:1", Model: "vision-model", Vision: true},
				{ID: "aud", Protocol: "openai", BaseURL: "http://127.0.0.1:1", Model: "audio-model", Transcription: true},
			},
		},
	}
	ownerID := memory.NewID()
	turnRoot := memory.NewID()
	turnCtx := modelcall.WithExecution(context.Background(), modelcall.Request{
		OwnerID:         ownerID,
		ExecutionID:     turnRoot,
		RootExecutionID: turnRoot,
		Function:        "secretary",
	})
	ref := memory.Ref{ID: memory.NewID(), Version: 1, Kind: memory.SourceKind}

	inline := modelCalls{
		reader:   Reader{Models: reg, Calls: gateway, ErrorType: func(string, error) string { return "model" }},
		receipts: noopReceipts{},
		scope:    memory.Scope{OwnerID: ownerID, IsOwner: true},
		ref:      ref,
	}
	if _, err := inline.ReadImage(turnCtx, "image", ai.Image{MediaType: "image/png", Data: []byte("img")}); err != nil {
		t.Fatalf("ReadImage: %v", err)
	}
	if _, err := inline.Transcribe(turnCtx, strings.NewReader("audio"), "voice.ogg", 5); err != nil {
		t.Fatalf("Transcribe: %v", err)
	}
	if len(direct.begun) != 2 {
		t.Fatalf("expected 2 direct calls, got %d", len(direct.begun))
	}
	for _, r := range direct.begun {
		if r.RootExecutionID != turnRoot || r.CausationID != turnRoot {
			t.Fatalf("%s call did not inherit turn root=%s: got root=%s cause=%s", r.Function, turnRoot, r.RootExecutionID, r.CausationID)
		}
		if r.ExecutionID == turnRoot {
			t.Fatalf("%s call should keep its own execution ID", r.Function)
		}
	}

	// Background job reads must still bind to the job ID even if a parent execution exists.
	job := &worker.Job{ID: memory.NewID(), OwnerID: ownerID, Stage: "source.parse"}
	bg := inline
	bg.job = job
	if _, err := bg.ReadImage(turnCtx, "image", ai.Image{MediaType: "image/png", Data: []byte("img")}); err != nil {
		t.Fatalf("background ReadImage: %v", err)
	}
	last := direct.begun[len(direct.begun)-1]
	if last.RootExecutionID != job.ID || last.CausationID != job.ID || last.UsageJob != job.ID {
		t.Fatalf("background ReadImage should bind to job %s, got root=%s cause=%s usageJob=%s", job.ID, last.RootExecutionID, last.CausationID, last.UsageJob)
	}
}
