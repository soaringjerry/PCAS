// Package memorypolicy owns PCAS's rule-level memory governance:
// global forgetting curves by memory layer (semantic/episodic/reference),
// group-level decay overrides, global confidence/trust gates, and
// rule-based sensitivity & model trust-tier privacy boundaries.
package memorypolicy

import (
	"math"
	"slices"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
)

const (
	DefaultSemanticHalfLifeDays  = 180.0
	DefaultEpisodicHalfLifeDays  = 30.0
	DefaultReferenceHalfLifeDays = 7.0
	DefaultReinforcementCap      = 8.0
	DefaultReinforcementStep     = 1.1
)

// GroupDecayOverride applies a custom decay half-life or permanent pin to every
// memory belonging to one memory group key.
type GroupDecayOverride struct {
	GroupKey     string  `json:"groupKey"`
	GroupName    string  `json:"groupName,omitempty"`
	HalfLifeDays float64 `json:"halfLifeDays"`
	Pinned       bool    `json:"pinned,omitempty"`
}

// DecayPolicy governs global Ebbinghaus forgetting curves by memory layer.
type DecayPolicy struct {
	SemanticHalfLifeDays  float64              `json:"semanticHalfLifeDays"`
	EpisodicHalfLifeDays  float64              `json:"episodicHalfLifeDays"`
	ReferenceHalfLifeDays float64              `json:"referenceHalfLifeDays"`
	ReinforcementCap      float64              `json:"reinforcementCap"`
	ReinforcementStep     float64              `json:"reinforcementStep"`
	GroupOverrides        []GroupDecayOverride `json:"groupOverrides"`
}

// TrustPolicy governs global confidence gates for conversational recall and
// background autonomous actions.
type TrustPolicy struct {
	// ChatMode: "strict" (human stated/confirmed only), "balanced" (all with trust labels), "open".
	ChatMode string `json:"chatMode"`
	// AutoActionMode: "strict" (direct/confirmed only for auto tasks/tidy), "balanced".
	AutoActionMode string `json:"autoActionMode"`
	// NoiseCleanupLevel: "conservative", "standard", "aggressive".
	NoiseCleanupLevel string `json:"noiseCleanupLevel"`
}

// SensitivityPolicy governs rule-based privacy boundaries across groups,
// source connectors, and model trust circles.
type SensitivityPolicy struct {
	DrawerThresholds           DrawerThresholds  `json:"drawerThresholds,omitempty"`
	SensitiveGroups            []string          `json:"sensitiveGroups"`
	SensitiveConnectors        []string          `json:"sensitiveConnectors"`
	AllowTrustedCloudSensitive bool              `json:"allowTrustedCloudSensitive"`
	BlockSensitiveWebSearch    bool              `json:"blockSensitiveWebSearch"`
	ModelTrustTiers            map[string]string `json:"modelTrustTiers"`
}

// Policy is the complete owner-scoped rule-based memory policy.
type Policy struct {
	Decay       DecayPolicy       `json:"decay"`
	Trust       TrustPolicy       `json:"trust"`
	Sensitivity SensitivityPolicy `json:"sensitivity"`
	UpdatedAt   *time.Time        `json:"updatedAt,omitempty"`
}

// UpdateInput is the validated request payload for PUT /v1/workspace/memory-policy.
type UpdateInput struct {
	Decay       DecayPolicy       `json:"decay"`
	Trust       TrustPolicy       `json:"trust"`
	Sensitivity SensitivityPolicy `json:"sensitivity"`
	SyncAgents  bool              `json:"syncAgents,omitempty"`
}

// HeatSample is one compact anonymized memory record used to compute real-time
// heat distributions and live slider simulations in the UI.
type HeatSample struct {
	Layer              string   `json:"layer"`
	AgeDays            float64  `json:"ageDays"`
	Stability          float64  `json:"stability"`
	Pinned             bool     `json:"pinned,omitempty"`
	CustomHalfLifeDays float64  `json:"customHalfLifeDays,omitempty"`
	GroupKeys          []string `json:"groupKeys,omitempty"`
}

// HeatBucket summarizes how many memories fall into each temperature tier.
type HeatBucket struct {
	Total   int `json:"total"`
	Hot     int `json:"hot"`
	Fading  int `json:"fading"`
	Dormant int `json:"dormant"`
	Pinned  int `json:"pinned"`
}

// TrustCounts summarizes how many current memories sit in each trust band.
type TrustCounts struct {
	Stated    int `json:"stated"`
	Tentative int `json:"tentative"`
	Reported  int `json:"reported"`
	Inferred  int `json:"inferred"`
}

// LayerCounts summarizes how many current memories sit in each memory layer.
type LayerCounts struct {
	Semantic  int `json:"semantic"`
	Episodic  int `json:"episodic"`
	Reference int `json:"reference"`
}

// GroupOption is one selectable memory group for sensitivity/decay rules.
type GroupOption struct {
	Key   string `json:"key"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// ConnectorOption is one selectable source connector for sensitivity rules.
type ConnectorOption struct {
	Connector string `json:"connector"`
	Count     int    `json:"count"`
}

// SnapshotResponse bundles the owner's active memory policy with live bank stats.
type SnapshotResponse struct {
	DrawerCounts     map[string]int    `json:"drawerCounts"`
	DrawerThresholds DrawerThresholds  `json:"drawerThresholds"`
	Policy           Policy            `json:"policy"`
	Heat             HeatBucket        `json:"heat"`
	Layers           LayerCounts       `json:"layers"`
	Trust            TrustCounts       `json:"trust"`
	Samples          []HeatSample      `json:"samples"`
	SampleScale      float64           `json:"sampleScale"`
	Groups           []GroupOption     `json:"groups"`
	Connectors       []ConnectorOption `json:"connectors"`
	ExcludedThings   int               `json:"excludedThings"`
	ExcludedMemories int               `json:"excludedMemories"`
}

// DefaultPolicy returns PCAS's balanced rule defaults.
func DefaultPolicy() Policy {
	return Policy{
		Decay: DecayPolicy{
			SemanticHalfLifeDays:  DefaultSemanticHalfLifeDays,
			EpisodicHalfLifeDays:  DefaultEpisodicHalfLifeDays,
			ReferenceHalfLifeDays: DefaultReferenceHalfLifeDays,
			ReinforcementCap:      DefaultReinforcementCap,
			ReinforcementStep:     DefaultReinforcementStep,
			GroupOverrides:        []GroupDecayOverride{},
		},
		Trust: TrustPolicy{
			ChatMode:          "balanced",
			AutoActionMode:    "strict",
			NoiseCleanupLevel: "standard",
		},
		Sensitivity: SensitivityPolicy{
			DrawerThresholds:           DefaultDrawerThresholds(),
			SensitiveGroups:            []string{},
			SensitiveConnectors:        []string{},
			AllowTrustedCloudSensitive: false,
			BlockSensitiveWebSearch:    true,
			ModelTrustTiers:            map[string]string{},
		},
	}
}

// Normalize fills missing/zero fields with safe defaults while preserving valid values.
func Normalize(in Policy) Policy {
	def := DefaultPolicy()
	out := in

	if out.Decay.SemanticHalfLifeDays <= 0 {
		out.Decay.SemanticHalfLifeDays = def.Decay.SemanticHalfLifeDays
	}
	if out.Decay.EpisodicHalfLifeDays <= 0 {
		out.Decay.EpisodicHalfLifeDays = def.Decay.EpisodicHalfLifeDays
	}
	if out.Decay.ReferenceHalfLifeDays <= 0 {
		out.Decay.ReferenceHalfLifeDays = def.Decay.ReferenceHalfLifeDays
	}
	if out.Decay.ReinforcementCap <= 0 {
		out.Decay.ReinforcementCap = def.Decay.ReinforcementCap
	}
	if out.Decay.ReinforcementStep <= 0 {
		out.Decay.ReinforcementStep = def.Decay.ReinforcementStep
	}
	if out.Decay.GroupOverrides == nil {
		out.Decay.GroupOverrides = []GroupDecayOverride{}
	}

	switch out.Trust.ChatMode {
	case "strict", "balanced", "open":
	default:
		out.Trust.ChatMode = def.Trust.ChatMode
	}
	switch out.Trust.AutoActionMode {
	case "strict", "balanced":
	default:
		out.Trust.AutoActionMode = def.Trust.AutoActionMode
	}
	switch out.Trust.NoiseCleanupLevel {
	case "conservative", "standard", "aggressive":
	default:
		out.Trust.NoiseCleanupLevel = def.Trust.NoiseCleanupLevel
	}

	if !out.Sensitivity.DrawerThresholds.valid() {
		out.Sensitivity.DrawerThresholds = DefaultDrawerThresholds()
	}
	if out.Sensitivity.SensitiveGroups == nil {
		out.Sensitivity.SensitiveGroups = []string{}
	}
	if out.Sensitivity.SensitiveConnectors == nil {
		out.Sensitivity.SensitiveConnectors = []string{}
	}
	if out.Sensitivity.ModelTrustTiers == nil {
		out.Sensitivity.ModelTrustTiers = map[string]string{}
	}
	return out
}

// Validate checks bounds and sanitizes an incoming memory policy update.
func Validate(in UpdateInput) (Policy, error) {
	if t := in.Sensitivity.DrawerThresholds; t != (DrawerThresholds{}) && !t.valid() {
		return Policy{}, memory.ErrInvalid
	}
	p := Normalize(Policy{
		Decay:       in.Decay,
		Trust:       in.Trust,
		Sensitivity: in.Sensitivity,
	})

	for _, days := range []float64{
		p.Decay.SemanticHalfLifeDays,
		p.Decay.EpisodicHalfLifeDays,
		p.Decay.ReferenceHalfLifeDays,
	} {
		if math.IsNaN(days) || math.IsInf(days, 0) || days < 1 || days > 3650 {
			return Policy{}, memory.ErrInvalid
		}
	}
	if math.IsNaN(p.Decay.ReinforcementCap) || math.IsInf(p.Decay.ReinforcementCap, 0) || p.Decay.ReinforcementCap < 1 || p.Decay.ReinforcementCap > 100 {
		return Policy{}, memory.ErrInvalid
	}
	if math.IsNaN(p.Decay.ReinforcementStep) || math.IsInf(p.Decay.ReinforcementStep, 0) || p.Decay.ReinforcementStep < 1.01 || p.Decay.ReinforcementStep > 2.0 {
		return Policy{}, memory.ErrInvalid
	}

	if len(p.Decay.GroupOverrides) > 64 {
		return Policy{}, memory.ErrInvalid
	}
	seenOverride := map[string]bool{}
	cleanOverrides := make([]GroupDecayOverride, 0, len(p.Decay.GroupOverrides))
	for _, ov := range p.Decay.GroupOverrides {
		key := strings.TrimSpace(ov.GroupKey)
		if key == "" || len(key) > 120 || seenOverride[key] {
			continue
		}
		if !ov.Pinned && (math.IsNaN(ov.HalfLifeDays) || math.IsInf(ov.HalfLifeDays, 0) || ov.HalfLifeDays < 1 || ov.HalfLifeDays > 3650) {
			return Policy{}, memory.ErrInvalid
		}
		if ov.Pinned && ov.HalfLifeDays <= 0 {
			ov.HalfLifeDays = DefaultSemanticHalfLifeDays
		}
		seenOverride[key] = true
		cleanOverrides = append(cleanOverrides, GroupDecayOverride{
			GroupKey:     key,
			GroupName:    strings.TrimSpace(ov.GroupName),
			HalfLifeDays: ov.HalfLifeDays,
			Pinned:       ov.Pinned,
		})
	}
	p.Decay.GroupOverrides = cleanOverrides

	if in.Trust.ChatMode != "" && in.Trust.ChatMode != "strict" && in.Trust.ChatMode != "balanced" && in.Trust.ChatMode != "open" {
		return Policy{}, memory.ErrInvalid
	}
	if in.Trust.AutoActionMode != "" && in.Trust.AutoActionMode != "strict" && in.Trust.AutoActionMode != "balanced" {
		return Policy{}, memory.ErrInvalid
	}
	if in.Trust.NoiseCleanupLevel != "" && in.Trust.NoiseCleanupLevel != "conservative" && in.Trust.NoiseCleanupLevel != "standard" && in.Trust.NoiseCleanupLevel != "aggressive" {
		return Policy{}, memory.ErrInvalid
	}

	p.Sensitivity.SensitiveGroups = cleanStringList(p.Sensitivity.SensitiveGroups, 64, 120)
	p.Sensitivity.SensitiveConnectors = cleanStringList(p.Sensitivity.SensitiveConnectors, 64, 80)

	cleanTiers := make(map[string]string, len(p.Sensitivity.ModelTrustTiers))
	for agentID, tier := range p.Sensitivity.ModelTrustTiers {
		id := strings.TrimSpace(agentID)
		t := strings.TrimSpace(tier)
		if id == "" || len(id) > 80 {
			continue
		}
		if t != "local" && t != "trusted_cloud" && t != "restricted" {
			return Policy{}, memory.ErrInvalid
		}
		cleanTiers[id] = t
	}
	p.Sensitivity.ModelTrustTiers = cleanTiers
	return p, nil
}

func cleanStringList(items []string, maxItems, maxLen int) []string {
	seen := map[string]bool{}
	out := make([]string, 0, min(len(items), maxItems))
	for _, raw := range items {
		s := strings.TrimSpace(raw)
		if s == "" || len(s) > maxLen || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
		if len(out) >= maxItems {
			break
		}
	}
	return out
}

// LayerHalfLifeDays returns the policy's default half-life in days for a memory_layer.
func (p Policy) LayerHalfLifeDays(layer string) float64 {
	norm := Normalize(p)
	switch strings.TrimSpace(strings.ToLower(layer)) {
	case "episodic":
		return norm.Decay.EpisodicHalfLifeDays
	case "reference":
		return norm.Decay.ReferenceHalfLifeDays
	default:
		return norm.Decay.SemanticHalfLifeDays
	}
}

// EffectiveHalfLife computes the effective half-life (days) and pin state for a
// memory given its layer, optional per-record override, and group keys.
func (p Policy) EffectiveHalfLife(layer string, customHalfLifeDays float64, pinned bool, groupKeys []string) (days float64, isPinned bool) {
	if pinned {
		return p.LayerHalfLifeDays(layer), true
	}
	// Per-record explicit override wins over global layer defaults.
	if customHalfLifeDays > 0 {
		return customHalfLifeDays, false
	}
	// Group-level rule overrides win over layer defaults (strongest/longest wins when in multiple groups).
	if len(p.Decay.GroupOverrides) > 0 && len(groupKeys) > 0 {
		bestDays := 0.0
		for _, ov := range p.Decay.GroupOverrides {
			if slices.Contains(groupKeys, ov.GroupKey) {
				if ov.Pinned {
					return p.LayerHalfLifeDays(layer), true
				}
				if ov.HalfLifeDays > bestDays {
					bestDays = ov.HalfLifeDays
				}
			}
		}
		if bestDays > 0 {
			return bestDays, false
		}
	}
	return p.LayerHalfLifeDays(layer), false
}

// Exposure calculates the Ebbinghaus decay priority in [0, 1].
func Exposure(ageDays, halfLifeDays, stability float64, pinned bool) float64 {
	if pinned {
		return 1.0
	}
	if ageDays <= 0 {
		return 1.0
	}
	if halfLifeDays <= 0 {
		halfLifeDays = DefaultEpisodicHalfLifeDays
	}
	if stability <= 0 {
		stability = 1.0
	}
	return math.Exp2(-ageDays / (halfLifeDays * stability))
}

// ComputeHeat computes hot (>60%), fading (20–60%), dormant (<20%), and pinned counts.
func ComputeHeat(p Policy, samples []HeatSample) HeatBucket {
	out := HeatBucket{Total: len(samples)}
	capLimit := Normalize(p).Decay.ReinforcementCap
	for _, s := range samples {
		days, pinned := p.EffectiveHalfLife(s.Layer, s.CustomHalfLifeDays, s.Pinned, s.GroupKeys)
		if pinned {
			out.Pinned++
			continue
		}
		stab := s.Stability
		if stab <= 0 {
			stab = 1
		}
		if capLimit > 0 && stab > capLimit {
			stab = capLimit
		}
		exp := Exposure(s.AgeDays, days, stab, false)
		switch {
		case exp >= 0.60:
			out.Hot++
		case exp >= 0.20:
			out.Fading++
		default:
			out.Dormant++
		}
	}
	return out
}

// ResolveModelTrustTier resolves the privacy trust circle for an agent/model ID.
func (p Policy) ResolveModelTrustTier(agentID, channel string, isLocal bool) string {
	if tier, ok := p.Sensitivity.ModelTrustTiers[agentID]; ok && tier != "" {
		return tier
	}
	if isLocal || strings.EqualFold(channel, "local") {
		return "local"
	}
	if strings.EqualFold(channel, "manual") || strings.EqualFold(channel, "external") {
		return "restricted"
	}
	return "trusted_cloud"
}

// CanReadSensitive reports whether a model trust circle may read memories marked sensitive.
func (p Policy) CanReadSensitive(tier string) bool {
	switch tier {
	case "local":
		return true
	case "trusted_cloud":
		return p.Sensitivity.AllowTrustedCloudSensitive
	default:
		return false
	}
}

// HasSensitivityRules reports whether any group or connector sensitivity redlines are configured.
func (p Policy) HasSensitivityRules() bool {
	return len(p.Sensitivity.SensitiveGroups) > 0 || len(p.Sensitivity.SensitiveConnectors) > 0
}

// IsSensitiveMemory checks if a memory hits any configured sensitive group or connector rule.
func (p Policy) IsSensitiveMemory(groupKeys, connectors []string) bool {
	if !p.HasSensitivityRules() {
		return false
	}
	for _, gk := range groupKeys {
		if slices.Contains(p.Sensitivity.SensitiveGroups, gk) {
			return true
		}
	}
	for _, c := range connectors {
		if slices.Contains(p.Sensitivity.SensitiveConnectors, c) {
			return true
		}
	}
	return false
}

// TrustAllowedForChat reports whether a memory with the given acquisition/confirmation
// passes the owner's global ChatMode trust gate.
func (p Policy) TrustAllowedForChat(acquisition, confirmation string) bool {
	mode := Normalize(p).Trust.ChatMode
	if mode == "strict" {
		if confirmation == "confirmed" {
			return true
		}
		return acquisition == "direct"
	}
	return true
}
