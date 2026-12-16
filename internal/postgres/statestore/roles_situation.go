package statestore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
	"github.com/soaringjerry/PCAS/internal/workspace/persona"
	"github.com/soaringjerry/PCAS/internal/workspace/roles"
)

// RoleRosterData returns all persisted owner data needed to build the named
// team roster, project shopkeepers, area managers, and 7-day cache metrics.
func (s *State) RoleRosterData(ctx context.Context, scope memory.Scope) (
	overrides map[string]roles.StoredOverride,
	shops []roles.ShopRef,
	areas []roles.AreaRef,
	stats []roles.PurposeStats,
	err error,
) {
	if err = kernel.RequireOwner(scope); err != nil {
		return nil, nil, nil, nil, err
	}
	overrides = map[string]roles.StoredOverride{}
	shops = []roles.ShopRef{}
	areas = []roles.AreaRef{}
	stats = []roles.PurposeStats{}
	owner := string(scope.OwnerID)

	err = pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		// 1. Saved role_profiles overrides.
		rows, qErr := tx.Query(ctx, `SELECT role_key,custom_name,custom_title,badge_color,standing_rules,preferred_provider,preferred_tier,updated_at
 FROM role_profiles WHERE owner_id=$1`, owner)
		if qErr != nil {
			return qErr
		}
		for rows.Next() {
			var ov roles.StoredOverride
			var rulesRaw []byte
			if sErr := rows.Scan(&ov.RoleKey, &ov.CustomName, &ov.CustomTitle, &ov.BadgeColor, &rulesRaw, &ov.PreferredProvider, &ov.PreferredTier, &ov.UpdatedAt); sErr != nil {
				rows.Close()
				return sErr
			}
			_ = json.Unmarshal(rulesRaw, &ov.StandingRules)
			overrides[ov.RoleKey] = ov
		}
		if rErr := rows.Err(); rErr != nil {
			rows.Close()
			return rErr
		}
		rows.Close()

		// 2. Active project workspaces ("shops") and their area parent if linked.
		shopRows, qErr := tx.Query(ctx, `SELECT p.id::text, p.title, p.status,
 (SELECT count(*) FROM work_items t WHERE t.owner_id=p.owner_id AND t.kind='task' AND t.project_id=p.id AND t.status IN ('todo','doing','waiting')),
 coalesce((
   SELECT ev_area.name
   FROM memory_records mr_proj
   JOIN entity_versions ev_proj ON (ev_proj.owner_id,ev_proj.entity_id,ev_proj.version)=(mr_proj.owner_id,mr_proj.id,mr_proj.version)
   JOIN entity_relations rel ON rel.owner_id=mr_proj.owner_id AND rel.from_entity_id=mr_proj.id AND rel.undone_at IS NULL AND rel.relation_type IN ('belongs_to','part_of')
   JOIN memory_records mr_area ON (mr_area.owner_id,mr_area.id)=(rel.owner_id,rel.to_entity_id) AND mr_area.state='active'
   JOIN entity_versions ev_area ON (ev_area.owner_id,ev_area.entity_id,ev_area.version)=(mr_area.owner_id,mr_area.id,mr_area.version) AND ev_area.entity_type='area'
   WHERE mr_proj.owner_id=p.owner_id AND mr_proj.state='active' AND ev_proj.entity_type='project' AND lower(ev_proj.name)=lower(p.title)
   LIMIT 1
 ), ''),
 (SELECT h.written_at FROM project_handovers h WHERE h.owner_id=p.owner_id AND h.project_id=p.id LIMIT 1)
 FROM work_items p
 WHERE p.owner_id=$1 AND p.kind='project' AND p.status IN ('active','paused')
 ORDER BY p.updated_at DESC LIMIT 60`, owner)
		if qErr != nil {
			return qErr
		}
		for shopRows.Next() {
			var sh roles.ShopRef
			if sErr := shopRows.Scan(&sh.ID, &sh.Name, &sh.Status, &sh.OpenTasks, &sh.AreaName, &sh.HandoverAt); sErr != nil {
				shopRows.Close()
				return sErr
			}
			shops = append(shops, sh)
		}
		if rErr := shopRows.Err(); rErr != nil {
			shopRows.Close()
			return rErr
		}
		shopRows.Close()

		// 3. Active area entities ("area managers").
		areaRows, qErr := tx.Query(ctx, `SELECT r.id::text, ev.name,
 (SELECT count(*) FROM entity_relations rel
  JOIN memory_records cr ON (cr.owner_id,cr.id)=(rel.owner_id,rel.from_entity_id) AND cr.state='active'
  JOIN entity_versions cev ON (cev.owner_id,cev.entity_id,cev.version)=(cr.owner_id,cr.id,cr.version) AND cev.entity_type='project'
  WHERE rel.owner_id=r.owner_id AND rel.to_entity_id=r.id AND rel.undone_at IS NULL AND rel.relation_type IN ('belongs_to','part_of'))
 FROM memory_records r
 JOIN entity_versions ev ON (ev.owner_id,ev.entity_id,ev.version)=(r.owner_id,r.id,r.version)
 WHERE r.owner_id=$1 AND r.state='active' AND ev.entity_type='area'
   AND coalesce((ev.disambiguation->>'hidden')::boolean, false) = false
 ORDER BY ev.name LIMIT 30`, owner)
		if qErr != nil {
			return qErr
		}
		for areaRows.Next() {
			var ar roles.AreaRef
			if sErr := areaRows.Scan(&ar.ID, &ar.Name, &ar.ProjectCount); sErr != nil {
				areaRows.Close()
				return sErr
			}
			areas = append(areas, ar)
		}
		if rErr := areaRows.Err(); rErr != nil {
			areaRows.Close()
			return rErr
		}
		areaRows.Close()

		// 4. 7-day usage and prompt-cache stats grouped by purpose.
		since := time.Now().UTC().AddDate(0, 0, -7)
		statRows, qErr := tx.Query(ctx, `SELECT purpose, count(*),
 coalesce(sum(input_tokens),0),
 coalesce(sum(coalesce((to_jsonb(model_usage)->>'cached_input_tokens')::bigint,0)),0),
 coalesce(sum(output_tokens),0),
 coalesce(sum(cost),0),
 coalesce(sum(coalesce((to_jsonb(model_usage)->>'cache_savings')::double precision,0)),0)
 FROM model_usage
 WHERE owner_id=$1 AND at >= $2
 GROUP BY purpose`, owner, since)
		if qErr != nil {
			return qErr
		}
		for statRows.Next() {
			var st roles.PurposeStats
			if sErr := statRows.Scan(&st.Purpose, &st.Calls, &st.InputTokens, &st.CachedInputTokens, &st.OutputTokens, &st.Cost, &st.CacheSavings); sErr != nil {
				statRows.Close()
				return sErr
			}
			stats = append(stats, st)
		}
		if rErr := statRows.Err(); rErr != nil {
			statRows.Close()
			return rErr
		}
		statRows.Close()
		return nil
	})
	return overrides, shops, areas, stats, err
}

// UpsertRoleProfile persists validated customizations for a named role, shopkeeper, or area manager.
func (s *State) UpsertRoleProfile(ctx context.Context, scope memory.Scope, ov roles.StoredOverride) error {
	if err := kernel.RequireOwner(scope); err != nil {
		return err
	}
	if !roles.ValidRoleKey(ov.RoleKey) {
		return memory.ErrInvalid
	}
	rules := ov.StandingRules
	if rules == nil {
		rules = []string{}
	}
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := ensureOwnerTx(ctx, tx, string(scope.OwnerID)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO role_profiles
 (owner_id,role_key,custom_name,custom_title,badge_color,standing_rules,preferred_provider,preferred_tier,updated_at)
 VALUES($1,$2,$3,$4,$5,$6::jsonb,$7,$8,clock_timestamp())
 ON CONFLICT (owner_id,role_key) DO UPDATE SET
  custom_name=EXCLUDED.custom_name,
  custom_title=EXCLUDED.custom_title,
  badge_color=EXCLUDED.badge_color,
  standing_rules=EXCLUDED.standing_rules,
  preferred_provider=EXCLUDED.preferred_provider,
  preferred_tier=EXCLUDED.preferred_tier,
  updated_at=clock_timestamp()`,
			string(scope.OwnerID), ov.RoleKey, ov.CustomName, ov.CustomTitle, ov.BadgeColor, kernel.JSON(rules), ov.PreferredProvider, ov.PreferredTier)
		return err
	})
}

// ReadRoleStandingRules returns the standing rules and custom name for one role key.
func (s *State) ReadRoleStandingRules(ctx context.Context, ownerID memory.ID, roleKey string) (string, []string, error) {
	if !ownerID.Valid() || !roles.ValidRoleKey(roleKey) {
		return "", nil, nil
	}
	var name string
	var rulesRaw []byte
	err := s.Pool.QueryRow(ctx, `SELECT custom_name, standing_rules FROM role_profiles WHERE owner_id=$1 AND role_key=$2`,
		string(ownerID), roleKey).Scan(&name, &rulesRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	var rules []string
	_ = json.Unmarshal(rulesRaw, &rules)
	return name, rules, nil
}

// OwnerSituationData gathers all read-only facts needed to synthesize "who / where / what"
// and compute the deterministic 3-layer prompt-cache layout.
func (s *State) OwnerSituationData(ctx context.Context, scope memory.Scope, roleKey, projectID string) (roles.RawSituation, error) {
	var raw roles.RawSituation
	if err := kernel.RequireOwner(scope); err != nil {
		return raw, err
	}
	owner := string(scope.OwnerID)

	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		// 1. Timezone from owner settings.
		settings, sErr := kernel.QueryDocument[workspace.Settings](ctx, tx, "SELECT settings FROM workspace_owners WHERE owner_id=$1", owner)
		if errors.Is(sErr, memory.ErrNotFound) {
			raw.Timezone = "UTC"
		} else if sErr != nil {
			return sErr
		} else {
			raw.Timezone = settings.Timezone
		}

		// 2. Owner manual pins ("who / where / what").
		var updatedAt time.Time
		pErr := tx.QueryRow(ctx, `SELECT identity_summary,location_pin,focus_pin,updated_at FROM owner_situation WHERE owner_id=$1`, owner).
			Scan(&raw.Pin.IdentitySummary, &raw.Pin.LocationPin, &raw.Pin.FocusPin, &updatedAt)
		if pErr == nil {
			raw.Pin.UpdatedAt = &updatedAt
		} else if !errors.Is(pErr, pgx.ErrNoRows) {
			return pErr
		}

		// 3. Identity & global rule claims (ordered stably).
		claimRows, qErr := tx.Query(ctx, `SELECT c.category, coalesce(c.value->>'text', c.value::text)
 FROM memory_records r
 JOIN claims cl ON (cl.owner_id,cl.id)=(r.owner_id,r.id)
 JOIN claim_revisions c ON (c.owner_id,c.claim_id,c.version)=(r.owner_id,r.id,r.version)
 WHERE r.owner_id=$1 AND r.state='active' AND cl.retired=''
   AND c.category IN ('identity','taste','goal','rule')
 ORDER BY r.updated_at DESC, r.id LIMIT 24`, owner)
		if qErr != nil {
			return qErr
		}
		for claimRows.Next() {
			var cat, txt string
			if err := claimRows.Scan(&cat, &txt); err != nil {
				claimRows.Close()
				return err
			}
			txt = strings.Trim(strings.TrimSpace(txt), `"`)
			if txt == "" {
				continue
			}
			if cat == "rule" {
				raw.GlobalRules = append(raw.GlobalRules, txt)
			} else {
				raw.IdentityClaims = append(raw.IdentityClaims, txt)
			}
		}
		if rErr := claimRows.Err(); rErr != nil {
			claimRows.Close()
			return rErr
		}
		claimRows.Close()

		// 4. Latest location / geofence signal.
		var placeName, sigKind string
		var occurred time.Time
		lErr := tx.QueryRow(ctx, `SELECT coalesce(ev.name, s.payload->>'placeName', s.payload->>'label', ''), s.kind, s.occurred_at
 FROM memory_signals s
 LEFT JOIN memory_records mr ON (mr.owner_id,mr.id)=(s.owner_id,s.place_id) AND mr.state='active'
 LEFT JOIN entity_versions ev ON (ev.owner_id,ev.entity_id,ev.version)=(mr.owner_id,mr.id,mr.version)
 WHERE s.owner_id=$1 AND s.kind='location'
 ORDER BY s.occurred_at DESC, s.id DESC LIMIT 1`, owner).Scan(&placeName, &sigKind, &occurred)
		if lErr == nil && strings.TrimSpace(placeName) != "" {
			raw.LatestPlace = strings.TrimSpace(placeName)
			raw.LatestSignalKind = sigKind
			raw.LatestPlaceAt = &occurred
		} else if lErr != nil && !errors.Is(lErr, pgx.ErrNoRows) {
			return lErr
		}

		// 5. Global handover.
		var builtAt *time.Time
		hErr := tx.QueryRow(ctx, `SELECT body, built_at FROM handovers WHERE owner_id=$1`, owner).Scan(&raw.GlobalHandover, &builtAt)
		if hErr == nil && builtAt != nil {
			raw.HandoverBuiltAt = builtAt.UTC().Format(time.RFC3339)
		} else if hErr != nil && !errors.Is(hErr, pgx.ErrNoRows) {
			return hErr
		}

		// 6. Active doing / urgent open tasks.
		taskRows, qErr := tx.Query(ctx, `SELECT title FROM work_items
 WHERE owner_id=$1 AND kind='task' AND status IN ('doing','todo')
 ORDER BY CASE WHEN status='doing' THEN 0 ELSE 1 END,
          CASE WHEN coalesce((document->>'urgent')::boolean, false) THEN 0 ELSE 1 END,
          due_at NULLS LAST, updated_at DESC
 LIMIT 6`, owner)
		if qErr != nil {
			return qErr
		}
		for taskRows.Next() {
			var title string
			if err := taskRows.Scan(&title); err != nil {
				taskRows.Close()
				return err
			}
			raw.ActiveFocusItems = append(raw.ActiveFocusItems, title)
		}
		if rErr := taskRows.Err(); rErr != nil {
			taskRows.Close()
			return rErr
		}
		taskRows.Close()

		// 7. Imminent deadlines (next 7 days).
		nowUTC := time.Now().UTC()
		dlRows, qErr := tx.Query(ctx, `SELECT d.title FROM deadlines d
 JOIN memory_records r ON (r.owner_id,r.id)=(d.owner_id,d.claim_id) AND r.state='active' AND r.version=d.claim_version
 JOIN claims cl ON (cl.owner_id,cl.id)=(r.owner_id,r.id) AND cl.retired=''
 WHERE d.owner_id=$1 AND d.at IS NOT NULL AND d.at >= $2 AND d.at <= $3
 ORDER BY d.at ASC LIMIT 4`, owner, nowUTC.Add(-12*time.Hour), nowUTC.AddDate(0, 0, 7))
		if qErr != nil {
			return qErr
		}
		for dlRows.Next() {
			var title string
			if err := dlRows.Scan(&title); err != nil {
				dlRows.Close()
				return err
			}
			raw.ImminentDeadlines = append(raw.ImminentDeadlines, title)
		}
		if rErr := dlRows.Err(); rErr != nil {
			dlRows.Close()
			return rErr
		}
		dlRows.Close()

		// 8. Optional project & role standing rules for cache preview.
		if memory.ID(projectID).Valid() {
			_ = tx.QueryRow(ctx, `SELECT title FROM work_items WHERE owner_id=$1 AND id=$2::uuid AND kind='project'`, owner, projectID).Scan(&raw.ActiveProjectName)
			var hDoc []byte
			if tx.QueryRow(ctx, `SELECT body::text FROM project_handovers WHERE owner_id=$1 AND project_id=$2::uuid`, owner, projectID).Scan(&hDoc) == nil {
				raw.ProjectHandover = string(hDoc)
			}
		}
		if roleKey != "" && roles.ValidRoleKey(roleKey) {
			var rulesRaw []byte
			if tx.QueryRow(ctx, `SELECT standing_rules FROM role_profiles WHERE owner_id=$1 AND role_key=$2`, owner, roleKey).Scan(&rulesRaw) == nil {
				_ = json.Unmarshal(rulesRaw, &raw.RoleStandingRules)
			}
		}
		return nil
	})
	return raw, err
}

// UpsertOwnerSituation saves the owner's explicit "who / where / what" pins.
func (s *State) UpsertOwnerSituation(ctx context.Context, scope memory.Scope, pin roles.SituationPin) error {
	if err := kernel.RequireOwner(scope); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := ensureOwnerTx(ctx, tx, string(scope.OwnerID)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO owner_situation(owner_id,identity_summary,location_pin,focus_pin,updated_at)
 VALUES($1,$2,$3,$4,clock_timestamp())
 ON CONFLICT (owner_id) DO UPDATE SET
  identity_summary=EXCLUDED.identity_summary,
  location_pin=EXCLUDED.location_pin,
  focus_pin=EXCLUDED.focus_pin,
  updated_at=clock_timestamp()`,
			string(scope.OwnerID), pin.IdentitySummary, pin.LocationPin, pin.FocusPin)
		return err
	})
}

// ReadContextAnchorTx fetches owner situational pins, latest 24h geofence place,
// and standing rules for roleKey (plus optional shop:<projectID>) inside an
// existing transaction using a savepoint so pre-069 test fixtures remain safe.
func ReadContextAnchorTx(ctx context.Context, tx pgx.Tx, ownerID memory.ID, roleKey, projectID string) (roles.SituationPin, string, string, []string, error) {
	var pin roles.SituationPin
	var latestPlace, customName string
	var rules []string
	if !ownerID.Valid() {
		return pin, "", "", nil, nil
	}
	owner := string(ownerID)
	sp, err := tx.Begin(ctx)
	if err != nil {
		return pin, "", "", nil, err
	}
	defer func() { _ = sp.Rollback(ctx) }()

	if err := sp.QueryRow(ctx, `SELECT identity_summary,location_pin,focus_pin FROM owner_situation WHERE owner_id=$1`, owner).
		Scan(&pin.IdentitySummary, &pin.LocationPin, &pin.FocusPin); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "42P01" {
			return roles.SituationPin{}, "", "", nil, nil
		}
		return pin, "", "", nil, err
	}
	var place string
	if err := sp.QueryRow(ctx, `SELECT coalesce(ev.name, s.payload->>'placeName', s.payload->>'label', '')
 FROM memory_signals s
 LEFT JOIN memory_records mr ON (mr.owner_id,mr.id)=(s.owner_id,s.place_id) AND mr.state='active'
 LEFT JOIN entity_versions ev ON (ev.owner_id,ev.entity_id,ev.version)=(mr.owner_id,mr.id,mr.version)
 WHERE s.owner_id=$1 AND s.kind='location' AND s.occurred_at >= now() - interval '24 hours'
 ORDER BY s.occurred_at DESC, s.id DESC LIMIT 1`, owner).Scan(&place); err == nil {
		latestPlace = strings.TrimSpace(place)
	}
	keys := []string{}
	if roles.ValidRoleKey(roleKey) {
		keys = append(keys, roleKey)
	}
	if memory.ID(projectID).Valid() {
		keys = append(keys, "shop:"+projectID)
	}
	if len(keys) > 0 {
		rows, err := sp.Query(ctx, `SELECT role_key, custom_name, standing_rules FROM role_profiles WHERE owner_id=$1 AND role_key = ANY($2)`, owner, keys)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "42P01" {
				return pin, latestPlace, "", nil, nil
			}
			return pin, latestPlace, "", nil, err
		}
		for rows.Next() {
			var rk, nm string
			var rRaw []byte
			if err := rows.Scan(&rk, &nm, &rRaw); err != nil {
				rows.Close()
				return pin, latestPlace, "", nil, err
			}
			if rk == roleKey && nm != "" {
				customName = nm
			}
			var rr []string
			_ = json.Unmarshal(rRaw, &rr)
			rules = append(rules, rr...)
		}
		rows.Close()
	}
	if roleKey == "secretary" {
		iSp, spErr := sp.Begin(ctx)
		if spErr == nil {
			sensFilter, sfErr := LoadGraphSensitivityFilterTx(ctx, iSp, memory.ID(owner))
			var blockedEnts map[string]bool
			if sfErr == nil && sensFilter.Active {
				blockedEnts, sfErr = ComputeBlockedEntitySetTx(ctx, iSp, owner, sensFilter)
			}
			if sfErr != nil {
				_ = iSp.Rollback(ctx)
			} else {
				iRows, iErr := iSp.Query(ctx, `
SELECT title, action_text, coalesce(entity_id::text, ''), coalesce(secondary_entity_id::text, ''), coalesce(evidence_refs, '[]'::jsonb)
FROM memory_patterns
WHERE owner_id = $1 AND state = 'active' AND confidence >= 0.85
  AND kind IN ('silence_cliff', 'say_do_gap', 'conflict_double_bind')
ORDER BY confidence DESC, updated_at DESC
LIMIT 8`, owner)
				if iErr == nil {
					type cueRow struct {
						title, hint, e1, e2 string
						evRaw               []byte
					}
					var cands []cueRow
					for iRows.Next() {
						var cr cueRow
						if iRows.Scan(&cr.title, &cr.hint, &cr.e1, &cr.e2, &cr.evRaw) == nil && strings.TrimSpace(cr.title) != "" {
							cands = append(cands, cr)
						}
					}
					iRows.Close()
					added := 0
					for _, cr := range cands {
						if added >= 2 {
							break
						}
						if sensFilter.Active {
							if (cr.e1 != "" && blockedEnts[cr.e1]) || (cr.e2 != "" && blockedEnts[cr.e2]) {
								continue
							}
							var evs []graphintel.InsightSource
							_ = json.Unmarshal(cr.evRaw, &evs)
							blocked := false
							var cids, sids []string
							for _, ev := range evs {
								if sensFilter.ConnectorBlocked(ev.Connector) {
									blocked = true
									break
								}
								if ev.ClaimID != "" {
									cids = append(cids, ev.ClaimID)
								}
								if ev.SourceID != "" {
									sids = append(sids, ev.SourceID)
								}
							}
							if !blocked && len(cids) > 0 {
								if bc, err := BlockedEvidenceClaimsTx(ctx, iSp, owner, cids, sensFilter); err == nil && len(bc) > 0 {
									blocked = true
								}
							}
							if !blocked && len(sids) > 0 {
								if bs, err := BlockedEvidenceSourcesTx(ctx, iSp, owner, sids, sensFilter); err == nil && len(bs) > 0 {
									blocked = true
								}
							}
							if blocked {
								continue
							}
						}
						rules = append(rules, graphintel.FormatDetectiveSituationCue(cr.title, cr.hint))
						added++
					}
					_ = iSp.Commit(ctx)
				} else {
					_ = iSp.Rollback(ctx)
				}
			}
		}
	}
	if roleKey == "secretary" || roleKey == "deputy" {
		err := pgx.BeginFunc(ctx, sp, func(tx pgx.Tx) error {
			f, err := LoadGraphSensitivityFilterTx(ctx, tx, ownerID)
			if err != nil {
				return err
			}
			row, err := ReadPersonaTx(ctx, tx, ownerID, f, PersonaQuery{})
			if err == nil && row.Ready && !row.Stale && row.Mirror != nil {
				rules = append(rules, persona.FormatL2Brief(*row.Mirror, 620))
			}
			return err
		})
		var pgErr *pgconn.PgError
		if err != nil && (!errors.As(err, &pgErr) || pgErr.Code != "42P01") {
			return pin, latestPlace, customName, rules, err
		}
	}
	_ = sp.Commit(ctx)
	return pin, latestPlace, customName, rules, nil
}

// ReadContextAnchorRaw fetches owner situational pins, latest geofence place, and
// standing rules for roleKey (plus optional shop:<projectID>) in one lightweight query.
func (s *State) ReadContextAnchorRaw(ctx context.Context, ownerID memory.ID, roleKey, projectID string) (roles.SituationPin, string, string, []string, error) {
	var pin roles.SituationPin
	var latestPlace, customName string
	var rules []string
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var rErr error
		pin, latestPlace, customName, rules, rErr = ReadContextAnchorTx(ctx, tx, ownerID, roleKey, projectID)
		return rErr
	})
	return pin, latestPlace, customName, rules, err
}
