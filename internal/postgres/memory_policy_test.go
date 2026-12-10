package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/claimstore"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/memorypolicy"
)

func TestMemoryPolicyDecayTrustAndSensitivityEnforcement(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	scope := owner()

	// Seed two sources on distinct connectors (normal desk vs private-diary).
	normalSrc := mustIngest(t, s, scope, memory.IngestRequest{
		Connector:       "desk",
		ExternalID:      "policy-normal-1",
		ExternalVersion: "1",
		Title:           "日常对话",
		Text:            "我对花生严重过敏，这是长期事实。",
	})
	privateSrc := mustIngest(t, s, scope, memory.IngestRequest{
		Connector:       "private-diary",
		ExternalID:      "policy-private-1",
		ExternalVersion: "1",
		Title:           "私人日记",
		Text:            "私人医疗体检报告细节。",
	})

	// Create 4 claims: semantic direct, reference reported, AI inferred, and one from private-diary.
	commit := func(src memory.Ref, value, acq, conf string) memory.Ref {
		var ref memory.Ref
		err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
			var e error
			ref, e = s.RememberTx(ctx, tx, scope, claimstore.Statement{
				Text:         value,
				Nature:       "fact",
				Actor:        "user",
				Confirmation: conf,
				Acquisition:  acq,
				Source:       src,
			})
			return e
		})
		if err != nil {
			t.Fatal(err)
		}
		return ref
	}
	semRef := commit(normalSrc.Ref, "对花生严重过敏", "direct", "confirmed")
	refRef := commit(normalSrc.Ref, "某公众号提到本周有咖啡打折", "reported", "adopted")
	infRef := commit(normalSrc.Ref, "AI 推测可能喜欢喝拿铁", "inferred", "adopted")
	privRef := commit(privateSrc.Ref, "体检胆固醇偏高需复查", "direct", "confirmed")

	// Set distinct memory_layers and age every claim to 30 days ago.
	oldAt := time.Now().Add(-30 * 24 * time.Hour)
	for _, item := range []struct {
		id    memory.ID
		layer string
	}{
		{semRef.ID, "semantic"},
		{refRef.ID, "reference"},
		{infRef.ID, "episodic"},
		{privRef.ID, "semantic"},
	} {
		if _, err := s.Pool.Exec(ctx, `UPDATE claim_revisions SET memory_layer=$3 WHERE owner_id=$1 AND claim_id=$2`, string(scope.OwnerID), string(item.id), item.layer); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Pool.Exec(ctx, `INSERT INTO activity(owner_id,record_id,last_effective_use_at,half_life_seconds,stability,reinforcement_limit,pinned)
 VALUES($1,$2,$3,2592000,1,8,false)
 ON CONFLICT (owner_id,record_id) DO UPDATE SET last_effective_use_at=$3,half_life_seconds=2592000,stability=1,pinned=false`, string(scope.OwnerID), string(item.id), oldAt); err != nil {
			t.Fatal(err)
		}
	}

	// Ensure two agents exist: one cloud ("api") and one local ("ollama").
	cloudAgent := workspace.Agent{
		ID:              "api",
		Name:            "Cloud API",
		Channel:         "api",
		Enabled:         true,
		MemoryKinds:     []string{"fact", "preference", "decision", "intention", "plan"},
		IncludeInferred: true,
	}
	localAgent := workspace.Agent{
		ID:              "ollama",
		Name:            "Local Ollama",
		Channel:         "local",
		Enabled:         true,
		MemoryKinds:     []string{"fact", "preference", "decision", "intention", "plan"},
		IncludeInferred: true,
	}
	for _, ag := range []workspace.Agent{cloudAgent, localAgent} {
		for _, rid := range []memory.ID{semRef.ID, refRef.ID, infRef.ID, privRef.ID, normalSrc.Ref.ID, privateSrc.Ref.ID} {
			if _, err := s.Pool.Exec(ctx, `INSERT INTO record_grants(owner_id,record_id,principal_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, string(scope.OwnerID), string(rid), ag.ID); err != nil {
				t.Fatal(err)
			}
		}
	}

	// 1. Save a rule-level policy: semantic=180d, reference=5d, chatMode=strict, sensitiveConnectors=[private-diary].
	pol, err := memorypolicy.Validate(memorypolicy.UpdateInput{
		Decay: memorypolicy.DecayPolicy{
			SemanticHalfLifeDays:  180,
			EpisodicHalfLifeDays:  30,
			ReferenceHalfLifeDays: 5,
			ReinforcementCap:      8,
			ReinforcementStep:     1.1,
		},
		Trust: memorypolicy.TrustPolicy{
			ChatMode:          "strict",
			AutoActionMode:    "strict",
			NoiseCleanupLevel: "standard",
		},
		Sensitivity: memorypolicy.SensitivityPolicy{
			SensitiveConnectors:        []string{"private-diary"},
			AllowTrustedCloudSensitive: false,
			BlockSensitiveWebSearch:    true,
			ModelTrustTiers: map[string]string{
				"api":    "trusted_cloud",
				"ollama": "local",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertMemoryPolicy(ctx, scope, pol, false); err != nil {
		t.Fatal(err)
	}

	// 2. Snapshot reflects exact layer counts, trust counts, connectors, and dynamic heat separation.
	snap, err := s.MemoryPolicySnapshot(ctx, scope)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Layers.Semantic < 2 || snap.Layers.Reference < 1 || snap.Layers.Episodic < 1 {
		t.Fatalf("unexpected layer counts: %+v", snap.Layers)
	}
	if snap.Trust.Inferred < 1 || snap.Trust.Reported < 1 || snap.Trust.Stated < 2 {
		t.Fatalf("unexpected trust counts: %+v", snap.Trust)
	}
	if snap.Heat.Hot < 2 || snap.Heat.Dormant < 1 {
		t.Fatalf("expected 30d semantic claims hot (>60%%) and 30d reference claim dormant (<20%%), got %+v", snap.Heat)
	}

	// 3. Verify ReadMemoriesTx computes dynamic layer half-life & exposure without editing per-record activity rows.
	page, err := s.ListMemories(ctx, scope, workspace.MemoryQuery{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]workspace.Memory{}
	for _, m := range page.Items {
		byID[m.ID] = m
	}
	if byID[string(semRef.ID)].HalfLifeDays != 180 || byID[string(semRef.ID)].Exposure < 0.85 {
		t.Fatalf("semantic memory should reflect 180d half-life (~0.89 at 30d), got %+v", byID[string(semRef.ID)])
	}
	if byID[string(refRef.ID)].HalfLifeDays != 5 || byID[string(refRef.ID)].Exposure > 0.05 {
		t.Fatalf("reference memory should reflect 5d half-life (~0.015 at 30d), got %+v", byID[string(refRef.ID)])
	}

	// 4. Verify UseMemoriesTx enforces strict ChatMode (blocks AI inferred) + Sensitivity firewall (blocks private-diary for cloud, allows for local).
	allIDs := []string{string(semRef.ID), string(refRef.ID), string(infRef.ID), string(privRef.ID)}
	var cloudMems, localMems []workspace.Memory
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var e error
		cloudMems, e = s.UseMemoriesTx(ctx, tx, scope, cloudAgent, nil, allIDs)
		if e != nil {
			return e
		}
		localMems, e = s.UseMemoriesTx(ctx, tx, scope, localAgent, nil, allIDs)
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	hasID := func(ms []workspace.Memory, target memory.ID) bool {
		for _, m := range ms {
			if m.ID == string(target) {
				return true
			}
		}
		return false
	}
	if hasID(cloudMems, infRef.ID) {
		t.Fatalf("strict ChatMode must block unconfirmed AI inferred memory for cloud agent")
	}
	if hasID(cloudMems, privRef.ID) {
		t.Fatalf("sensitivity firewall must block private-diary memory for trusted_cloud agent")
	}
	if !hasID(cloudMems, semRef.ID) {
		t.Fatalf("normal confirmed memory must stay visible to cloud agent")
	}
	if !hasID(localMems, privRef.ID) {
		t.Fatalf("local agent must be allowed to read sensitive private-diary memory")
	}

	// 5. Verify teamToolsStore source search also enforces sensitiveConnectors for cloud vs local agent.
	ts := s.TeamToolsStore()
	cloudScan, err := ts.ScanSourcesForAgent(ctx, scope, cloudAgent, nil, "私人医疗体检报告", "", "", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if cloudScan.TotalMatched != 0 || cloudScan.ByConnector["private-diary"] != 0 {
		t.Fatalf("cloud agent should not see sensitive private-diary source, got %d matches: byConnector=%+v items=%+v", cloudScan.TotalMatched, cloudScan.ByConnector, cloudScan.Items)
	}
	localScan, err := ts.ScanSourcesForAgent(ctx, scope, localAgent, nil, "私人医疗体检报告", "", "", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if localScan.TotalMatched < 1 || localScan.ByConnector["private-diary"] < 1 {
		t.Fatalf("local agent should see sensitive private-diary source, got %+v", localScan)
	}
}
