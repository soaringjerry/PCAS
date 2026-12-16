package extraction

import (
	"slices"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestEntityRankingPrefersDirectNamesThenNearAliasesAndContext(t *testing.T) {
	const source = "把NEXO放在Lumora里"
	all := []EntityCandidate{
		{Name: "Core", Type: "project", CoreProject: true},
		{Name: "Atlas", Type: "topic", Mentions: 24},
		{Name: "Cascade", Type: "person", Aliases: []string{"Nova"}},
		{Name: "Aster", Type: "organization", Aliases: []string{"NEXA"}},
		{Name: "Lumura", Type: "place", Aliases: []string{"Lumora"}},
	}
	got := RankEntities(all, source, memory.SearchTokens(source), "提到NOVA")
	var names []string
	for _, e := range got {
		names = append(names, e.Name)
	}
	if !slices.Equal(names, []string{"Lumura", "Aster", "Cascade", "Core", "Atlas"}) ||
		got[0].NearMatch != "" || got[1].NearMatch != "NEXO" {
		t.Fatalf("ranked candidates = %+v", got)
	}
}

func TestEntityRankingSuppressesOnlyWeakCompatibleNames(t *testing.T) {
	all := []EntityCandidate{
		{Name: "NEXA", Type: "organization", Mentions: 20},
		{Name: "NEXO", Type: "project", Mentions: 4},
		{Name: "NEXO", Type: "topic", Mentions: 5},
		{Name: "NEXO", Type: "person"},
		{Name: "NEXO", Type: "place"},
	}
	got := RankEntities(all, "NEXO", nil, "")
	if len(got) != 4 || slices.ContainsFunc(got, func(e EntityCandidate) bool { return e.Type == "project" }) {
		t.Fatalf("unexpected surviving names: %+v", got)
	}
}
