package postgres

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/interpretation/extraction"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/secretary"
)

// Use a remote address for routing, with an in-memory transport that never
// opens a connection. Inspect the actual outbound payload, including retries.
type vaultCloudTransport struct {
	t         *testing.T
	forbidden []string
	calls     atomic.Int32
}

func (tr *vaultCloudTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	tr.calls.Add(1)
	defer r.Body.Close()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	for _, marker := range tr.forbidden {
		if bytes.Contains(body, []byte(marker)) {
			tr.t.Error("vault material reached the cloud transport")
		}
	}
	w := httptest.NewRecorder()
	secretaryModelReply(w, `{"reply":"Ready.","actions":[]}`)
	return w.Result(), nil
}

func vaultCloudStore(t *testing.T, embed bool) (*Store, *vaultCloudTransport) {
	t.Helper()
	db := testStore(t)
	tr := &vaultCloudTransport{t: t}
	config := ai.Configuration{Extraction: "model", Providers: []ai.Provider{{ID: "model", Name: "Test cloud", Protocol: "openai", BaseURL: "https://example.org/v1", Model: "test", MaxOutput: 2048, CostMode: "free"}}}
	if embed {
		config.Embedding = "vectors"
		config.Providers = append(config.Providers, ai.Provider{ID: "vectors", Name: "Test vectors", Protocol: "openai", BaseURL: "https://example.org/v1", Model: "test-vectors", Embedding: true, CostMode: "free"})
	}
	db.SetModels(&ai.Registry{HTTP: &http.Client{Transport: tr}, Config: config})
	return db, tr
}

func TestCloudTurnOmitsHistoryBackedByVaultSource(t *testing.T) {
	db, tr := vaultCloudStore(t, false)
	ctx, scope := t.Context(), owner()
	const secret = "hidden-mail-fixture"
	src := mustIngest(t, db, scope, memory.IngestRequest{Connector: "gmail", ExternalID: "mail", ExternalVersion: "1", Text: "[vault] " + secret, MediaType: "text/plain"})
	if ok, err := db.HasVaultRefs(ctx, scope.OwnerID, []memory.Ref{src.Ref}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	tr.forbidden = []string{secret, string(src.ID)}
	calls := db.Gateway().WithPrivacyGuard(db.Calls)
	stages := db.stageCalls()
	stages.Calls = calls
	reader := db.memoryReader()
	reader.Calls = stages
	recaller := db.recaller()
	recaller.Calls = calls
	service := secretary.Service{Store: db.DeskStore(), Calls: calls, Stages: stages, Recall: recaller.Recall, Reader: reader}
	first, err := service.DeskTurn(ctx, scope, turnRequest("Review my inbox."))
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a saved reply that cited and quoted a now-restricted message.
	tag, err := db.Pool.Exec(ctx, `UPDATE desk_turns SET dependencies=$3,answer=$4,response=jsonb_set(response,'{turn,reply}',to_jsonb($4::text))
 WHERE owner_id=$1 AND id=$2`, scope.OwnerID, first.Turn.ID, kernel.JSON([]memory.Ref{src.Ref}), secret)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatal(tag, err)
	}
	req := turnRequest("What is next?")
	req.ConversationID = &first.ConversationID
	before := tr.calls.Load()
	second, err := service.DeskTurn(ctx, scope, req)
	if err != nil || second.Turn.Reply != "Ready." || tr.calls.Load() == before {
		t.Fatal("cloud turn did not complete", err)
	}
	var deps []memory.Ref
	if err := db.Pool.QueryRow(ctx, `SELECT dependencies FROM desk_turns WHERE owner_id=$1 AND id=$2`, scope.OwnerID, second.Turn.ID).Scan(&deps); err != nil || slices.ContainsFunc(deps, func(ref memory.Ref) bool { return ref.ID == src.ID }) {
		t.Fatal("vault dependency persisted", err)
	}
	var filtered bool
	err = db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM model_calls c JOIN model_call_payloads p ON (p.owner_id,p.call_id)=(c.owner_id,c.id)
 CROSS JOIN LATERAL jsonb_array_elements(p.request_meta->'privacyBlocks') b
 WHERE c.owner_id=$1 AND c.execution_id=$2 AND c.stage='answer' AND c.outcome='returned'
 AND b->>'reason'='vault_filtered' AND (b->>'count')::int>0)`, scope.OwnerID, req.RequestID).Scan(&filtered)
	if err != nil || !filtered {
		t.Fatal("missing privacy count", err)
	}
	agent := workspace.Agent{ID: "model"}
	tools := db.TeamToolsStore()
	if hits, err := tools.SearchSourcesForAgent(ctx, scope, agent, nil, secret, "gmail", 5); err != nil || len(hits) != 0 {
		t.Fatal("restricted Gmail search", err)
	}
	if _, _, err := tools.ReadSourceForAgent(ctx, scope, agent, nil, string(src.ID), src.Version); !errors.Is(err, memory.ErrNotFound) {
		t.Fatal("restricted source read", err)
	}
	if scan, err := tools.ScanSourcesForAgent(ctx, scope, agent, nil, "", "gmail", "", "", 10); err != nil || len(scan.Items) != 0 || scan.TotalMatched != 0 {
		t.Fatal("restricted archive scan", err)
	}
}

func TestCloudJobsBlockOnceAndResumeAfterManualDrawerMove(t *testing.T) {
	db, tr := vaultCloudStore(t, true)
	ctx, scope := t.Context(), owner()
	src := mustIngest(t, db, scope, memory.IngestRequest{Connector: "gmail", ExternalID: "mail", ExternalVersion: "1", Text: "[vault] Review the synthetic invoice next week.", MediaType: "text/plain"})
	gen := jobCalls(db).generator()
	gen.Calls.WithPrivacyGuard(db.Calls)
	idx := indexer(db)
	idx.Calls.WithPrivacyGuard(db.Calls)
	w := worker.New(db, map[string]worker.Handler{
		"source.chunk":   db.ProcessChunks,
		"source.extract": (extraction.Service{Store: db.ExtractionStore(), Generator: gen, MaxAttempts: kernel.MaxJobAttempts}).Process,
		"source.embed":   idx.Process,
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for range 4 {
		if worked, err := w.RunOnce(ctx); err != nil || !worked {
			t.Fatal("missing source job", err)
		}
	}
	if worked, err := w.RunOnce(ctx); err != nil || worked || tr.calls.Load() != 0 {
		t.Fatal("unexpected retry or cloud submission", err)
	}
	check := func(state, code string, attempts int) {
		t.Helper()
		var n int
		err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM memory_jobs WHERE owner_id=$1 AND record_id=$2
 AND stage IN ('source.extract','source.embed') AND state=$3 AND error_code=$4 AND attempts=$5 AND available_at<=now()`, scope.OwnerID, src.ID, state, code, attempts).Scan(&n)
		if err != nil || n != 2 {
			t.Fatalf("expected both jobs %s, got %d (%v)", state, n, err)
		}
	}
	check("blocked", "vault_cloud_blocked", 1)
	for _, drawer := range []string{"vault", "private"} {
		if _, err := db.ExecuteWith(ctx, scope, workspace.Command{Type: "setMemoryPrivacyDrawer", RequestID: string(memory.NewID()), ID: string(src.ID), Drawer: drawer}, nil); err != nil {
			t.Fatal(err)
		}
		if drawer == "vault" {
			check("blocked", "vault_cloud_blocked", 1)
		}
	}
	check("queued", "", 0)
	var code string
	if err := db.Pool.QueryRow(ctx, `SELECT error_code FROM memory_jobs WHERE owner_id=$1 AND record_id=$2 AND stage='source.tokenize' AND state='blocked'`, scope.OwnerID, src.ID).Scan(&code); err != nil || code != "handler_not_configured" {
		t.Fatal("unrelated block changed", err)
	}
}
