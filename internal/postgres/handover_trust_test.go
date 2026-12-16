package postgres

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/soaringjerry/PCAS/internal/currentstate/handover"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/statestore"
	"github.com/soaringjerry/PCAS/internal/worker"
)

func readHandoverSnapshot(t *testing.T, s *Store, job worker.Job) (statestore.HandoverInput, []memory.Ref) {
	t.Helper()
	var saved struct{ Input statestore.HandoverInput }
	var refs []memory.Ref
	err := s.HandoverStore().Read(t.Context(), job, func(r handover.Reader) error {
		raw, ids, err := r.Input()
		if err != nil {
			return err
		}
		refs = ids
		return json.Unmarshal(raw, &saved)
	})
	if err != nil {
		t.Fatal(err)
	}
	return saved.Input, refs
}

func TestHandoverTrustCountsConversationsAndExcludesMachineEvidence(t *testing.T) {
	s, scope := testStore(t), owner()
	phase35Model(t, s, func(w http.ResponseWriter, _ *http.Request) { t.Error("unexpected model request") })
	want := map[memory.ID]string{}
	for i, tc := range []struct{ thread, role, acquisition, trust string }{
		{"first", "user", "direct", "stated"},
		{"other", "user", "direct", "repeated"},
		{"other", "user", "reported", "reported"},
		{"other", "assistant", "direct", ""},
		{"other", "user", "inferred", ""},
	} {
		text := fmt.Sprintf("review rule %d", i)
		first := b1Source(t, s, scope, "first", text, "archive")
		second := b1Source(t, s, scope, "second", text, "archive")
		b4Exec(t, s, `INSERT INTO source_contexts(owner_id,source_id,source_version,conversation_key,role)
		 VALUES($1,$2,1,'first','user'),($1,$3,1,$4,$5)`, scope.OwnerID, first.ID, second.ID, tc.thread, tc.role)
		ref := b1Claim(t, s, scope, text, "fact", "adopted", first, second)
		b4Exec(t, s, `UPDATE claim_revisions SET acquisition=$3,category='rule' WHERE owner_id=$1 AND claim_id=$2`, scope.OwnerID, ref.ID, tc.acquisition)
		if tc.trust != "" {
			want[ref.ID] = tc.trust
		}
	}
	input, refs := readHandoverSnapshot(t, s, handoverTestJob(t, s, scope))
	if len(input.Memories) != len(want) || len(refs) != len(want) {
		t.Fatal(input, refs)
	}
	for i, m := range input.Memories {
		if m.N != i+1 || m.Trust != want[refs[i].ID] {
			t.Error(m, refs[i])
		}
	}
}
