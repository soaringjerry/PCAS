package memorypolicy

import (
	"math"
	"testing"
)

func TestMemoryPolicyDefaultsAndValidation(t *testing.T) {
	def := DefaultPolicy()
	if def.Decay.SemanticHalfLifeDays != 180 || def.Decay.EpisodicHalfLifeDays != 30 || def.Decay.ReferenceHalfLifeDays != 7 {
		t.Fatalf("unexpected default half-lives: %+v", def.Decay)
	}
	if def.Trust.ChatMode != "balanced" || def.Trust.AutoActionMode != "strict" {
		t.Fatalf("unexpected default trust modes: %+v", def.Trust)
	}
	if !def.Sensitivity.BlockSensitiveWebSearch || def.Sensitivity.AllowTrustedCloudSensitive {
		t.Fatalf("unexpected default sensitivity flags: %+v", def.Sensitivity)
	}

	valid, err := Validate(UpdateInput{
		Decay: DecayPolicy{
			SemanticHalfLifeDays:  365,
			EpisodicHalfLifeDays:  21,
			ReferenceHalfLifeDays: 5,
			ReinforcementCap:      12,
			ReinforcementStep:     1.2,
			GroupOverrides: []GroupDecayOverride{
				{GroupKey: "entity:health", GroupName: "健康", Pinned: true},
				{GroupKey: "entity:health", GroupName: "健康", HalfLifeDays: 10}, // duplicate deduped
			},
		},
		Trust: TrustPolicy{
			ChatMode:          "strict",
			AutoActionMode:    "strict",
			NoiseCleanupLevel: "aggressive",
		},
		Sensitivity: SensitivityPolicy{
			SensitiveGroups:            []string{"entity:finance", "entity:finance"},
			SensitiveConnectors:        []string{"gmail"},
			AllowTrustedCloudSensitive: false,
			BlockSensitiveWebSearch:    true,
			ModelTrustTiers:            map[string]string{"ollama": "local", "chatgpt": "trusted_cloud"},
		},
	})
	if err != nil {
		t.Fatalf("expected valid update, got err=%v", err)
	}
	if len(valid.Decay.GroupOverrides) != 1 || !valid.Decay.GroupOverrides[0].Pinned {
		t.Fatalf("expected deduplicated pinned override, got %+v", valid.Decay.GroupOverrides)
	}
	if len(valid.Sensitivity.SensitiveGroups) != 1 {
		t.Fatalf("expected deduplicated sensitive groups, got %+v", valid.Sensitivity.SensitiveGroups)
	}

	// Out-of-bounds half-life rejected.
	if _, err := Validate(UpdateInput{
		Decay: DecayPolicy{SemanticHalfLifeDays: 9999},
	}); err == nil {
		t.Fatalf("expected invalid half-life error")
	}
	// Invalid trust tier rejected.
	if _, err := Validate(UpdateInput{
		Sensitivity: SensitivityPolicy{ModelTrustTiers: map[string]string{"api": "godmode"}},
	}); err == nil {
		t.Fatalf("expected invalid model trust tier error")
	}
}

func TestMemoryPolicyDecayHeatAndPrivacyBoundaries(t *testing.T) {
	p := DefaultPolicy()
	p.Decay.SemanticHalfLifeDays = 180
	p.Decay.EpisodicHalfLifeDays = 30
	p.Decay.ReferenceHalfLifeDays = 7
	p.Decay.GroupOverrides = []GroupDecayOverride{
		{GroupKey: "entity:vip", Pinned: true},
	}

	// Same 20-day age: semantic is hot (~0.92), episodic is hot (~0.63), reference is dormant (~0.13).
	semExp := Exposure(20, p.LayerHalfLifeDays("semantic"), 1, false)
	refExp := Exposure(20, p.LayerHalfLifeDays("reference"), 1, false)
	if semExp < 0.90 || refExp > 0.20 {
		t.Fatalf("unexpected decay separation: sem=%.3f ref=%.3f", semExp, refExp)
	}
	if math.Abs(Exposure(30, 30, 1, false)-0.5) > 0.001 {
		t.Fatalf("half-life at t=H must equal 0.5")
	}

	heat := ComputeHeat(p, []HeatSample{
		{Layer: "semantic", AgeDays: 20, Stability: 1},
		{Layer: "episodic", AgeDays: 35, Stability: 1},
		{Layer: "reference", AgeDays: 20, Stability: 1},
		{Layer: "episodic", AgeDays: 400, Stability: 1, GroupKeys: []string{"entity:vip"}},
	})
	if heat.Hot != 1 || heat.Fading != 1 || heat.Dormant != 1 || heat.Pinned != 1 {
		t.Fatalf("unexpected heat buckets: %+v", heat)
	}

	// Sensitivity & trust circles.
	p.Sensitivity.SensitiveGroups = []string{"entity:medical"}
	p.Sensitivity.SensitiveConnectors = []string{"private-folder"}
	if !p.IsSensitiveMemory([]string{"entity:medical"}, nil) {
		t.Fatalf("expected sensitive group hit")
	}
	if !p.IsSensitiveMemory(nil, []string{"private-folder"}) {
		t.Fatalf("expected sensitive connector hit")
	}
	if !p.CanReadSensitive("local") || p.CanReadSensitive("trusted_cloud") || p.CanReadSensitive("restricted") {
		t.Fatalf("default sensitivity must allow local only")
	}
	p.Sensitivity.AllowTrustedCloudSensitive = true
	if !p.CanReadSensitive("trusted_cloud") || p.CanReadSensitive("restricted") {
		t.Fatalf("trusted_cloud opt-in must still block restricted external agents")
	}

	// Trust gate.
	p.Trust.ChatMode = "strict"
	if p.TrustAllowedForChat("inferred", "adopted") {
		t.Fatalf("strict mode must block unconfirmed AI inferences")
	}
	if !p.TrustAllowedForChat("inferred", "confirmed") {
		t.Fatalf("strict mode must allow user-confirmed claims")
	}
	if !p.TrustAllowedForChat("direct", "adopted") {
		t.Fatalf("strict mode must allow direct user statements")
	}
}
