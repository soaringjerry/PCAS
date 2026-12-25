package statestore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/postgres/accessstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/persona"
)

const PersonaSampleLimit = 3200

// PersonaQuery narrows the same current-record query for previews and tools.
// A nil IDs slice means a dataset scan. A non-nil empty slice matches nothing.
type PersonaQuery struct {
	DB        *kernel.DB
	IDs       []string
	AgentID   string
	Agent     *workspace.Agent
	Thing     *string
	Channel   string
	SubKinds  []string
	Limit     int
	statsOnly bool
	CheckOnly bool
}

func (s *State) LoadPersonaDataset(ctx context.Context, owner memory.ID, now time.Time) (persona.Dataset, string, error) {
	ds, err := s.personaDataset(ctx, owner, now, false)
	if err != nil {
		return ds, "", err
	}
	return ds, persona.InputHash(ds), nil
}

// LoadPersonaStats skips all large text, entity and vector joins for the
// initial owner read. It uses the same filtering and sampling as synthesis.
func (s *State) LoadPersonaStats(ctx context.Context, owner memory.ID) (persona.PersonaStatsSummary, error) {
	ds, err := s.personaDataset(ctx, owner, s.BusinessNow(), true)
	return persona.Summarize(ds), err
}

func (s *State) personaDataset(ctx context.Context, owner memory.ID, now time.Time, statsOnly bool) (persona.Dataset, error) {
	ds := persona.Dataset{Now: now}
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		f, err := LoadGraphSensitivityFilterTx(ctx, tx, owner)
		if err != nil {
			return err
		}
		if err = PersonaRecordsTx(ctx, tx, owner, f, PersonaQuery{Limit: PersonaSampleLimit, statsOnly: statsOnly}, &ds); err != nil {
			return err
		}
		return personaActivityTx(ctx, tx, owner, f, &ds)
	})
	return ds, err
}

// Block the source as well as the claim when it supplies sensitive text.
const personaBlockedClaimsSQL = `
blocked AS MATERIALIZED (
 SELECT c.claim_id,c.version
 FROM claim_revisions c
 JOIN owner_memory_records r ON (r.owner_id,r.id,r.version)=(c.owner_id,c.claim_id,c.version)
 WHERE c.owner_id=$1 AND (c.category=ANY($3::text[]) OR c.subject_id=ANY($4::uuid[])
 OR EXISTS (SELECT 1 FROM claim_mentions cm WHERE (cm.owner_id,cm.claim_id,cm.claim_version)=(c.owner_id,c.claim_id,c.version) AND cm.entity_id=ANY($4::uuid[]))
 OR EXISTS (SELECT 1 FROM evidence e JOIN sources src ON (src.owner_id,src.id)=(e.owner_id,e.source_id)
 WHERE (e.owner_id,e.target_id,e.target_version)=(c.owner_id,c.claim_id,c.version) AND src.connector=ANY($2::text[])))
)`

// PersonaRecordsTx filters before ranking. Round-robin by connector and kind
// limits archive skew. Join large bodies and vectors only after the cutoff.
func PersonaRecordsTx(ctx context.Context, tx pgx.Tx, owner memory.ID, f GraphSensitivityFilter, q PersonaQuery, ds *persona.Dataset) error {
	if q.IDs == nil {
		err := tx.QueryRow(ctx, `SELECT coalesce((SELECT nullif(settings->>'timezone','') FROM workspace_owners WHERE owner_id=$1),'UTC'),
 coalesce((SELECT model FROM embeddings e JOIN owner_memory_records r ON (r.owner_id,r.id)=(e.owner_id,e.record_id) WHERE e.owner_id=$1 GROUP BY model ORDER BY count(*) DESC, model LIMIT 1),'')`, string(owner)).Scan(&ds.Timezone, &ds.ActiveEmbeddingModel)
		if err != nil {
			return err
		}
	}
	blocked := personaBlockedClaimsSQL
	if !f.Active {
		blocked = `blocked AS (SELECT NULL::uuid claim_id,NULL::int version WHERE false)`
	}
	args := []any{string(owner), f.BlockedConnectorsSlice(), f.BlockedCategoriesSlice(), f.BlockedEntityIDsSlice(), q.IDs, q.Channel, q.SubKinds, q.Limit, ds.ActiveEmbeddingModel}
	vis, claimVis := "true", "true"
	if q.AgentID != "" {
		vis = accessstore.TeamEvidenceSourceVisibleSQL("r", "$10", "$11")
		claimVis = accessstore.TeamClaimVisibleSQL("cr", "$10", "$11")
		args = append(args, q.AgentID, q.Thing)
		if q.Agent != nil {
			claimVis += " AND ($12 OR " + memoryread.HumanMemorySQL("cr") + ")"
			args = append(args, q.Agent.IncludeInferred)
		}
	}
	selection := `WITH ` + blocked + `,
 candidates AS (
 SELECT r.id,r.version,r.kind,s.connector,r.id AS sid,r.version AS sv,coalesce(rv.expressed_at,rv.recorded_at) AS ts, ''::text AS facet
 FROM owner_memory_records r JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 JOIN sources s ON (s.owner_id,s.id)=(r.owner_id,r.id)
 WHERE r.owner_id=$1 AND r.kind='source' AND r.state='active' AND rv.state='active'
 AND ($5::uuid[] IS NULL OR r.id=ANY($5)) AND ($6::text='' OR s.connector=$6)
 AND ($7::text[] IS NULL OR split_part(s.external_id,':',2)=ANY($7))
 AND s.connector NOT IN ('actions','corrections') AND NOT s.connector=ANY($2::text[])
 AND NOT EXISTS (SELECT 1 FROM evidence e JOIN blocked b ON (b.claim_id,b.version)=(e.target_id,e.target_version)
 WHERE (e.owner_id,e.source_id,e.source_version)=(r.owner_id,r.id,r.version))
 AND ` + vis + `
 UNION ALL
 SELECT r.id,r.version,r.kind,coalesce(src.connector,'memory'),src.source_id,src.source_version,coalesce(rv.expressed_at,rv.recorded_at),
 CASE WHEN cr.acquisition='direct' AND cr.memory_layer='semantic'
 AND cr.category IN ('identity','opinion','taste','goal','other_person','progress') THEN cr.category ELSE '' END
 FROM owner_memory_records r JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 JOIN claims cl ON (cl.owner_id,cl.id)=(r.owner_id,r.id)
 JOIN claim_revisions cr ON (cr.owner_id,cr.claim_id,cr.version)=(r.owner_id,r.id,r.version)
 LEFT JOIN LATERAL (SELECT e.source_id,e.source_version,s.connector FROM evidence e
 JOIN sources s ON (s.owner_id,s.id)=(e.owner_id,e.source_id)
 JOIN owner_memory_records sr ON (sr.owner_id,sr.id,sr.version)=(e.owner_id,e.source_id,e.source_version) AND sr.state='active'
 WHERE (e.owner_id,e.target_id,e.target_version)=(r.owner_id,r.id,r.version) AND e.stance='supports' ORDER BY e.id LIMIT 1) src ON true
 WHERE $6='' AND r.owner_id=$1 AND r.kind='claim' AND r.state='active' AND rv.state='active' AND cl.retired=''
 AND (rv.valid_from IS NULL OR rv.valid_from<=now()) AND (rv.valid_to IS NULL OR rv.valid_to>now())
 AND ($5::uuid[] IS NULL OR r.id=ANY($5)) AND claim_source_is_current(r.owner_id,r.id,r.version,now())
 AND NOT cr.category=ANY($3::text[]) AND NOT coalesce(cr.subject_id=ANY($4::uuid[]),false)
 AND ` + claimVis + `
 AND NOT EXISTS(SELECT 1 FROM blocked b WHERE b.claim_id=r.id)
 ), stratified AS (
 SELECT *,row_number() OVER (PARTITION BY connector,kind,facet ORDER BY ts DESC,id) AS category_pos
 FROM candidates c WHERE NOT EXISTS (
   SELECT 1 FROM source_contexts sc WHERE (sc.owner_id,sc.source_id,sc.source_version)=($1,c.sid,c.sv) AND sc.role='assistant'
 )
 ), ranked AS (
 SELECT *,row_number() OVER (PARTITION BY connector,kind ORDER BY facet='',category_pos,ts DESC,id) AS pos,
 count(*) OVER () AS total FROM stratified
 ), selected AS MATERIALIZED (
 SELECT * FROM ranked ORDER BY pos,ts DESC,id LIMIT $8
 )`
	if q.statsOnly {
		rows, err := tx.Query(ctx, selection+` SELECT kind,connector,total FROM selected`, args[:8]...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r persona.ObservationRecord
			var total int
			if err := rows.Scan(&r.Ref.Kind, &r.Connector, &total); err != nil {
				return err
			}
			ds.Omitted = max(0, total-q.Limit)
			ds.Records = append(ds.Records, r)
		}
		return rows.Err()
	}
	visible := "true"
	if q.AgentID != "" && !memoryread.CanReadVault(q.AgentID, q.DB) {
		visible = memoryread.OutsideVaultSQL("$1", "r.id") + " AND " + memoryread.OutsideVaultSQL("$1", "r.sid")
	}
	if q.CheckOnly {
		rows, err := tx.Query(ctx, selection+`
 SELECT `+visible+`,r.id::text,r.version,r.kind,r.total
 FROM selected r
 WHERE $9::text IS NULL OR true
 ORDER BY r.pos,r.ts DESC,r.id`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r persona.ObservationRecord
			var total int
			var allowed bool
			if err = rows.Scan(&allowed, &r.Ref.ID, &r.Ref.Version, &r.Ref.Kind, &total); err != nil {
				return err
			}
			ds.Omitted = max(0, total-q.Limit)
			if !allowed {
				modelcall.CountFiltered(ctx, 1)
				continue
			}
			ds.Records = append(ds.Records, r)
		}
		return rows.Err()
	}
	rows, err := tx.Query(ctx, selection+`
 SELECT `+visible+`,r.id::text,r.version,r.kind,r.connector,r.ts,r.total,
 coalesce(c.category,''),coalesce(c.nature,''),coalesce(c.acquisition,''),coalesce(a.pinned,false),
 left(coalesce(v.title,''),200),left(coalesce(c.value->>'text',c.value #>> '{}',v.body,''),1600),
 coalesce(v.media_type,''),coalesce(sc.role,''),coalesce(sc.branch,''),coalesce(sc.conversation_key,''),
 CASE WHEN r.connector='x' AND s.external_id LIKE 'x:%' THEN split_part(s.external_id,':',2) ELSE '' END,
 coalesce(e.model,chunk.model,''),coalesce(e.embedding,chunk.embedding)::real[],
 coalesce((SELECT jsonb_agg(jsonb_build_object('ID',er.id,'Name',ev.name,'Kind',ev.entity_type) ORDER BY er.id)
 FROM (SELECT c.subject_id AS id UNION SELECT cm.entity_id FROM claim_mentions cm
 WHERE (cm.owner_id,cm.claim_id,cm.claim_version)=($1,r.id,r.version)) tags
 JOIN owner_memory_records er ON (er.owner_id,er.id)=($1,tags.id) AND er.state='active'
 JOIN entity_versions ev ON (ev.owner_id,ev.entity_id,ev.version)=(er.owner_id,er.id,er.version)), '[]'::jsonb)
 FROM selected r
 LEFT JOIN claim_revisions c ON (c.owner_id,c.claim_id,c.version)=($1,r.id,r.version)
 LEFT JOIN activity a ON (a.owner_id,a.record_id)=($1,r.id)
 LEFT JOIN sources s ON (s.owner_id,s.id)=($1,r.sid)
 LEFT JOIN source_versions v ON (v.owner_id,v.source_id,v.version)=($1,r.sid,r.sv)
 LEFT JOIN source_contexts sc ON (sc.owner_id,sc.source_id,sc.source_version)=($1,r.sid,r.sv)
 LEFT JOIN embeddings e ON (e.owner_id,e.record_id,e.record_version,e.model)=($1,r.id,r.version,$9)
 LEFT JOIN LATERAL (
 SELECT ce.model,avg(ce.embedding) AS embedding FROM chunks ch
 JOIN embeddings ce ON (ce.owner_id,ce.record_id,ce.record_version,ce.model)=(ch.owner_id,ch.id,ch.version,$9)
 WHERE r.kind='source' AND e.model IS NULL AND (ch.owner_id,ch.source_id,ch.source_version)=($1,r.id,r.version)
 GROUP BY ce.model,ce.dimensions ORDER BY count(*) DESC,ce.dimensions LIMIT 1
 ) chunk ON true
 ORDER BY r.pos,r.ts DESC,r.id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r persona.ObservationRecord
		var total int
		var acquisition string
		var allowed bool
		if err = rows.Scan(&allowed, &r.Ref.ID, &r.Ref.Version, &r.Ref.Kind, &r.Connector, &r.At, &total, &r.Category, &r.Nature, &acquisition, &r.Pinned, &r.Title, &r.Text, &r.Modality, &r.SpeakerRole, &r.AuthorOrPeer, &r.ConversationID, &r.SubKind, &r.EmbeddingModel, &r.Vector, &r.Entities); err != nil {
			return err
		}
		ds.Omitted = max(0, total-q.Limit)
		if !allowed {
			modelcall.CountFiltered(ctx, 1)
			continue
		}
		persona.ClassifyObservation(&r, acquisition)
		ds.Records = append(ds.Records, r)
	}
	return rows.Err()
}

func personaActivityTx(ctx context.Context, tx pgx.Tx, owner memory.ID, f GraphSensitivityFilter, ds *persona.Dataset) error {
	id := string(owner)
	rows, err := tx.Query(ctx, `SELECT id::text,title,kind,status,coalesce(project_id::text,''),created_at,updated_at,
 CASE WHEN status='done' THEN updated_at END,due_at FROM work_items WHERE owner_id=$1 ORDER BY updated_at DESC,id LIMIT 2400`, id)
	if err != nil {
		return err
	}
	ds.WorkItems, err = pgx.CollectRows(rows, pgx.RowToStructByPos[persona.WorkItemSignal])
	if err != nil {
		return err
	}
	if !f.ConnectorBlocked("actions") {
		a := &ds.ActionStats
		err = tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE undone_at IS NOT NULL),
 count(*) FILTER(WHERE extract(hour FROM created_at AT TIME ZONE $2) NOT BETWEEN 5 AND 22)
 FROM action_log WHERE owner_id=$1 AND undo_of IS NULL`, id, ds.Timezone).Scan(&a.TotalActions, &a.UndoCount, &a.LateNightActions)
		if err != nil {
			return err
		}
	}
	if f.ConnectorBlocked("location") || f.CategoryBlocked("location") {
		return nil
	}
	rows, err = tx.Query(ctx, `SELECT coalesce(v.name,m.payload->>'placeName',m.payload->>'label',''),
 coalesce(m.payload->>'category',''),m.occurred_at,floor(extract(epoch from m.ended_at-m.occurred_at)/60)::int
 FROM memory_signals m LEFT JOIN owner_memory_records r ON (r.owner_id,r.id)=(m.owner_id,m.place_id) AND r.state='active'
 LEFT JOIN entity_versions v ON (v.owner_id,v.entity_id,v.version)=(r.owner_id,r.id,r.version)
 LEFT JOIN sources s ON (s.owner_id,s.id)=(m.owner_id,m.source_id)
 WHERE m.owner_id=$1 AND m.kind='location' AND m.ended_at>m.occurred_at
 AND NOT coalesce(m.place_id=ANY($2::uuid[]),false) AND NOT coalesce(m.entity_id=ANY($2::uuid[]),false)
 AND NOT coalesce(s.connector=ANY($3::text[]),false) AND NOT coalesce(m.payload->>'category','')=ANY($4::text[])
 ORDER BY m.occurred_at DESC,m.id LIMIT 2400`, id, f.BlockedEntityIDsSlice(), f.BlockedConnectorsSlice(), f.BlockedCategoriesSlice())
	if err != nil {
		return err
	}
	ds.LocationStays, err = pgx.CollectRows(rows, pgx.RowToStructByPos[persona.LocationStaySignal])
	return err
}
