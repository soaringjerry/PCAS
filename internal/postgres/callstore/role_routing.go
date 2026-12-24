package callstore

import (
	"context"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
)

func baseRoleKeyForRequest(r modelcall.Request) string {
	fn := strings.ToLower(strings.TrimSpace(r.Function))
	stage := strings.ToLower(strings.TrimSpace(r.Stage))
	// Explicit specialist consultation stages (e.g. "specialist:archivist",
	// "specialist:scout", "specialist:butler", "specialist:shop:<uuid>") always
	// route under the consulted role's profile, tier, and cache stickiness.
	if strings.HasPrefix(stage, "specialist:") {
		if target := strings.TrimSpace(strings.TrimPrefix(stage, "specialist:")); target != "" {
			return target
		}
	}
	if stage == "selfcheck" || strings.HasPrefix(stage, "selfcheck:") || stage == "audit" {
		return "auditor"
	}
	if stage == "reader" || strings.HasPrefix(stage, "reader:") {
		return "archivist"
	}
	switch fn {
	case "secretary":
		return "secretary"
	case "deputy":
		return "deputy"
	case "audit", "selfcheck", "verify":
		return "auditor"
	case "scout", "connector", "search", "curiosity":
		return "scout"
	case "butler", "sensor", "habit":
		return "butler"
	case "organize", "extract", "extraction", "compare", "handover", "datereview", "memory", "graph_weave", "graph_detective", "persona", "dream_review":
		return "archivist"
	default:
		return "archivist"
	}
}

// RoleRouting looks up the calling role's saved routing preference (preferred_provider,
// preferred_tier) and its most recently used healthy provider for prompt-cache stickiness.
// It fails open on transient DB errors or pre-069 schemas so routing never blocks execution.
func (a Journal) RoleRouting(ctx context.Context, request modelcall.Request) modelcall.RoleRoutingHint {
	baseKey := baseRoleKeyForRequest(request)
	hint := modelcall.RoleRoutingHint{RoleKey: baseKey}
	if a.Store == nil || a.Store.Pool == nil || !request.OwnerID.Valid() {
		return hint
	}

	qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	owner := string(request.OwnerID)
	shopKey := ""
	if p, ok := request.Policy.(InteractiveCallPolicy); ok && memory.ID(p.ThingID).Valid() && (baseKey == "deputy" || baseKey == "secretary") {
		var projectID string
		err := a.Store.Pool.QueryRow(qCtx, `SELECT CASE WHEN kind='project' THEN id::text ELSE coalesce(project_id::text,'') END
 FROM work_items WHERE owner_id=$1 AND id=$2::uuid`, owner, p.ThingID).Scan(&projectID)
		if err == nil && memory.ID(projectID).Valid() {
			shopKey = "shop:" + projectID
		}
	}

	// Read explicit role_profiles overrides for shopKey (if any) and baseKey.
	keys := []string{baseKey}
	if shopKey != "" {
		keys = append(keys, shopKey)
	}
	var baseProv, baseTier, shopProv, shopTier string
	rows, err := a.Store.Pool.Query(qCtx, `SELECT role_key, preferred_provider, preferred_tier
 FROM role_profiles WHERE owner_id=$1 AND role_key = ANY($2::text[])`, owner, keys)
	if err == nil {
		for rows.Next() {
			var k, prov, tier string
			if scanErr := rows.Scan(&k, &prov, &tier); scanErr != nil {
				continue
			}
			prov = strings.TrimSpace(prov)
			tier = strings.TrimSpace(tier)
			if k == shopKey {
				shopProv, shopTier = prov, tier
			} else if k == baseKey {
				baseProv, baseTier = prov, tier
			}
		}
		rows.Close()
	}

	// Effective role key: project-scoped deputy runs stick per shop so each project
	// retains its own warm prompt-cache provider; shop overrides take precedence.
	effectiveKey := baseKey
	if shopKey != "" && (baseKey == "deputy" || shopProv != "" || shopTier != "") {
		effectiveKey = shopKey
	}
	hint.RoleKey = effectiveKey

	if shopProv != "" {
		hint.PreferredProvider = shopProv
	} else {
		hint.PreferredProvider = baseProv
	}
	if shopTier != "" {
		hint.PreferredTier = shopTier
	} else {
		hint.PreferredTier = baseTier
	}

	if request.IsSelfcheck() && request.ExecutionID.Valid() {
		root := request.RootExecutionID
		if !root.Valid() {
			root = request.ExecutionID
		}
		_ = a.Store.Pool.QueryRow(qCtx, `SELECT provider_id FROM model_calls
 WHERE owner_id=$1 AND (execution_id=$2 OR root_execution_id=$3)
   AND stage IN ('answer','draft','model') AND provider_id<>''
 ORDER BY created_at DESC, id DESC LIMIT 1`, owner, string(request.ExecutionID), string(root)).Scan(&hint.SameExecutionProviderID)
	}

	// Prompt-cache stickiness: find the most recent successful provider for this role key
	// within the last 24 hours. Background jobs ignore interactive reader/specialist
	// stages so a foreground Secretary/Deputy turn cannot pull background jobs onto
	// an expensive foreground model.
	isBg := false
	if bp, ok := request.Policy.(interface{ IsBackgroundJob() bool }); ok && bp.IsBackgroundJob() {
		isBg = true
	}
	stickyFilter := ""
	if isBg {
		stickyFilter = " AND stage NOT LIKE 'reader%' AND stage NOT LIKE 'specialist:%'"
	}
	var sticky string
	err = a.Store.Pool.QueryRow(qCtx, `SELECT provider_id FROM model_calls
 WHERE owner_id=$1 AND outcome='returned' AND provider_id<>''
   AND actual_mode->>'routingRole'=$2`+stickyFilter+`
   AND created_at >= clock_timestamp() - interval '24 hours'
 ORDER BY created_at DESC, id DESC LIMIT 1`, owner, effectiveKey).Scan(&sticky)
	if err == nil && sticky != "" {
		hint.StickyProviderID = sticky
		return hint
	}
	// Fallback to matching function_name when no routingRole tag has been written yet.
	if effectiveKey == baseKey && strings.TrimSpace(request.Function) != "" {
		err = a.Store.Pool.QueryRow(qCtx, `SELECT provider_id FROM model_calls
 WHERE owner_id=$1 AND outcome='returned' AND provider_id<>''
   AND function_name=$2`+stickyFilter+`
   AND created_at >= clock_timestamp() - interval '24 hours'
 ORDER BY created_at DESC, id DESC LIMIT 1`, owner, request.Function).Scan(&sticky)
		if err == nil && sticky != "" {
			hint.StickyProviderID = sticky
		}
	}
	return hint
}
