package statestore

import (
	"context"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/workspace/memorypolicy"
)

const maxPolicyHeatSamples = 1500

// MemoryPolicySnapshot reads the owner's saved memory policy together with live
// memory-bank heat, layer, trust, group, connector, and exclusion statistics.
func (s *State) MemoryPolicySnapshot(ctx context.Context, scope memory.Scope) (memorypolicy.SnapshotResponse, error) {
	out := memorypolicy.SnapshotResponse{
		Policy:      memorypolicy.DefaultPolicy(),
		Samples:     []memorypolicy.HeatSample{},
		SampleScale: 1,
		Groups:      []memorypolicy.GroupOption{},
		Connectors:  []memorypolicy.ConnectorOption{},
	}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	owner := string(scope.OwnerID)

	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		pol, _, err := memoryread.ReadMemoryPolicyTx(ctx, tx, scope.OwnerID)
		if err != nil {
			return err
		}
		out.Policy = pol
		out.DrawerThresholds = pol.Sensitivity.DrawerThresholds
		out.DrawerCounts = map[string]int{"public": 0, "work": 0, "private": 0, "vault": 0}
		counts, err := tx.Query(ctx, "SELECT privacy_drawer,count(*) FROM owner_memory_records WHERE owner_id=$1 AND state='active' GROUP BY privacy_drawer", owner)
		if err != nil {
			return err
		}
		for counts.Next() {
			var drawer string
			var n int
			if err := counts.Scan(&drawer, &n); err != nil {
				counts.Close()
				return err
			}
			out.DrawerCounts[drawer] = n
		}
		if err := counts.Err(); err != nil {
			return err
		}

		// Check whether status_current_members and claim_revisions.memory_layer exist.
		var hasLayer, hasMembers bool
		if err := tx.QueryRow(ctx, `SELECT
 EXISTS(SELECT 1 FROM pg_attribute a JOIN pg_class c ON c.oid=a.attrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=current_schema() AND c.relname='claim_revisions' AND a.attname='memory_layer' AND NOT a.attisdropped),
 to_regclass('status_current_members') IS NOT NULL`).Scan(&hasLayer, &hasMembers); err != nil {
			return err
		}

		layerExpr := "'semantic'"
		if hasLayer {
			layerExpr = "coalesce(c.memory_layer,'semantic')"
		}
		groupExpr := "'{}'::text[]"
		if hasMembers {
			groupExpr = `coalesce((SELECT array_agg(DISTINCT sm.key) FROM status_current_members sm WHERE sm.owner_id=r.owner_id AND sm.claim_id=r.id), '{}'::text[])`
		}

		// 1. Scan all current active claims for exact layer, trust, and heat calculations.
		rows, err := tx.Query(ctx, `WITH applicable AS MATERIALIZED (
 SELECT claim_id, version FROM applicable_claim_versions($1, now(), now())
)
SELECT `+layerExpr+`,
 c.acquisition,
 c.confirmation,
 coalesce(to_jsonb(c)->>'modality',''),
 coalesce(a.last_effective_use_at, rv.expressed_at, r.created_at),
 coalesce(a.stability, 1),
 coalesce(a.half_life_seconds, 0),
 coalesce(a.pinned, false),
 `+groupExpr+`
FROM owner_memory_records r
JOIN applicable av ON av.claim_id = r.id
JOIN claim_revisions c ON (c.owner_id, c.claim_id, c.version) = (r.owner_id, r.id, av.version)
JOIN record_versions rv ON (rv.owner_id, rv.record_id, rv.version) = (c.owner_id, c.claim_id, c.version)
LEFT JOIN activity a ON (a.owner_id, a.record_id) = (r.owner_id, r.id)
WHERE r.owner_id = $1 AND r.state = 'active' AND `+memoryread.CurrentMemorySQL("r.owner_id", "r.id")+`
  AND claim_source_is_current($1, c.claim_id, c.version, now())`, owner)
		if err != nil {
			return err
		}
		now := time.Now()
		allSamples := make([]memorypolicy.HeatSample, 0, 512)
		for rows.Next() {
			var layer, acq, conf, modality string
			var lastUsed time.Time
			var stability, halfLifeSec float64
			var pinned bool
			var groups []string
			if err := rows.Scan(&layer, &acq, &conf, &modality, &lastUsed, &stability, &halfLifeSec, &pinned, &groups); err != nil {
				rows.Close()
				return err
			}
			switch layer {
			case "episodic":
				out.Layers.Episodic++
			case "reference":
				out.Layers.Reference++
			default:
				layer = "semantic"
				out.Layers.Semantic++
			}
			switch {
			case conf == "confirmed":
				out.Trust.Stated++
			case acq == "inferred":
				out.Trust.Inferred++
			case acq == "reported":
				out.Trust.Reported++
			case modality == "tentative" || modality == "hypothetical":
				out.Trust.Tentative++
			default:
				out.Trust.Stated++
			}
			ageDays := math.Max(0, now.Sub(lastUsed).Hours()/24.0)
			// Only treat half_life_seconds as an explicit per-record override when it
			// differs from the stock 30-day default (2592000s) and is > 0.
			customDays := 0.0
			if halfLifeSec > 0 && math.Abs(halfLifeSec-2592000) > 60 {
				customDays = halfLifeSec / 86400.0
			}
			allSamples = append(allSamples, memorypolicy.HeatSample{
				Layer:              layer,
				AgeDays:            math.Round(ageDays*10) / 10,
				Stability:          math.Round(stability*100) / 100,
				Pinned:             pinned,
				CustomHalfLifeDays: math.Round(customDays*10) / 10,
				GroupKeys:          groups,
			})
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()

		// Exact heat computed over 100% of active memories.
		out.Heat = memorypolicy.ComputeHeat(pol, allSamples)

		// Uniformly downsample samples for instant client-side slider simulation if > maxPolicyHeatSamples.
		if len(allSamples) <= maxPolicyHeatSamples {
			out.Samples = allSamples
			out.SampleScale = 1
		} else {
			step := float64(len(allSamples)) / float64(maxPolicyHeatSamples)
			sampled := make([]memorypolicy.HeatSample, 0, maxPolicyHeatSamples)
			for i := 0; i < maxPolicyHeatSamples; i++ {
				idx := int(float64(i) * step)
				if idx >= len(allSamples) {
					idx = len(allSamples) - 1
				}
				sampled = append(sampled, allSamples[idx])
			}
			out.Samples = sampled
			out.SampleScale = float64(len(allSamples)) / float64(len(sampled))
		}

		// 2. Top memory groups for rule selection.
		if hasMembers {
			gRows, err := tx.Query(ctx, `SELECT key, kind, name, count(*)::int AS cnt
 FROM status_current_members
 WHERE owner_id = $1
 GROUP BY key, kind, name
 ORDER BY cnt DESC, name ASC
 LIMIT 60`, owner)
			if err != nil {
				return err
			}
			for gRows.Next() {
				var g memorypolicy.GroupOption
				if err := gRows.Scan(&g.Key, &g.Kind, &g.Name, &g.Count); err != nil {
					gRows.Close()
					return err
				}
				out.Groups = append(out.Groups, g)
			}
			if err := gRows.Err(); err != nil {
				gRows.Close()
				return err
			}
			gRows.Close()
		}

		// 3. Active source connectors for sensitive channel selection.
		cRows, err := tx.Query(ctx, `SELECT s.connector, count(*)::int AS cnt
 FROM owner_memory_records r
 JOIN sources s ON (s.owner_id, s.id) = (r.owner_id, r.id)
 WHERE r.owner_id = $1 AND r.kind = 'source' AND r.state = 'active'
   AND s.connector NOT IN ('actions', 'corrections')
 GROUP BY s.connector
 ORDER BY cnt DESC, s.connector ASC
 LIMIT 30`, owner)
		if err != nil {
			return err
		}
		for cRows.Next() {
			var c memorypolicy.ConnectorOption
			if err := cRows.Scan(&c.Connector, &c.Count); err != nil {
				cRows.Close()
				return err
			}
			out.Connectors = append(out.Connectors, c)
		}
		if err := cRows.Err(); err != nil {
			cRows.Close()
			return err
		}
		cRows.Close()

		// 4. Local per-thing exclusions summary.
		if err := tx.QueryRow(ctx, `SELECT count(DISTINCT thing_id)::int, count(*)::int
 FROM context_exclusions WHERE owner_id = $1`, owner).Scan(&out.ExcludedThings, &out.ExcludedMemories); err != nil {
			return err
		}

		return nil
	})
	return out, err
}

// UpsertMemoryPolicy saves the owner's validated rule-level memory policy and,
// when syncAgents is true, aligns workspace_agents includeInferred with ChatMode.
func (s *State) UpsertMemoryPolicy(ctx context.Context, scope memory.Scope, pol memorypolicy.Policy, syncAgents bool) error {
	if err := kernel.RequireOwner(scope); err != nil {
		return err
	}
	owner := string(scope.OwnerID)
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO owner_memory_policy(owner_id, decay_json, trust_json, sensitivity_json, updated_at)
 VALUES($1, $2::jsonb, $3::jsonb, $4::jsonb, clock_timestamp())
 ON CONFLICT (owner_id) DO UPDATE SET
  decay_json = EXCLUDED.decay_json,
  trust_json = EXCLUDED.trust_json,
  sensitivity_json = EXCLUDED.sensitivity_json,
  updated_at = clock_timestamp()`,
			owner, kernel.JSON(pol.Decay), kernel.JSON(pol.Trust), kernel.JSON(pol.Sensitivity))
		if err != nil {
			return err
		}
		if syncAgents {
			includeInferred := pol.Trust.ChatMode != "strict"
			if _, err := tx.Exec(ctx, `UPDATE workspace_agents
 SET document = jsonb_set(document, '{includeInferred}', to_jsonb($2::boolean), true)
 WHERE owner_id = $1 AND coalesce(document->>'channel', '') <> 'manual'`, owner, includeInferred); err != nil {
				return err
			}
		}
		return nil
	})
}
