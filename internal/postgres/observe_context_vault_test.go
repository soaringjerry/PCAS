package postgres

import (
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
)

func TestObserveVaultEntitiesCannotDecorateOrdinaryClaims(t *testing.T) {
	s, _ := vaultCloudStore(t, false)
	scope := owner()
	person := b3Entity(t, s, scope, "person", "Restricted visitor")
	place := b3Entity(t, s, scope, "place", "Restricted place")
	topic := b3Entity(t, s, scope, "topic", "Restricted topic")
	visible := b3Entity(t, s, scope, "person", "Visible visitor")
	ref := b3Claim(t, s, scope, b3ClaimSpec{Subject: person, Text: "Review itinerary", Mentions: []b3Mention{
		{person, "person"}, {place, "place"}, {topic, "topic"}, {visible, "person"},
	}})
	b3Exec(t, s, `UPDATE memory_records SET privacy_drawer='vault' WHERE owner_id=$1 AND id IN ($2,$3,$4)`, scope.OwnerID, person, place, topic)
	g := memory.NewContextGateway()
	ctx := memory.WithContextGateway(t.Context(), g)
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	for _, sc := range []memory.Scope{{OwnerID: scope.OwnerID, PrincipalID: "model"}, scope, {OwnerID: scope.OwnerID, PrincipalID: "manual"}} {
		rows, err := s.ReadMemoriesTx(ctx, tx, sc, true, memoryread.MemoryReadOptions{IDs: []string{string(ref.ID)}})
		if err != nil || len(rows) != 1 || rows[0].Text != "Review itinerary" {
			t.Fatalf("ordinary claim missing: count=%d err=%v", len(rows), err)
		}
		m := rows[0]
		suffix := contextbuilder.MemorySuffix(m, nil)
		if sc.PrincipalID == "model" {
			if len(m.Mentions) != 1 || len(m.Groups) != 0 || !strings.Contains(suffix, "Visible visitor") || strings.Contains(suffix, "Restricted") {
				t.Fatal("ordinary claim gained restricted entity metadata")
			}
			if len(g.Events()) != 3 || g.RequiresLocal() {
				t.Fatal("entity blocks must not prevent a permitted cloud call")
			}
		} else if len(m.Mentions) != 3 || len(m.Groups) != 1 || m.Groups[0].Name != "Restricted topic" || !strings.Contains(suffix, "Restricted place") {
			t.Fatal("owner or manual access lost entity metadata")
		}
	}
}
