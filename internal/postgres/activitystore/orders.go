package activitystore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/dossier"
	"github.com/soaringjerry/PCAS/internal/workspace/orders"
	"github.com/soaringjerry/PCAS/internal/workspace/roles"
)

func loadRoleOverridesTx(ctx context.Context, tx pgx.Tx, owner string) (map[string]roles.StoredOverride, error) {
	out := map[string]roles.StoredOverride{}
	rows, err := tx.Query(ctx, `SELECT role_key,custom_name,custom_title,badge_color,standing_rules,preferred_provider,preferred_tier,updated_at
 FROM role_profiles WHERE owner_id=$1`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ov roles.StoredOverride
		var rulesRaw []byte
		if err := rows.Scan(&ov.RoleKey, &ov.CustomName, &ov.CustomTitle, &ov.BadgeColor, &rulesRaw, &ov.PreferredProvider, &ov.PreferredTier, &ov.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(rulesRaw, &ov.StandingRules)
		out[ov.RoleKey] = ov
	}
	return out, rows.Err()
}

func loadShopAreasByTitleTx(ctx context.Context, tx pgx.Tx, owner string) (map[string][2]string, error) {
	out := map[string][2]string{}
	rows, err := tx.Query(ctx, `SELECT lower(ev_proj.name), mr_area.id::text, ev_area.name
 FROM owner_memory_records mr_proj
 JOIN entity_versions ev_proj ON (ev_proj.owner_id,ev_proj.entity_id,ev_proj.version)=(mr_proj.owner_id,mr_proj.id,mr_proj.version)
 JOIN entity_relations rel ON rel.owner_id=mr_proj.owner_id AND rel.from_entity_id=mr_proj.id AND rel.undone_at IS NULL AND rel.relation_type IN ('belongs_to','part_of')
 JOIN owner_memory_records mr_area ON (mr_area.owner_id,mr_area.id)=(rel.owner_id,rel.to_entity_id) AND mr_area.state='active'
 JOIN entity_versions ev_area ON (ev_area.owner_id,ev_area.entity_id,ev_area.version)=(mr_area.owner_id,mr_area.id,mr_area.version) AND ev_area.entity_type='area'
 WHERE mr_proj.owner_id=$1 AND mr_proj.state='active' AND ev_proj.entity_type='project'`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var lowProj, areaID, areaName string
		if err := rows.Scan(&lowProj, &areaID, &areaName); err != nil {
			return nil, err
		}
		if _, exists := out[lowProj]; !exists {
			out[lowProj] = [2]string{areaID, areaName}
		}
	}
	return out, rows.Err()
}

// OrdersData reads recent turns, deputy runs, model calls, actions, and role overrides
// in one consistent read-only snapshot for delivery-order synthesis.
func (s *Activity) OrdersData(ctx context.Context, scope memory.Scope, limit int) (orders.RawData, error) {
	raw := orders.RawData{
		Items:     map[string]orders.RawShopMeta{},
		Overrides: map[string]roles.StoredOverride{},
	}
	if err := kernel.RequireOwner(scope); err != nil {
		return raw, err
	}
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	fetchLimit := min(120, max(limit*3, 40))
	owner := string(scope.OwnerID)

	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		var err error
		if raw.Overrides, err = loadRoleOverridesTx(ctx, tx, owner); err != nil {
			return err
		}
		areaByProj, err := loadShopAreasByTitleTx(ctx, tx, owner)
		if err != nil {
			return err
		}

		// 1. Recent secretary turns.
		turnIDs := []string{}
		rootIDs := []string{}
		turnRows, err := tx.Query(ctx, `SELECT id::text, coalesce(request_id::text,''), coalesce(thing_id::text,''), question, answer, created_at,
 coalesce(response->'turn'->'receipts'->0->>'errorCode',''),
 coalesce(response->'turn'->'receipts'->0->>'reason',''),
 coalesce(response->'turn'->'receipts'->0->>'text','')
 FROM desk_turns WHERE owner_id=$1
 ORDER BY created_at DESC, id DESC LIMIT $2`, owner, fetchLimit)
		if err != nil {
			return err
		}
		for turnRows.Next() {
			var t orders.RawTurn
			if err := turnRows.Scan(&t.ID, &t.RequestID, &t.ThingID, &t.Question, &t.Answer, &t.CreatedAt, &t.CaptureErrorCode, &t.CaptureErrorReason, &t.CaptureReceiptText); err != nil {
				turnRows.Close()
				return err
			}
			raw.Turns = append(raw.Turns, t)
			turnIDs = append(turnIDs, t.ID)
			if t.RequestID != "" {
				rootIDs = append(rootIDs, t.RequestID)
			} else {
				rootIDs = append(rootIDs, t.ID)
			}
		}
		if err := turnRows.Err(); err != nil {
			turnRows.Close()
			return err
		}
		turnRows.Close()

		// 2. Recent deputy runs.
		runRows, err := tx.Query(ctx, `SELECT id::text, thing_id::text, coalesce(document->>'kind',''), status,
 coalesce(document->>'prompt',''), coalesce(document->>'output',''), coalesce(document->>'error',''), created_at
 FROM agent_runs WHERE owner_id=$1
 ORDER BY created_at DESC, id DESC LIMIT $2`, owner, fetchLimit)
		if err != nil {
			return err
		}
		for runRows.Next() {
			var r orders.RawRun
			if err := runRows.Scan(&r.ID, &r.ThingID, &r.Kind, &r.Status, &r.Prompt, &r.Output, &r.Error, &r.CreatedAt); err != nil {
				runRows.Close()
				return err
			}
			raw.Runs = append(raw.Runs, r)
			rootIDs = append(rootIDs, r.ID)
		}
		if err := runRows.Err(); err != nil {
			runRows.Close()
			return err
		}
		runRows.Close()

		// 3. Linked model_calls + model_usage + payload existence.
		if len(rootIDs) > 0 {
			callRows, err := tx.Query(ctx, `SELECT c.id::text, c.execution_id::text, c.root_execution_id::text,
 c.function_name, c.stage, c.provider_id, c.model, c.outcome, c.error_code, c.recovery_state,coalesce(c.recovery_reason,''),coalesce(left(p.error_detail,240),''),
 (to_jsonb(u)->>'duration_ms')::bigint,
 coalesce(u.input_tokens, 0),
 coalesce((to_jsonb(u)->>'cached_input_tokens')::int, 0),
 coalesce(u.output_tokens, 0),
 coalesce(u.cost, 0),
 coalesce((to_jsonb(u)->>'cache_savings')::double precision, 0),
 coalesce(c.usage_id::text, ''),
 (p.call_id IS NOT NULL),
 coalesce(c.actual_mode->>'routingTier', ''),
 coalesce(c.actual_mode->>'routingReason', ''),
 coalesce((c.actual_mode->>'routingSticky')::boolean, false),
 CASE WHEN jsonb_typeof(p.request_meta->'toolTraces')='array' THEN jsonb_array_length(p.request_meta->'toolTraces') ELSE 0 END,
 coalesce((SELECT max((t->>'round')::int) FROM jsonb_array_elements(CASE WHEN jsonb_typeof(p.request_meta->'toolTraces')='array' THEN p.request_meta->'toolTraces' ELSE '[]'::jsonb END) t WHERE (t->>'round') ~ '^[0-9]+$'), 0),
 c.created_at
 FROM model_calls c
 LEFT JOIN model_usage u ON (u.owner_id,u.id)=(c.owner_id,c.usage_id)
 LEFT JOIN model_call_payloads p ON (p.owner_id,p.call_id)=(c.owner_id,c.id)
 WHERE c.owner_id=$1 AND c.root_execution_id = ANY($2::uuid[])
 ORDER BY c.created_at ASC, c.id ASC`, owner, rootIDs)
			if err != nil {
				return err
			}
			for callRows.Next() {
				var c orders.RawCall
				if err := callRows.Scan(&c.ID, &c.ExecutionID, &c.RootExecutionID, &c.Function, &c.Stage, &c.Provider, &c.Model, &c.Outcome, &c.ErrorCode, &c.RecoveryState, &c.RecoveryReason, &c.ErrorDetail,
					&c.DurationMS, &c.InputTokens, &c.CachedInputTokens, &c.OutputTokens, &c.Cost, &c.CacheSavings, &c.UsageID, &c.HasPayload, &c.RoutingTier, &c.RoutingReason, &c.RoutingSticky, &c.ToolCalls, &c.ToolRounds, &c.At); err != nil {
					callRows.Close()
					return err
				}
				c.ErrorDetail = modelcall.SanitizeErrorDetail(c.ErrorDetail)
				raw.Calls = append(raw.Calls, c)
			}
			if err := callRows.Err(); err != nil {
				callRows.Close()
				return err
			}
			callRows.Close()
		}

		// 4. Linked action_log rows for turns.
		if len(turnIDs) > 0 {
			actRows, err := tx.Query(ctx, `SELECT a.id::text, a.turn_id::text, a.source, a.summary, a.created_at, a.undone_at, a.expired_at,
 coalesce(ARRAY(SELECT DISTINCT ch->>'id' FROM jsonb_array_elements(a.changes) ch WHERE ch->>'table'='work_items' AND ch->>'id' IS NOT NULL), '{}'::text[])
 FROM action_log a
 WHERE a.owner_id=$1 AND a.turn_id = ANY($2::uuid[])
 ORDER BY a.created_at ASC, a.id ASC`, owner, turnIDs)
			if err != nil {
				return err
			}
			for actRows.Next() {
				var a orders.RawAction
				if err := actRows.Scan(&a.ID, &a.TurnID, &a.Source, &a.Summary, &a.CreatedAt, &a.UndoneAt, &a.ExpiredAt, &a.ItemIDs); err != nil {
					actRows.Close()
					return err
				}
				raw.Actions = append(raw.Actions, a)
			}
			if err := actRows.Err(); err != nil {
				actRows.Close()
				return err
			}
			actRows.Close()
		}

		// 5. Work item -> shop/area lookup table (scoped only to active projects & referenced items).
		refItemSet := map[string]struct{}{}
		for _, t := range raw.Turns {
			if memory.ID(t.ThingID).Valid() {
				refItemSet[t.ThingID] = struct{}{}
			}
		}
		for _, r := range raw.Runs {
			if memory.ID(r.ThingID).Valid() {
				refItemSet[r.ThingID] = struct{}{}
			}
		}
		for _, a := range raw.Actions {
			for _, id := range a.ItemIDs {
				if memory.ID(id).Valid() {
					refItemSet[id] = struct{}{}
				}
			}
		}
		refItemIDs := make([]string, 0, len(refItemSet))
		for id := range refItemSet {
			refItemIDs = append(refItemIDs, id)
		}
		itemRows, err := tx.Query(ctx, `SELECT id::text, title, kind, coalesce(project_id::text,'')
 FROM work_items WHERE owner_id=$1 AND (kind='project' OR id = ANY($2::uuid[]))`, owner, refItemIDs)
		if err != nil {
			return err
		}
		for itemRows.Next() {
			var m orders.RawShopMeta
			if err := itemRows.Scan(&m.ID, &m.Title, &m.Kind, &m.ProjectID); err != nil {
				itemRows.Close()
				return err
			}
			if m.Kind == "project" {
				if pair, ok := areaByProj[strings.ToLower(m.Title)]; ok {
					m.AreaName = pair[1]
				}
			}
			raw.Items[m.ID] = m
		}
		if err := itemRows.Err(); err != nil {
			itemRows.Close()
			return err
		}
		itemRows.Close()
		return nil
	})
	return raw, err
}

// ShopsData gathers active project workspaces, workload/deadline stats, handovers,
// active deputy runs, and area groupings for the Area Manager & Shop Directory.
func (s *Activity) ShopsData(ctx context.Context, scope memory.Scope) (orders.RawShopsData, error) {
	raw := orders.RawShopsData{
		Shops:     []orders.RawShopRow{},
		Overrides: map[string]roles.StoredOverride{},
	}
	if err := kernel.RequireOwner(scope); err != nil {
		return raw, err
	}
	owner := string(scope.OwnerID)
	now := time.Now().UTC()
	in7d := now.AddDate(0, 0, 7)

	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		var err error
		if raw.Overrides, err = loadRoleOverridesTx(ctx, tx, owner); err != nil {
			return err
		}
		areaByProj, err := loadShopAreasByTitleTx(ctx, tx, owner)
		if err != nil {
			return err
		}

		rows, err := tx.Query(ctx, `SELECT p.id::text, p.title, p.status, coalesce(p.document->>'goal',''), p.updated_at,
 h.written_at, h.body,
 (SELECT count(*) FROM work_items t WHERE t.owner_id=p.owner_id AND t.kind='task' AND t.project_id=p.id AND t.status IN ('todo','doing','waiting')),
 (SELECT count(*) FROM work_items t WHERE t.owner_id=p.owner_id AND t.kind='task' AND t.project_id=p.id AND t.status IN ('todo','doing','waiting') AND t.due_at IS NOT NULL AND t.due_at < $2),
 (SELECT count(*) FROM work_items t WHERE t.owner_id=p.owner_id AND t.kind='task' AND t.project_id=p.id AND t.status IN ('todo','doing','waiting') AND t.due_at IS NOT NULL AND t.due_at >= $2 AND t.due_at <= $3),
 coalesce((SELECT sum(CASE WHEN jsonb_typeof(t.document->'estimatedHours')='number' THEN (t.document->>'estimatedHours')::double precision ELSE 0 END)
   FROM work_items t WHERE t.owner_id=p.owner_id AND t.kind='task' AND t.project_id=p.id AND t.status IN ('todo','doing','waiting')), 0),
 (SELECT count(*) FROM agent_runs r JOIN work_items w ON (w.owner_id,w.id)=(r.owner_id,r.thing_id)
   WHERE r.owner_id=p.owner_id AND r.status IN ('queued','running','waiting') AND (w.id=p.id OR w.project_id=p.id))
 FROM work_items p
 LEFT JOIN project_handovers h ON (h.owner_id,h.project_id)=(p.owner_id,p.id)
 WHERE p.owner_id=$1 AND p.kind='project' AND p.status IN ('active','paused')
 ORDER BY p.updated_at DESC LIMIT 80`, owner, now, in7d)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var row orders.RawShopRow
			var bodyRaw []byte
			if err := rows.Scan(&row.ID, &row.Name, &row.Status, &row.Goal, &row.UpdatedAt, &row.HandoverAt, &bodyRaw,
				&row.OpenTasks, &row.OverdueTasks, &row.DueIn7Days, &row.EstimatedHours, &row.ActiveRuns); err != nil {
				return err
			}
			if pair, ok := areaByProj[strings.ToLower(row.Name)]; ok {
				row.AreaID, row.AreaName = pair[0], pair[1]
			}
			if len(bodyRaw) > 0 {
				var hb struct {
					Conclusion []struct {
						Text string `json:"text"`
					} `json:"conclusion"`
					NextSteps []struct {
						Text string `json:"text"`
					} `json:"nextSteps"`
				}
				if json.Unmarshal(bodyRaw, &hb) == nil {
					if len(hb.Conclusion) > 0 {
						row.Conclusion = hb.Conclusion[0].Text
					}
					if len(hb.NextSteps) > 0 {
						row.NextStep = hb.NextSteps[0].Text
					}
				}
			}
			raw.Shops = append(raw.Shops, row)
		}
		return rows.Err()
	})
	return raw, err
}

// ItemDossierData gathers all canonical facts for one work item so the dossier
// domain package can synthesize the Six-Element Case File.
func (s *Activity) ItemDossierData(ctx context.Context, scope memory.Scope, itemID string) (dossier.RawDossierData, *time.Location, error) {
	raw := dossier.RawDossierData{
		Overrides: map[string]roles.StoredOverride{},
	}
	if err := kernel.RequireOwner(scope); err != nil {
		return raw, time.UTC, err
	}
	if !memory.ID(itemID).Valid() {
		return raw, time.UTC, memory.ErrInvalid
	}
	owner := string(scope.OwnerID)
	loc := time.UTC

	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		settings, sErr := kernel.QueryDocument[workspace.Settings](ctx, tx, "SELECT settings FROM workspace_owners WHERE owner_id=$1", owner)
		if sErr == nil && settings.Timezone != "" {
			if l, err := time.LoadLocation(settings.Timezone); err == nil {
				loc = l
			}
		}
		var err error
		if raw.Overrides, err = loadRoleOverridesTx(ctx, tx, owner); err != nil {
			return err
		}
		areaByProj, err := loadShopAreasByTitleTx(ctx, tx, owner)
		if err != nil {
			return err
		}

		// 1. Target work_item.
		var docRaw []byte
		var projectID string
		err = tx.QueryRow(ctx, `SELECT id::text, kind, title, status, coalesce(project_id::text,''), due_at, scheduled_at, created_at, updated_at, document
 FROM work_items WHERE owner_id=$1 AND id=$2::uuid`, owner, itemID).
			Scan(&raw.ItemID, &raw.Kind, &raw.Title, &raw.Status, &projectID, &raw.DueAt, &raw.ScheduledAt, &raw.CreatedAt, &raw.UpdatedAt, &docRaw)
		if errors.Is(err, pgx.ErrNoRows) {
			return memory.ErrNotFound
		}
		if err != nil {
			return err
		}

		var item workspace.Item
		if json.Unmarshal(docRaw, &item) == nil {
			raw.Notes = item.Notes
			raw.Goal = item.Goal
			raw.Progress = item.Progress
			raw.Urgent = item.Urgent
			if item.StartDate != nil {
				raw.StartDate = *item.StartDate
			}
			raw.EstimatedHours = item.EstimatedHours
			raw.WaitingFor = item.WaitingFor
			if item.OwedTo != nil {
				raw.OwedTo = item.OwedTo.Who
			}
			for _, ch := range item.Checklist {
				raw.ChecklistTotal++
				if ch.Done {
					raw.ChecklistDone++
				}
			}
			if item.Status == "done" {
				t := raw.UpdatedAt
				raw.CompletedAt = &t
			}
		}

		// 2. Shop (project) and Area metadata + handover.
		shopID := projectID
		if raw.Kind == "project" {
			shopID = raw.ItemID
			raw.ShopID = raw.ItemID
			raw.ShopName = raw.Title
		} else if shopID != "" {
			raw.ShopID = shopID
			_ = tx.QueryRow(ctx, `SELECT title FROM work_items WHERE owner_id=$1 AND id=$2::uuid`, owner, shopID).Scan(&raw.ShopName)
		}
		if raw.ShopName != "" {
			if pair, ok := areaByProj[strings.ToLower(raw.ShopName)]; ok {
				raw.AreaName = pair[1]
			}
		}
		if shopID != "" {
			var hBody []byte
			if tx.QueryRow(ctx, `SELECT body FROM project_handovers WHERE owner_id=$1 AND project_id=$2::uuid`, owner, shopID).Scan(&hBody) == nil {
				var hb struct {
					Conclusion []struct{ Text string } `json:"conclusion"`
					Blockers   []struct{ Text string } `json:"blockers"`
					NextSteps  []struct{ Text string } `json:"nextSteps"`
				}
				if json.Unmarshal(hBody, &hb) == nil {
					if len(hb.Conclusion) > 0 {
						raw.HandoverConclusion = hb.Conclusion[0].Text
					}
					if len(hb.Blockers) > 0 {
						raw.HandoverBlockers = hb.Blockers[0].Text
					}
					if len(hb.NextSteps) > 0 {
						raw.HandoverNext = hb.NextSteps[0].Text
					}
				}
			}
		}

		// 3. Active geofence signal (last 24h).
		var place string
		if tx.QueryRow(ctx, `SELECT coalesce(ev.name, s.payload->>'placeName', s.payload->>'label', '')
 FROM memory_signals s
 LEFT JOIN owner_memory_records mr ON (mr.owner_id,mr.id)=(s.owner_id,s.place_id) AND mr.state='active'
 LEFT JOIN entity_versions ev ON (ev.owner_id,ev.entity_id,ev.version)=(mr.owner_id,mr.id,mr.version)
 WHERE s.owner_id=$1 AND s.kind='location' AND s.occurred_at >= now() - interval '24 hours'
 ORDER BY s.occurred_at DESC, s.id DESC LIMIT 1`, owner).Scan(&place) == nil {
			raw.ActiveGeofence = strings.TrimSpace(place)
		}

		// 4. Documents and document versions.
		docRows, err := tx.Query(ctx, `SELECT id::text, coalesce(document->>'title',''), coalesce((document->>'version')::int,1)
 FROM work_documents WHERE owner_id=$1 AND thing_id=$2::uuid ORDER BY id`, owner, itemID)
		if err != nil {
			return err
		}
		docIDs := []string{}
		for docRows.Next() {
			var d dossier.DocRef
			if err := docRows.Scan(&d.ID, &d.Title, &d.Version); err != nil {
				docRows.Close()
				return err
			}
			raw.Documents = append(raw.Documents, d)
			docIDs = append(docIDs, d.ID)
		}
		docRows.Close()

		if len(docIDs) > 0 {
			dvRows, err := tx.Query(ctx, `SELECT document_id::text, coalesce(document->>'title',''), version, author, written_at
 FROM document_versions WHERE owner_id=$1 AND document_id = ANY($2::uuid[]) ORDER BY written_at ASC, version ASC LIMIT 40`, owner, docIDs)
			if err != nil {
				return err
			}
			for dvRows.Next() {
				var dv dossier.RawDocVersion
				if err := dvRows.Scan(&dv.DocID, &dv.Title, &dv.Version, &dv.Author, &dv.WrittenAt); err != nil {
					dvRows.Close()
					return err
				}
				raw.DocVersions = append(raw.DocVersions, dv)
			}
			dvRows.Close()
		}

		// 5. Actions touching this item.
		turnIDs := []string{}
		actRows, err := tx.Query(ctx, `SELECT a.id::text, coalesce(a.turn_id::text,''), a.source, a.summary, a.created_at, a.undone_at, a.expired_at
 FROM action_log a
 WHERE a.owner_id=$1 AND EXISTS(
   SELECT 1 FROM jsonb_array_elements(a.changes) ch WHERE ch->>'table'='work_items' AND ch->>'id'=$2
 )
 ORDER BY a.created_at DESC, a.id DESC LIMIT 40`, owner, itemID)
		if err != nil {
			return err
		}
		for actRows.Next() {
			var a orders.RawAction
			if err := actRows.Scan(&a.ID, &a.TurnID, &a.Source, &a.Summary, &a.CreatedAt, &a.UndoneAt, &a.ExpiredAt); err != nil {
				actRows.Close()
				return err
			}
			raw.Actions = append(raw.Actions, a)
			if a.TurnID != "" {
				turnIDs = append(turnIDs, a.TurnID)
			}
		}
		actRows.Close()

		// 6. Originating turn question & root execution IDs.
		rootIDs := []string{}
		if len(turnIDs) > 0 {
			tRows, err := tx.Query(ctx, `SELECT id::text, coalesce(request_id::text,''), question, created_at
 FROM desk_turns WHERE owner_id=$1 AND id = ANY($2::uuid[]) ORDER BY created_at ASC`, owner, turnIDs)
			if err != nil {
				return err
			}
			for tRows.Next() {
				var tid, reqID, q string
				var cat time.Time
				if err := tRows.Scan(&tid, &reqID, &q, &cat); err != nil {
					tRows.Close()
					return err
				}
				if raw.OriginTurnQuestion == "" && strings.TrimSpace(q) != "" {
					raw.OriginTurnQuestion = q
					t := cat
					raw.SourceExpressedAt = &t
				}
				if reqID != "" {
					rootIDs = append(rootIDs, reqID)
				}
			}
			tRows.Close()
		}

		// 7. Originating or linked source (if project file or capture candidate exists).
		var srcID, srcTitle, srcBody, srcChan string
		var srcAt *time.Time
		if err := tx.QueryRow(ctx, `SELECT s.id::text, coalesce(sv.title,''), coalesce(sv.body,''), coalesce(s.connector,''), rv.expressed_at
 FROM sources s
 JOIN owner_memory_records mr ON (mr.owner_id,mr.id)=(s.owner_id,s.id) AND mr.state='active'
 JOIN source_versions sv ON (sv.owner_id,sv.source_id,sv.version)=(mr.owner_id,mr.id,mr.version)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(mr.owner_id,mr.id,mr.version)
 WHERE s.owner_id=$1 AND (
   EXISTS(SELECT 1 FROM project_files pf WHERE pf.owner_id=s.owner_id AND pf.source_id=s.id AND pf.project_id=$2::uuid)
   OR EXISTS(SELECT 1 FROM capture_candidates cc WHERE cc.owner_id=s.owner_id AND cc.source_id=s.id AND cc.document->>'createdItemId'=$3)
 )
 ORDER BY rv.recorded_at ASC LIMIT 1`, owner, itemID, itemID).Scan(&srcID, &srcTitle, &srcBody, &srcChan, &srcAt); err == nil {
			raw.SourceID = srcID
			raw.SourceTitle = srcTitle
			raw.SourceExcerpt = srcBody
			raw.SourceChannel = srcChan
			if raw.SourceExpressedAt == nil {
				raw.SourceExpressedAt = srcAt
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		// 8. Linked people & places from project-scoped claims.
		scopeProjID := shopID
		if scopeProjID != "" {
			entRows, err := tx.Query(ctx, `SELECT DISTINCT ev.entity_type, ev.name
 FROM owner_memory_records r
 JOIN claims cl ON (cl.owner_id,cl.id)=(r.owner_id,r.id) AND cl.retired=''
 JOIN claim_revisions c ON (c.owner_id,c.claim_id,c.version)=(r.owner_id,r.id,r.version)
 JOIN claim_mentions cm ON (cm.owner_id,cm.claim_id,cm.claim_version)=(c.owner_id,c.claim_id,c.version)
 JOIN owner_memory_records er ON (er.owner_id,er.id)=(cm.owner_id,cm.entity_id) AND er.state='active'
 JOIN entity_versions ev ON (ev.owner_id,ev.entity_id,ev.version)=(er.owner_id,er.id,er.version)
 WHERE r.owner_id=$1 AND r.state='active' AND c.scope->>'project_id'=$2 AND ev.entity_type IN ('person','place')
 LIMIT 24`, owner, scopeProjID)
			if err != nil {
				return err
			}
			for entRows.Next() {
				var etype, ename string
				if entRows.Scan(&etype, &ename) == nil {
					if etype == "person" {
						raw.People = append(raw.People, ename)
					} else if etype == "place" {
						raw.Places = append(raw.Places, ename)
					}
				}
			}
			if err := entRows.Err(); err != nil {
				entRows.Close()
				return err
			}
			entRows.Close()
		}

		// 9. Deputy runs on this item.
		runRows, err := tx.Query(ctx, `SELECT id::text, thing_id::text, coalesce(document->>'kind',''), status,
 coalesce(document->>'prompt',''), coalesce(document->>'output',''), coalesce(document->>'error',''), created_at
 FROM agent_runs WHERE owner_id=$1 AND thing_id=$2::uuid
 ORDER BY created_at ASC, id ASC LIMIT 30`, owner, itemID)
		if err != nil {
			return err
		}
		for runRows.Next() {
			var r orders.RawRun
			if err := runRows.Scan(&r.ID, &r.ThingID, &r.Kind, &r.Status, &r.Prompt, &r.Output, &r.Error, &r.CreatedAt); err != nil {
				runRows.Close()
				return err
			}
			raw.Runs = append(raw.Runs, r)
			rootIDs = append(rootIDs, r.ID)
		}
		runRows.Close()

		// 10. Model calls belonging to this item's runs or originating turns.
		if len(rootIDs) > 0 {
			callRows, err := tx.Query(ctx, `SELECT c.id::text, c.execution_id::text, c.root_execution_id::text,
 c.function_name, c.stage, c.provider_id, c.model, c.outcome, c.error_code, c.recovery_state,coalesce(c.recovery_reason,''),coalesce(left(p.error_detail,240),''),
 (to_jsonb(u)->>'duration_ms')::bigint,
 coalesce(u.input_tokens, 0),
 coalesce((to_jsonb(u)->>'cached_input_tokens')::int, 0),
 coalesce(u.output_tokens, 0),
 coalesce(u.cost, 0),
 coalesce((to_jsonb(u)->>'cache_savings')::double precision, 0),
 coalesce(c.usage_id::text, ''),
 (p.call_id IS NOT NULL),
 c.created_at
 FROM model_calls c
 LEFT JOIN model_usage u ON (u.owner_id,u.id)=(c.owner_id,c.usage_id)
 LEFT JOIN model_call_payloads p ON (p.owner_id,p.call_id)=(c.owner_id,c.id)
 WHERE c.owner_id=$1 AND c.root_execution_id = ANY($2::uuid[])
 ORDER BY c.created_at ASC, c.id ASC LIMIT 60`, owner, rootIDs)
			if err != nil {
				return err
			}
			for callRows.Next() {
				var c orders.RawCall
				if err := callRows.Scan(&c.ID, &c.ExecutionID, &c.RootExecutionID, &c.Function, &c.Stage, &c.Provider, &c.Model, &c.Outcome, &c.ErrorCode, &c.RecoveryState, &c.RecoveryReason, &c.ErrorDetail,
					&c.DurationMS, &c.InputTokens, &c.CachedInputTokens, &c.OutputTokens, &c.Cost, &c.CacheSavings, &c.UsageID, &c.HasPayload, &c.At); err != nil {
					callRows.Close()
					return err
				}
				c.ErrorDetail = modelcall.SanitizeErrorDetail(c.ErrorDetail)
				raw.Calls = append(raw.Calls, c)
			}
			callRows.Close()
		}

		return nil
	})
	return raw, loc, err
}
