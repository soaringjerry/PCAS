package postgres

import (
	"fmt"
	"slices"
	"testing"

	"github.com/soaringjerry/PCAS/internal/interpretation/extraction"
	"github.com/soaringjerry/PCAS/internal/interpretation/organize"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/intakestore"
	"github.com/soaringjerry/PCAS/internal/postgres/interpstore"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestAssociativeExtractionGroundsPhoneticAcronymAndBrandToCanonicalEntities(t *testing.T) {
	s, scope := testStore(t), owner()
	f := b1Model(t, s, nil)
	workspaceCommand(t, s, scope, workspace.Command{Type: "addProject", Name: "NEXA"})
	project := b3Entity(t, s, scope, "project", "NEXA", "NEXA")
	org := b3Entity(t, s, scope, "organization", "Coyora", "Coyora")
	typo := b3Entity(t, s, scope, "project", "NEXO", "NEXO")
	for i := range 4 {
		b3Claim(t, s, scope, b3ClaimSpec{Text: fmt.Sprintf("发布计划 %d", i), Subject: project,
			Mentions: []b3Mention{{project, "project"}, {org, "organization"}}})
	}
	b3Claim(t, s, scope, b3ClaimSpec{Text: "发布主库", Subject: typo, Mentions: []b3Mention{{typo, "project"}}})
	for i := range 40 {
		b3Entity(t, s, scope, []string{"topic", "place"}[i%2], fmt.Sprintf("Noise%02d", i))
	}

	const note = "帮我记一下，我准备把NEXO在Koyori的仓库里再开一个发布主库"
	ref := b2Source(t, s, scope, "desk", "user", note, nil)
	job := worker.Job{OwnerID: scope.OwnerID, Record: ref}
	store := s.ExtractionStore()
	src, _, err := store.Source(t.Context(), job)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	candidates, err := intakestore.EntityCandidatesTx(t.Context(), tx, string(scope.OwnerID))
	if err != nil {
		t.Fatal(err)
	}
	ranked := extraction.RankEntities(candidates, src.Source.Text, memory.SearchTokens(note), "")
	if len(ranked) != 32 || ranked[0].Name != "NEXA" || !ranked[0].CoreProject || ranked[0].NearMatch != "NEXO" ||
		ranked[1].Name != "Coyora" || ranked[1].NearMatch != "Koyori" || ranked[0].Mentions != 4 || ranked[1].Mentions != 4 ||
		slices.ContainsFunc(ranked, func(e extraction.EntityCandidate) bool { return e.Name == "NEXO" }) {
		t.Fatalf("unexpected candidates: %+v", ranked)
	}
	in, err := store.Input(t.Context(), job, src)
	if err != nil || !slices.Contains(in.KnownEntities, "Coyora") {
		t.Fatalf("missing organization in grounding: %v %v", in.KnownEntities, err)
	}
	const resolved = "我准备把 NEXA 在 Coyora 的仓库里再开一个发布主库"
	item := b2Item(resolved, note, "plan")
	item["organizations"] = []string{"Coyora"}
	memories := b2Extract(t, s, scope, f, ref, item)
	got := b2Detail(t, s, scope, string(b1MemoryRef(t, memories, resolved).ID))
	b2Equal(t, b2MentionID(t, got, "Coyora", "organization"), string(org))
	b2Equal(t, b2Count(t, s, "SELECT count(*) FROM entity_versions WHERE owner_id=$1 AND name='Koyori'", scope.OwnerID), 0)
}

func TestOrganizeVocabularyCountsActiveMentionsAndExcludesMergedGroups(t *testing.T) {
	s, scope := testStore(t), owner()
	workspaceCommand(t, s, scope, workspace.Command{Type: "addProject", Name: "NEXA"})
	project := b3Entity(t, s, scope, "project", "NEXA", "NEXA")
	b3Entity(t, s, scope, "project", "NEXO")
	merged := b3Entity(t, s, scope, "project", "Separate")
	b2Exec(t, s, "INSERT INTO entity_merges(owner_id,merged_id,kept_id,rule) VALUES($1,$2,$3,1)", scope.OwnerID, merged, project)
	for i := range 2 {
		ref := b3Claim(t, s, scope, b3ClaimSpec{Agents: []string{"manual"}, Text: fmt.Sprintf("发布事项 %d", i), Subject: project, Mentions: []b3Mention{{project, "project"}}})
		if i == 1 {
			b2Exec(t, s, "UPDATE claims SET retired='noise' WHERE owner_id=$1 AND id=$2", scope.OwnerID, ref.ID)
		}
	}
	tx, err := s.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	groups, err := interpstore.GroupCandidatesTx(t.Context(), tx, scope.OwnerID)
	if err != nil {
		t.Fatal(err)
	}
	got := organize.FilterVocabulary(groups)
	if len(got) != 1 || got[0].ID != project || !got[0].Official || got[0].Mentions != 1 {
		t.Fatalf("unexpected vocabulary: %+v", got)
	}
}
