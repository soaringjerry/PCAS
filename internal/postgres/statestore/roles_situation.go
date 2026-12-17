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
	"github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
	"github.com/soaringjerry/PCAS/internal/workspace/skins"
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
   FROM owner_memory_records mr_proj
   JOIN entity_versions ev_proj ON (ev_proj.owner_id,ev_proj.entity_id,ev_proj.version)=(mr_proj.owner_id,mr_proj.id,mr_proj.version)
   JOIN entity_relations rel ON rel.owner_id=mr_proj.owner_id AND rel.from_entity_id=mr_proj.id AND rel.undone_at IS NULL AND rel.relation_type IN ('belongs_to','part_of')
   JOIN owner_memory_records mr_area ON (mr_area.owner_id,mr_area.id)=(rel.owner_id,rel.to_entity_id) AND mr_area.state='active'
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
  JOIN owner_memory_records cr ON (cr.owner_id,cr.id)=(rel.owner_id,rel.from_entity_id) AND cr.state='active'
  JOIN entity_versions cev ON (cev.owner_id,cev.entity_id,cev.version)=(cr.owner_id,cr.id,cr.version) AND cev.entity_type='project'
  WHERE rel.owner_id=r.owner_id AND rel.to_entity_id=r.id AND rel.undone_at IS NULL AND rel.relation_type IN ('belongs_to','part_of'))
 FROM owner_memory_records r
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
 FROM owner_memory_records r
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
 LEFT JOIN owner_memory_records mr ON (mr.owner_id,mr.id)=(s.owner_id,s.place_id) AND mr.state='active'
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
 JOIN owner_memory_records r ON (r.owner_id,r.id)=(d.owner_id,d.claim_id) AND r.state='active' AND r.version=d.claim_version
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

// ReadContextAnchorTx is the owner preview. Model callers supply the actual
// agent and destination through EvidenceAccess.
func ReadContextAnchorTx(ctx context.Context, tx pgx.Tx, ownerID memory.ID, roleKey, projectID string) (roles.SituationPin, string, string, []string, error) {
	a := EvidenceAccess{Scope: memory.Scope{OwnerID: ownerID, PrincipalID: "owner", IsOwner: true}}
	anchor, err := a.ReadContextAnchorTx(ctx, tx, roleKey, projectID)
	return anchor.Pin, anchor.LatestPlace, anchor.CustomName, anchor.CombinedRules(), err
}

func (a EvidenceAccess) ReadContextAnchorTx(ctx context.Context, tx pgx.Tx, roleKey, projectID string) (roles.ContextAnchor, error) {
	var out roles.ContextAnchor
	if err := kernel.RequireOwner(a.Scope); err != nil {
		return out, err
	}
	if (a.Reader == nil) != (a.Agent.ID == "") {
		return out, memory.ErrForbidden
	}
	ownerID := a.Scope.OwnerID
	owner := string(ownerID)
	// A savepoint keeps legacy fixtures usable when a table is absent.
	err := pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error {
		err := sp.QueryRow(ctx, `SELECT identity_summary,location_pin,focus_pin FROM owner_situation WHERE owner_id=$1`, owner).Scan(&out.Pin.IdentitySummary, &out.Pin.LocationPin, &out.Pin.FocusPin)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var f GraphSensitivityFilter
		if a.Reader != nil {
			f, err = LoadGraphSensitivityFilterForAgentTx(ctx, sp, ownerID, a.Agent)
		} else {
			f, err = LoadGraphSensitivityFilterTx(ctx, sp, ownerID)
		}
		if err != nil {
			return err
		}
		if out.Pin.LocationPin == "" && !f.ConnectorBlocked("location") && !f.CategoryBlocked("location") {
			if err := a.latestPlaceTx(ctx, sp, roleKey, f, &out); err != nil {
				return err
			}
		}
		keys := []string{}
		if roles.ValidRoleKey(roleKey) {
			keys = append(keys, roleKey)
		}
		if memory.ID(projectID).Valid() {
			keys = append(keys, "shop:"+projectID)
		}
		rows, err := sp.Query(ctx, `SELECT role_key,custom_name,standing_rules FROM role_profiles WHERE owner_id=$1 AND role_key=ANY($2)`, owner, keys)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var key, name string
			var rules []string
			if err := rows.Scan(&key, &name, &rules); err != nil {
				return err
			}
			if key == roleKey {
				out.CustomName = name
			}
			out.Rules = append(out.Rules, rules...)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if roleKey == "secretary" {
			if err := a.detectiveCuesTx(ctx, sp, f, &out); err != nil {
				return err
			}
		}
		if err := a.worldlineAndSelfTailTx(ctx, sp, roleKey, projectID, &out); err != nil {
			return err
		}
		if roleKey != "secretary" && roleKey != "deputy" {
			return nil
		}
		q := PersonaQuery{}
		if a.Reader != nil {
			q = PersonaQuery{AgentID: a.Agent.ID, Agent: &a.Agent, Thing: a.Thing}
		}
		row, err := ReadPersonaTx(ctx, sp, ownerID, f, q)
		if err != nil || !row.Ready || row.Stale || row.Mirror == nil {
			return err
		}
		if a.Reader != nil {
			var ids EvidenceIDs
			for _, ref := range row.Refs {
				if ref.Kind == memory.ClaimKind {
					ids.Claims = append(ids.Claims, string(ref.ID))
				}
			}
			visible, err := a.VisibleEvidenceTx(ctx, sp, f, ids)
			if err != nil {
				return err
			}
			for _, ref := range row.Refs {
				if ref.Kind == memory.ClaimKind && visible[string(ref.ID)] != ref {
					return nil
				}
			}
		}
		out.PersonaBrief = persona.FormatL2Brief(*row.Mirror, 620)
		out.Refs = append(out.Refs, row.Refs...)
		return nil
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "42P01" {
		return out, nil
	}
	return out, err
}

func (a EvidenceAccess) latestPlaceTx(ctx context.Context, tx pgx.Tx, role string, f GraphSensitivityFilter, out *roles.ContextAnchor) error {
	var place, sourceID, placeID string
	var version int
	err := tx.QueryRow(ctx, `SELECT coalesce(ev.name,s.payload->>'placeName',s.payload->>'label',''),
 coalesce(s.source_id::text,''),coalesce(s.source_version,0),coalesce(s.place_id::text,'')
 FROM memory_signals s
 LEFT JOIN owner_memory_records mr ON (mr.owner_id,mr.id)=(s.owner_id,s.place_id) AND mr.state='active'
 LEFT JOIN entity_versions ev ON (ev.owner_id,ev.entity_id,ev.version)=(mr.owner_id,mr.id,mr.version)
 WHERE s.owner_id=$1 AND s.kind='location' AND s.occurred_at>=now()-interval '24 hours'
 AND (NOT $2 OR (s.source_id IS NOT NULL AND EXISTS(
 SELECT 1 FROM record_grants g WHERE g.owner_id=s.owner_id AND g.record_id=s.source_id AND g.principal_id=$3)
 AND (s.place_id IS NULL OR EXISTS(SELECT 1 FROM record_grants g WHERE g.owner_id=s.owner_id AND g.record_id=s.place_id AND g.principal_id=$3))))
 ORDER BY s.occurred_at DESC,s.id DESC LIMIT 1`, string(a.Scope.OwnerID), role == "deputy" && a.Reader != nil, a.Agent.ID).Scan(&place, &sourceID, &version, &placeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if f.EntityBlocked(placeID) || strings.TrimSpace(place) == "" {
		return nil
	}
	if sourceID != "" {
		visible, err := a.VisibleEvidenceTx(ctx, tx, f, EvidenceIDs{Sources: []string{sourceID}})
		if err != nil {
			return err
		}
		if visible[sourceID].Version != version {
			return nil
		}
		out.Refs = append(out.Refs, visible[sourceID])
	}
	out.LatestPlace = strings.TrimSpace(place)
	return nil
}

func (a EvidenceAccess) detectiveCuesTx(ctx context.Context, tx pgx.Tx, f GraphSensitivityFilter, out *roles.ContextAnchor) error {
	owner := string(a.Scope.OwnerID)
	rows, err := tx.Query(ctx, `SELECT title,action_text,coalesce(entity_id::text,''),coalesce(secondary_entity_id::text,''),evidence_refs
 FROM memory_patterns WHERE owner_id=$1 AND state='active' AND confidence>=0.85
 AND kind IN ('silence_cliff','say_do_gap','conflict_double_bind')
 ORDER BY confidence DESC,updated_at DESC LIMIT 8`, owner)
	if err != nil {
		return err
	}
	defer rows.Close()
	var list []graphintel.Insight
	for rows.Next() {
		var ins graphintel.Insight
		if err := rows.Scan(&ins.Title, &ins.ActionHint, &ins.EntityID, &ins.SecondaryEntityID, &ins.Evidence); err != nil {
			return err
		}
		if strings.TrimSpace(ins.Title) != "" {
			list = append(list, ins)
		}
	}
	if err := rows.Err(); err != nil || len(list) == 0 {
		return err
	}
	blocked, err := ComputeBlockedEntitySetTx(ctx, tx, owner, f)
	if err != nil {
		return err
	}
	list, err = a.FilterInsightsTx(ctx, tx, f, blocked, list)
	if err != nil {
		return err
	}
	for _, ins := range list[:min(2, len(list))] {
		out.DynamicCues = append(out.DynamicCues, graphintel.FormatDetectiveSituationCue(ins.Title, ins.ActionHint))
		out.Refs = append(out.Refs, ins.EvidenceRefs...)
	}
	return nil
}

func (a EvidenceAccess) worldlineAndSelfTailTx(ctx context.Context, tx pgx.Tx, roleKey, projectID string, out *roles.ContextAnchor) error {
	if roleKey != "secretary" && roleKey != "deputy" {
		return nil
	}
	owner := string(a.Scope.OwnerID)
	var skinID string
	var worldlines map[string]string
	var moodTailEnabled bool
	err := tx.QueryRow(ctx, `SELECT active_skin_id, worldline_skins, mood_tail_enabled FROM owner_self_settings WHERE owner_id=$1`, owner).Scan(&skinID, &worldlines, &moodTailEnabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "42P01" {
		return nil
	}
	if err != nil {
		return err
	}
	pack := skins.Default()
	if a.Skins != nil {
		if found, ok := a.Skins.Get(skinID); ok {
			pack = found
		}
	}
	var projectName string
	if memory.ID(projectID).Valid() {
		_ = tx.QueryRow(ctx, `SELECT title FROM work_items WHERE owner_id=$1 AND id=$2::uuid AND kind='project'`, owner, projectID).Scan(&projectName)
	}
	w := skins.ResolveWorldline(pack, projectID, projectName, worldlines[projectID])
	out.Worldline = &w
	if moodTailEnabled && roleKey == "secretary" {
		var bucketSummary string
		if sErr := tx.QueryRow(ctx, `SELECT bucket_summary FROM self_state_cards WHERE owner_id=$1`, owner).Scan(&bucketSummary); sErr == nil {
			out.SelfMoodTail = selfmemory.FormatSelfTailBox(selfmemory.StateCard{BucketSummary: bucketSummary})
		} else if !errors.Is(sErr, pgx.ErrNoRows) {
			return sErr
		}
	}
	return nil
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
