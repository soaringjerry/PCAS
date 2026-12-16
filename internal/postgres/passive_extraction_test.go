package postgres

import (
	"net/http"
	"testing"

	"github.com/soaringjerry/PCAS/internal/connectors"
)

func TestXExtractionKeepsIndexJobsAndOnlyCallsModelForOwner(t *testing.T) {
	s, scope := testStore(t), owner()
	calls := phase35Model(t, s, func(w http.ResponseWriter, _ *http.Request) {
		secretaryModelReply(w, `{"items":[],"signals":[]}`)
	})
	for _, id := range []string{"like", "bookmark", "retweet", "post"} {
		role := "x_reference"
		want := int32(0)
		if id == "post" {
			role = "user"
			want = 1
		}
		src, err := s.IngestConnectorRecord(t.Context(), scope, "x", connectors.Record{ID: id, Version: "1", Title: id, Text: "sample text", Role: role, ConversationID: "thread", MediaType: "text/plain"})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ProcessChunks(t.Context(), leaseStage(t, s, scope, src.Ref, "source.chunk")); err != nil {
			t.Fatal(err)
		}
		phase35Extract(t, s, scope, src.Ref)
		if calls.Load() != want {
			t.Fatalf("%s calls=%d", id, calls.Load())
		}
		if role != "user" {
			b2ExtractionRecord(t, s, scope, src.Ref, "empty", 0)
		}
		got, err := s.GetSource(t.Context(), scope, src.ID, src.Version)
		if err != nil {
			t.Fatal(err)
		}
		stages := map[string]string{}
		for _, p := range got.Processing {
			stages[p.Stage] = p.State
		}
		if stages["source.extract"] != "done" || stages["source.embed"] != "queued" || stages["source.tokenize"] != "queued" {
			t.Fatal(stages)
		}
	}
}
