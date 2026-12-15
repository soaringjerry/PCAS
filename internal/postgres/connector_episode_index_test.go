package postgres

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestConnectorEpisodeUsesFirstAvailableTitleAndPreservesItAcrossVersions(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), t.Context()
	batch := connectors.Batch{Records: []connectors.Record{
		{ID: "first", ConversationID: "thread", Text: "Opening message"},
		{ID: "second", ConversationID: "thread", Title: "  River Walk  ", Text: "Meeting point"},
		{ID: "third", ConversationID: "thread", Title: "Other title", Text: "Reply"},
	}}
	if err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		_, err := s.ImportBatchTx(ctx, tx, scope, "test", batch, nil)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	reply := connectors.Record{ID: "fourth", ConversationID: "thread", EpisodeTitle: " \t", Text: "Another reply"}
	if _, err := s.IngestConnectorRecord(ctx, scope, "test", reply); err != nil {
		t.Fatal(err)
	}
	var titles []string
	err := s.Pool.QueryRow(ctx, `SELECT array_agg(e.title ORDER BY e.version)
		FROM episode_keys k JOIN episodes e ON (e.owner_id,e.id)=(k.owner_id,k.episode_id)
		WHERE k.owner_id=$1 AND k.external_key='test:thread'`, scope.OwnerID).Scan(&titles)
	if err != nil || len(titles) != 2 || titles[0] != "River Walk" || titles[1] != "River Walk" {
		t.Fatalf("episode titles by version %q, error %v", titles, err)
	}
}

func TestUntitledEpisodeIndexesMemberTitleOrFinishesWithoutEmbedding(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), t.Context()
	for _, tc := range []struct {
		name, title, tokens string
		wantCalls           int32
	}{
		{"titled member", "River Walk", "river walk", 1},
		{"untitled member", "", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := connectors.Record{ID: tc.name, ConversationID: tc.name, Title: tc.title, Text: "Member body"}
			source, err := s.IngestConnectorRecord(ctx, scope, "test", record)
			if err != nil {
				t.Fatal(err)
			}
			ref := memory.Ref{Kind: memory.EpisodeKind}
			var title string
			err = s.Pool.QueryRow(ctx, `SELECT e.id::text,e.version,e.title FROM episodes e
				JOIN episode_members m ON (m.owner_id,m.episode_id,m.episode_version)=(e.owner_id,e.id,e.version)
				WHERE m.owner_id=$1 AND m.member_id=$2 AND m.member_version=$3`,
				scope.OwnerID, source.ID, source.Version).Scan(&ref.ID, &ref.Version, &title)
			if err != nil || title != tc.title {
				t.Fatalf("imported episode title %q, error %v", title, err)
			}
			// Reproduce a legacy episode while retaining the original source title.
			if _, err := s.Pool.Exec(ctx, `UPDATE episodes SET title='' WHERE owner_id=$1 AND id=$2 AND version=$3`, scope.OwnerID, ref.ID, ref.Version); err != nil {
				t.Fatal(err)
			}
			if err := s.ProcessIndex(ctx, leaseStage(t, s, scope, ref, "memory.index")); err != nil {
				t.Fatal(err)
			}
			var tokens string
			err = s.Pool.QueryRow(ctx, `SELECT search_text FROM record_search WHERE owner_id=$1 AND record_id=$2 AND record_version=$3`,
				scope.OwnerID, ref.ID, ref.Version).Scan(&tokens)
			if err != nil || tokens != tc.tokens {
				t.Fatalf("search tokens %q, error %v", tokens, err)
			}
			calls := queryEmbeddingModel(t, s, func(w http.ResponseWriter, r *http.Request) {
				var body struct{ Input []string }
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Input) != 1 || body.Input[0] != tc.title {
					t.Errorf("embedding inputs %q, error %v", body.Input, err)
				}
				queryEmbeddingReply(w, r)
			})
			job := leaseStage(t, s, scope, ref, "memory.embed")
			if err := indexer(s).Process(ctx, job); err != nil {
				t.Fatal(err)
			}
			var state string
			var vectors int32
			err = s.Pool.QueryRow(ctx, `SELECT j.state, count(e.record_id) FROM memory_jobs j
				LEFT JOIN embeddings e USING (owner_id,record_id,record_version)
				WHERE j.id=$1 GROUP BY j.state`, job.ID).Scan(&state, &vectors)
			if err != nil || state != "done" || calls.Load() != tc.wantCalls || vectors != tc.wantCalls {
				t.Fatalf("job %q, calls %d, vectors %d, error %v", state, calls.Load(), vectors, err)
			}
		})
	}
}
