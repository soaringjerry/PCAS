package postgres

import (
	"fmt"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestHandoverIncludesDurableBiographyAndRecentOrRepeatedDirectPeopleAndProgress(t *testing.T) {
	s := testStore(t)
	scope := personaOwner(t, s)
	now := time.Now().UTC()
	subject := b3Entity(t, s, scope, "self", "owner")
	for i, tc := range []struct {
		category, layer, acquisition string
		age                          int
		durable, repeated, want      bool
	}{
		{"identity", "semantic", "direct", 365, true, false, true},
		{"opinion", "semantic", "direct", 365, true, false, true},
		{"other_person", "semantic", "direct", 365, true, false, true},
		{"progress", "episodic", "direct", 89, false, false, true},
		{"other_person", "episodic", "direct", 91, false, false, false},
		{"other_person", "episodic", "direct", 91, false, true, true},
		{"progress", "episodic", "reported", 1, false, true, false},
		{"opinion", "semantic", "reported", 1, true, false, false},
		{"opinion", "reference", "direct", 2, true, false, false},
		{"goal", "episodic", "reported", 29, false, false, true},
		{"taste", "episodic", "reported", 31, false, true, true},
		{"unknown", "semantic", "direct", 1, true, true, false},
		{"event", "semantic", "direct", 1, true, true, false},
	} {
		name := fmt.Sprintf("example %d", i)
		at := now.AddDate(0, 0, -tc.age)
		src := insertGraphTestSource(t, s, scope, "desk", name, name, "", name, at)
		id := insertGraphTestClaim(t, s, scope, src, subject, "fact", name, at, nil)
		b4Exec(t, s, `UPDATE claim_revisions SET category=$3,memory_layer=$4,acquisition=$5,durable=$6 WHERE owner_id=$1 AND claim_id=$2`, scope.OwnerID, id, tc.category, tc.layer, tc.acquisition, tc.durable)
		if tc.repeated {
			other := insertGraphTestSource(t, s, scope, "desk", name+" other", "other", "", name, at)
			b4Exec(t, s, `INSERT INTO evidence(owner_id,id,source_id,source_version,target_id,target_version,locator,acquisition,stance) VALUES($1,$2,$3,1,$4,1,'{}','direct','supports')`, scope.OwnerID, memory.NewID(), other, id)
		}
		var got bool
		if err := s.Pool.QueryRow(t.Context(), `SELECT EXISTS(SELECT FROM library_handover_members($1) WHERE claim_id=$2)`, scope.OwnerID, id).Scan(&got); err != nil || got != tc.want {
			t.Fatalf("%+v: member=%v err=%v", tc, got, err)
		}
	}
}
