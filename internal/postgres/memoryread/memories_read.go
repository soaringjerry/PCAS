package memoryread

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/interpretation/organize"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/memorypolicy"
)

type MemoryReadOptions struct {
	useEntity     string
	UseCurrent    bool
	groupAsEntity bool // a topic may have merged into a place/organization
	Legacy        bool
	Query         workspace.MemoryQuery
	ID            string
	IDs           []string // nil means unrestricted; an empty slice matches nothing
	Limit         int
	Snapshot      time.Time
	Before        *MemoryCursor
}
type MemoryCursor struct {
	At       time.Time `json:"at"`
	ID       string    `json:"id"`
	Snapshot time.Time `json:"snapshot"`
}

const MemoryJoins = ` FROM owner_memory_records r JOIN claim_revisions c ON (c.owner_id,c.claim_id)=(r.owner_id,r.id)
 AND c.version=CASE WHEN $4 THEN (SELECT v.version FROM applicable_claim_versions($1,now(),now()) v WHERE v.claim_id=r.id) ELSE r.version END
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(c.owner_id,c.claim_id,c.version)
 LEFT JOIN activity a ON (a.owner_id,a.record_id)=(r.owner_id,r.id)`

func MemoryWhere(scope memory.Scope, currentOnly bool, opts MemoryReadOptions) (string, []any) {
	args := []any{string(scope.OwnerID), scope.IsOwner, scope.PrincipalID, currentOnly}
	clauses := []string{`r.owner_id=$1 AND r.state='active' AND claim_source_is_current($1,c.claim_id,c.version,now())
 AND ($2 OR EXISTS(SELECT 1 FROM record_grants g WHERE g.owner_id=r.owner_id AND g.record_id=r.id AND g.principal_id=$3))`}
	add := func(expr string, value any) {
		args = append(args, value)
		clauses = append(clauses, fmt.Sprintf(expr, len(args)))
	}
	if opts.ID != "" {
		add("r.id=$%d::uuid", opts.ID)
	}
	if opts.IDs != nil {
		add("r.id=ANY($%d::uuid[])", opts.IDs)
	}
	if opts.ID == "" {
		current := CurrentMemorySQL("r.owner_id", "r.id")
		if opts.Query.Retired {
			clauses = append(clauses, "NOT "+current)
		} else {
			clauses = append(clauses, current)
		}
	}
	if opts.UseCurrent {
		clauses = append(clauses, "EXISTS(SELECT 1 FROM claims use_claim WHERE use_claim.owner_id=r.owner_id AND use_claim.id=r.id AND coalesce(to_jsonb(use_claim)->>'retired','')='')")
	}
	if opts.useEntity != "" {
		args = append(args, opts.useEntity)
		slot := len(args)
		clauses = append(clauses, fmt.Sprintf("(c.subject_id=$%d::uuid OR EXISTS(SELECT 1 FROM claim_mentions cm WHERE (cm.owner_id,cm.claim_id,cm.claim_version)=(c.owner_id,c.claim_id,c.version) AND cm.entity_id=$%d::uuid))", slot, slot))
	}
	q := opts.Query
	if q.Drawer != "" {
		add("r.privacy_drawer=$%d", q.Drawer)
	}
	if q.RetiredBy != "" {
		add("EXISTS(SELECT 1 FROM claims retired WHERE retired.owner_id=r.owner_id AND retired.id=r.id AND retired.retired_by=$%d::uuid)", q.RetiredBy)
	}
	if q.Q != "" {
		if ptrKind, shortID, ok := memory.ParsePointer(q.Q); ok && ptrKind == memory.ClaimKind {
			args = append(args, shortID, q.Q)
			clauses = append(clauses, fmt.Sprintf("(r.short_id=$%d OR strpos(lower(c.value #>> '{}'),lower($%d))>0)", len(args)-1, len(args)))
		} else {
			add("strpos(lower(c.value #>> '{}'),lower($%d))>0", q.Q)
		}
	}
	if q.Entity != "" {
		add("EXISTS(SELECT 1 FROM claim_mentions cm WHERE (cm.owner_id,cm.claim_id,cm.claim_version)=(c.owner_id,c.claim_id,c.version) AND cm.entity_id=$%d::uuid)", q.Entity)
	}
	if q.Group != "" {
		if opts.groupAsEntity {
			args = append(args, q.Group)
			slot := len(args)
			clauses = append(clauses, fmt.Sprintf("(c.subject_id=$%d::uuid OR EXISTS(SELECT 1 FROM claim_mentions cm WHERE (cm.owner_id,cm.claim_id,cm.claim_version)=(c.owner_id,c.claim_id,c.version) AND cm.entity_id=$%d::uuid))", slot, slot))
		} else {
			add("EXISTS(SELECT 1 FROM claim_mentions cm WHERE (cm.owner_id,cm.claim_id,cm.claim_version)=(c.owner_id,c.claim_id,c.version) AND cm.role IN ('project','topic','area') AND cm.entity_id=$%d::uuid)", q.Group)
		}
	}
	if q.Category != "" {
		add("c.category=$%d", q.Category)
	}
	if q.Nature != "" {
		add("c.nature=$%d", q.Nature)
	}
	if q.Project != "" {
		add("c.scope->>'project_id'=$%d", q.Project)
	}
	if q.Agent != "" {
		add("EXISTS(SELECT 1 FROM record_grants g WHERE g.owner_id=r.owner_id AND g.record_id=r.id AND g.principal_id=$%d)", q.Agent)
	}
	if q.Epistemic != "" {
		add("CASE WHEN c.confirmation='confirmed' THEN 'confirmed' WHEN c.confirmation='adopted' AND c.acquisition='direct' THEN 'sourced' ELSE 'inferred' END=$%d", q.Epistemic)
	}
	if q.From != "" {
		add("rv.expressed_at>=$%d::timestamptz", q.From)
	}
	if q.To != "" {
		add("rv.expressed_at<$%d::timestamptz", q.To)
	}
	if !opts.Snapshot.IsZero() {
		add("r.created_at<=$%d", opts.Snapshot)
	}
	if opts.Before != nil {
		args = append(args, opts.Before.At, opts.Before.ID)
		// The established tie order is ascending id within descending update time.
		clauses = append(clauses, fmt.Sprintf("(r.updated_at<$%d OR (r.updated_at=$%d AND r.id>$%d::uuid))", len(args)-1, len(args)-1, len(args)))
	}
	return " WHERE " + strings.Join(clauses, " AND "), args
}

// JSON field access also works before 027 has added event columns. Both
// workspace cards and model callers need the same event metadata.
func MemoryEventColumns() string {
	return "(to_jsonb(c)->>'event_from')::timestamptz,(to_jsonb(c)->>'event_to')::timestamptz,coalesce(to_jsonb(c)->>'event_precision','unknown')"
}

func (s *Reader) MemoriesTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, effective ...bool) ([]workspace.Memory, error) {
	return s.ReadMemoriesTx(ctx, tx, scope, len(effective) > 0 && effective[0], MemoryReadOptions{})
}

func (s *Reader) ReadMemoriesTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, currentOnly bool, opts MemoryReadOptions) ([]workspace.Memory, error) {
	result := []workspace.Memory{}
	pol, polConfigured, err := ReadMemoryPolicyTx(ctx, tx, scope.OwnerID)
	if err != nil {
		return nil, err
	}
	where, args := MemoryWhere(scope, currentOnly, opts)
	sourceVisible, entityVisible := "true", "true"
	if !scope.IsOwner && !CanReadVault(scope.PrincipalID, s.DB) {
		where += " AND " + OutsideVaultSQL("r.owner_id", "r.id")
		sourceVisible = OutsideVaultSQL("v.owner_id", "v.source_id")
		entityVisible = OutsideVaultSQL("er.owner_id", "er.id")
	}
	mentionsAvailable := "to_regclass('claim_mentions') IS NOT NULL"
	query := `SELECT r.id::text,c.version,c.nature,c.value #>> '{}',c.confirmation,c.acquisition,coalesce(c.scope->>'project_id',''),
 coalesce(a.last_effective_use_at,r.created_at),coalesce(a.stability,1),coalesce(a.half_life_seconds,2592000),coalesce(a.pinned,false),coalesce(a.reinforcement_limit,8),
 rv.expressed_at,` + MemoryEventColumns() + "," + mentionsAvailable + `,
 coalesce(to_jsonb(c)->>'category','unknown'),(to_jsonb(c)->>'durable')::boolean,coalesce(c.scope->>'deadline_completed','false')='true' AND coalesce(c.scope->>'deadline_completed_version','')=c.version::text,
 coalesce(to_jsonb(c)->>'memory_layer','semantic'),r.sensitivity_score,r.privacy_drawer,r.privacy_manual,coalesce(r.short_id,0)` + MemoryJoins + where + ` ORDER BY r.updated_at DESC,r.id`
	if currentOnly && opts.UseCurrent && opts.IDs != nil {
		// Ready cards and completion checks supply bounded identities. Resolve
		// their applicable versions once, then hydrate only that scoped set.
		args = append(args, opts.IDs)
		joins := ` FROM owner_memory_records r JOIN applicable use_av ON use_av.claim_id=r.id
 JOIN claim_revisions c ON (c.owner_id,c.claim_id,c.version)=(r.owner_id,r.id,use_av.version)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(c.owner_id,c.claim_id,c.version)
 LEFT JOIN activity a ON (a.owner_id,a.record_id)=(r.owner_id,r.id)`
		query = fmt.Sprintf("WITH applicable AS MATERIALIZED (SELECT claim_id,version FROM applicable_claim_versions($1,now(),now()) WHERE $4::boolean AND claim_id=ANY($%d::uuid[])) ", len(args)) + strings.Replace(query, MemoryJoins, joins, 1)
	}
	if opts.Limit > 0 {
		args = append(args, opts.Limit)
		query += fmt.Sprintf(" LIMIT $%d", len(args))
	}
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	indices := map[string]int{}
	type decayMeta struct {
		layer     string
		last      time.Time
		stability float64
		halfLife  float64
	}
	decays := make([]decayMeta, 0)
	for rows.Next() {
		var m workspace.Memory
		m.Trust = "stated" // S0 placeholder; batch 2 derives trust from evidence.
		var last time.Time
		var expressed, from, to *time.Time
		var precision, layer string
		var hasMentions bool
		var stability, halfLife float64
		if err := rows.Scan(&m.ID, &m.Version, &m.Kind, &m.Text, &m.Confirmation, &m.Acquisition, &m.ProjectID, &last, &stability, &halfLife, &m.Pinned, &m.ReinforcementLimit, &expressed, &from, &to, &precision, &hasMentions, &m.Category, &m.Durable, &m.Completed, &layer, &m.SensitivityScore, &m.PrivacyDrawer, &m.PrivacyManual, &m.ShortID); err != nil {
			rows.Close()
			return nil, err
		}
		m.ShortCode = memory.FormatPointer(memory.ClaimKind, m.ShortID)
		opts.Legacy = !hasMentions
		m.Epistemic = "inferred"
		if m.Confirmation == "confirmed" {
			m.Epistemic = "confirmed"
		} else if m.Confirmation == "adopted" && m.Acquisition == "direct" {
			m.Epistemic = "sourced"
		}
		effHalfLife := halfLife
		effStability := stability
		if polConfigured {
			customDays := 0.0
			if halfLife > 0 && math.Abs(halfLife-2592000) > 60 {
				customDays = halfLife / 86400
			}
			days, _ := pol.EffectiveHalfLife(layer, customDays, m.Pinned, nil)
			effHalfLife = days * 86400
			if pol.Decay.ReinforcementCap > 0 && effStability > pol.Decay.ReinforcementCap {
				effStability = pol.Decay.ReinforcementCap
			}
		}
		m.HalfLifeDays = effHalfLife / 86400
		m.LastUsedAt = last.UTC().Format(time.RFC3339Nano)
		m.Exposure = math.Exp2(-math.Max(0, time.Since(last).Seconds()) / (effHalfLife * effStability))
		if m.Pinned {
			m.Exposure = 1
		}
		decays = append(decays, decayMeta{layer: layer, last: last, stability: stability, halfLife: halfLife})
		m.Sources = []workspace.SourceRef{}
		m.Versions = []workspace.MemoryVersion{}
		m.VisibleTo = []string{}
		m.Mentions = []workspace.MemoryMention{}
		m.Groups = []workspace.MemoryGroup{}
		if expressed != nil {
			m.ExpressedAt = expressed.UTC().Format(time.RFC3339Nano)
		}
		if from != nil {
			m.EventFrom = from.Format(time.RFC3339Nano)
		}
		if to != nil {
			m.EventTo = to.Format(time.RFC3339Nano)
		}
		if precision != "unknown" {
			m.EventPrecision = precision
		}
		indices[m.ID] = len(result)
		ids = append(ids, m.ID)
		result = append(result, m)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return result, nil
	}
	// Evidence is needed by both workspace cards and model callers. Preserve the
	// source deduplication while showing the quoted location, including long-message tails.
	rows, err = tx.Query(ctx, `SELECT DISTINCT ON(e.target_id::text,v.source_id::text,v.version) e.target_id::text,v.source_id::text,v.version,v.title,substring(v.body FROM greatest(0,coalesce((e.locator->>'start_rune')::int,0))+1 FOR 400),rv.recorded_at,coalesce(sr.short_id,0)
 FROM evidence e JOIN source_versions v ON(v.owner_id,v.source_id,v.version)=(e.owner_id,e.source_id,e.source_version)
 JOIN record_versions rv ON(rv.owner_id,rv.record_id,rv.version)=(v.owner_id,v.source_id,v.version)
 LEFT JOIN owner_memory_records sr ON(sr.owner_id,sr.id)=(v.owner_id,v.source_id)
 WHERE e.owner_id=$1 AND e.target_id=ANY($2::uuid[]) AND `+sourceVisible+` AND ($3 OR EXISTS(SELECT 1 FROM record_grants g WHERE g.owner_id=v.owner_id AND g.record_id=v.source_id AND g.principal_id=$4))
 ORDER BY e.target_id::text,v.source_id::text,v.version,coalesce((e.locator->>'start_rune')::int,0)`, string(scope.OwnerID), ids, scope.IsOwner, scope.PrincipalID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var ref workspace.SourceRef
		var at time.Time
		if err := rows.Scan(&id, &ref.SourceID, &ref.Version, &ref.Label, &ref.Excerpt, &at, &ref.ShortID); err != nil {
			rows.Close()
			return nil, err
		}
		ref.ShortCode = memory.FormatPointer(memory.SourceKind, ref.ShortID)
		ref.At = at.UTC().Format(time.RFC3339Nano)
		i := indices[id]
		result[i].Sources = append(result[i].Sources, ref)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	// Model callers need mentions below, but not history or grant details.
	if !currentOnly && (scope.IsOwner || !opts.Query.Retired) {
		rows, err = tx.Query(ctx, `SELECT c.claim_id::text,rv.recorded_at,rv.actor,c.value #>> '{}',c.reason FROM claim_revisions c JOIN record_versions rv
	 ON(rv.owner_id,rv.record_id,rv.version)=(c.owner_id,c.claim_id,c.version) WHERE c.owner_id=$1 AND c.claim_id=ANY($2::uuid[]) ORDER BY c.claim_id,c.version`, string(scope.OwnerID), ids)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			var v workspace.MemoryVersion
			var at time.Time
			if err := rows.Scan(&id, &at, &v.By, &v.Text, &v.Reason); err != nil {
				rows.Close()
				return nil, err
			}
			v.At = at.UTC().Format(time.RFC3339Nano)
			i := indices[id]
			result[i].Versions = append(result[i].Versions, v)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		rows, err = tx.Query(ctx, `SELECT record_id::text,principal_id FROM record_grants WHERE owner_id=$1 AND record_id=ANY($2::uuid[]) ORDER BY record_id,principal_id`, string(scope.OwnerID), ids)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, agent string
			if err := rows.Scan(&id, &agent); err != nil {
				rows.Close()
				return nil, err
			}
			i := indices[id]
			result[i].VisibleTo = append(result[i].VisibleTo, agent)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	if err := FillMemoryStatusesTx(ctx, tx, scope.OwnerID, result); err != nil {
		return nil, err
	}
	if opts.Legacy {
		return result, nil
	}

	rows, err = tx.Query(ctx, `SELECT cm.claim_id::text,cm.claim_version,cm.entity_id::text,CASE WHEN `+entityVisible+` THEN ev.name END AS visible_name,cm.role,er.version FROM claim_mentions cm
 JOIN owner_memory_records er ON(er.owner_id,er.id)=(cm.owner_id,cm.entity_id) AND er.state='active'
 JOIN entity_versions ev ON(ev.owner_id,ev.entity_id,ev.version)=(er.owner_id,er.id,er.version)
 WHERE cm.owner_id=$1 AND cm.claim_id=ANY($2::uuid[]) ORDER BY cm.claim_id,cm.role,visible_name,cm.entity_id`, string(scope.OwnerID), ids)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var version int
		var mention workspace.MemoryMention
		var name *string
		var entityVersion int
		if err := rows.Scan(&id, &version, &mention.EntityID, &name, &mention.Role, &entityVersion); err != nil {
			rows.Close()
			return nil, err
		}
		i := indices[id]
		if result[i].Version == version {
			group := kernel.OneOf(mention.Role, "project", "topic", "area")
			if name == nil {
				modelcall.CountFilteredRef(ctx, memory.Ref{ID: memory.ID(mention.EntityID), Kind: memory.EntityKind, Version: entityVersion})
				// Keep only a policy key needed by the downstream sensitive-group
				// check. Hiding its name must not make the claim less restricted.
				if !group || !polConfigured || !pol.IsSensitiveMemory([]string{"entity:" + mention.EntityID}, nil) {
					continue
				}
			} else {
				mention.Name = *name
			}
			if group {
				result[i].Groups = append(result[i].Groups, workspace.MemoryGroup{EntityID: mention.EntityID, Name: mention.Name, Type: mention.Role})
			} else {
				result[i].Mentions = append(result[i].Mentions, mention)
			}
		}
	}
	err = rows.Err()
	rows.Close()
	if err == nil && polConfigured && len(pol.Decay.GroupOverrides) > 0 {
		for i := range result {
			if i >= len(decays) || result[i].Pinned {
				continue
			}
			d := decays[i]
			customDays := 0.0
			if d.halfLife > 0 && math.Abs(d.halfLife-2592000) > 60 {
				customDays = d.halfLife / 86400
			}
			gKeys := make([]string, 0, len(result[i].Groups)+1)
			for _, g := range result[i].Groups {
				if g.EntityID != "" {
					gKeys = append(gKeys, "entity:"+g.EntityID)
				}
			}
			if result[i].Category != "" && result[i].Category != "unknown" {
				gKeys = append(gKeys, "self:"+result[i].Category)
			}
			days, pinned := pol.EffectiveHalfLife(d.layer, customDays, result[i].Pinned, gKeys)
			effStability := d.stability
			if pol.Decay.ReinforcementCap > 0 && effStability > pol.Decay.ReinforcementCap {
				effStability = pol.Decay.ReinforcementCap
			}
			result[i].HalfLifeDays = days
			if pinned {
				result[i].Exposure = 1
			} else {
				result[i].Exposure = math.Exp2(-math.Max(0, time.Since(d.last).Seconds()) / (days * 86400 * effStability))
			}
		}
	}
	return result, err
}

func validateMemoryQuery(q *workspace.MemoryQuery) error {
	if q.Drawer != "" && memorypolicy.DrawerRank(q.Drawer) < 0 {
		return memory.ErrInvalid
	}
	if q.Limit == 0 {
		q.Limit = 50
	}
	if q.Limit < 1 {
		return memory.ErrInvalid
	}
	q.Limit = min(q.Limit, 100)
	if q.Trust != "" && !kernel.OneOf(q.Trust, "stated", "repeated", "tentative", "reported", "inferred") {
		return memory.ErrInvalid
	}
	if q.RetiredBy != "" && (!q.Retired || !memory.ID(q.RetiredBy).Valid()) {
		return memory.ErrInvalid
	}
	if q.Entity != "" && !memory.ID(q.Entity).Valid() || q.Project != "" && !memory.ID(q.Project).Valid() || q.Group != "" && !memory.ID(q.Group).Valid() {
		return memory.ErrInvalid
	}
	if q.Category != "" && !organize.ValidCategory(q.Category) {
		return memory.ErrInvalid
	}
	if q.Nature != "" && !kernel.OneOf(q.Nature, "fact", "preference", "decision", "intention", "plan") {
		return memory.ErrInvalid
	}
	if q.Epistemic != "" && !kernel.OneOf(q.Epistemic, "confirmed", "sourced", "inferred") {
		return memory.ErrInvalid
	}
	var from, to time.Time
	for _, item := range []struct {
		raw string
		out *time.Time
	}{{q.From, &from}, {q.To, &to}} {
		if item.raw != "" {
			parsed, err := time.Parse(time.RFC3339Nano, item.raw)
			if err != nil {
				parsed, err = time.Parse("2006-01-02", item.raw)
			}
			if err != nil {
				return memory.ErrInvalid
			}
			*item.out = parsed
		}
	}
	if !from.IsZero() && !to.IsZero() && !to.After(from) {
		return memory.ErrInvalid
	}
	return nil
}

func (s *Reader) ListMemories(ctx context.Context, scope memory.Scope, q workspace.MemoryQuery) (workspace.MemoryPage, error) {
	out := workspace.MemoryPage{Items: []workspace.Memory{}}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if err := validateMemoryQuery(&q); err != nil {
		return out, err
	}
	if q.Retired {
		return s.listRetiredMemories(ctx, scope, q)
	}
	opts := MemoryReadOptions{Query: q, Limit: q.Limit + 1}
	if q.Cursor != "" {
		data, err := base64.RawURLEncoding.DecodeString(q.Cursor)
		if err != nil || len(data) > 1024 {
			return out, memory.ErrInvalid
		}
		var cursor MemoryCursor
		if modelcall.DecodeStrict(data, &cursor) != nil || !memory.ID(cursor.ID).Valid() || cursor.At.IsZero() || cursor.Snapshot.IsZero() {
			return out, memory.ErrInvalid
		}
		opts.Before = &cursor
		opts.Snapshot = cursor.Snapshot
	}
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := resolveMemoryEntityFiltersTx(ctx, tx, scope.OwnerID, &opts); err != nil {
			return err
		}
		if q.Trust != "" {
			// Compiling the correlated derived predicate costs more than executing a
			// paged interactive list. This setting is local to this read transaction.
			if _, err := tx.Exec(ctx, "SET LOCAL jit=off"); err != nil {
				return err
			}
		}
		if opts.Snapshot.IsZero() {
			if err := tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&opts.Snapshot); err != nil {
				return err
			}
		}
		if q.Trust != "" {
			var err error
			out.Total, opts.IDs, err = trustedMemoryIDsTx(ctx, tx, scope, opts)
			if err != nil {
				return err
			}
			opts.Query.Trust = ""
		} else {
			countOpts := opts
			countOpts.Before = nil
			where, args := MemoryWhere(scope, false, countOpts)
			if err := tx.QueryRow(ctx, "SELECT count(*)"+MemoryJoins+where, args...).Scan(&out.Total); err != nil {
				return err
			}
		}
		items, err := s.ReadMemoriesTx(ctx, tx, scope, false, opts)
		if err != nil {
			return err
		}
		if len(items) > q.Limit {
			items = items[:q.Limit]
			last := items[len(items)-1]
			var at time.Time
			if err := tx.QueryRow(ctx, "SELECT updated_at FROM owner_memory_records WHERE owner_id=$1 AND id=$2", string(scope.OwnerID), last.ID).Scan(&at); err != nil {
				return err
			}
			data, err := json.Marshal(MemoryCursor{At: at, ID: last.ID, Snapshot: opts.Snapshot})
			if err != nil {
				return err
			}
			out.Next = base64.RawURLEncoding.EncodeToString(data)
		}
		out.Items = items
		return nil
	})
	return out, err
}

func (s *Reader) GetMemory(ctx context.Context, scope memory.Scope, id string) (workspace.Memory, error) {
	var out workspace.Memory
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	if !memory.ID(id).Valid() {
		return out, memory.ErrInvalid
	}
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		items, err := s.ReadMemoriesTx(ctx, tx, scope, false, MemoryReadOptions{ID: id})
		if err != nil {
			return err
		}
		if len(items) == 0 {
			return memory.ErrNotFound
		}
		out = items[0]
		return nil
	})
	return out, err
}

func (s *Reader) MemoryFacets(ctx context.Context, scope memory.Scope) (workspace.MemoryFacets, error) {
	out := workspace.MemoryFacets{People: []workspace.MemoryFacet{}, Places: []workspace.MemoryFacet{}, Groups: []workspace.MemoryGroupFacet{}}
	if err := kernel.RequireOwner(scope); err != nil {
		return out, err
	}
	rows, err := s.Pool.Query(ctx, `WITH counts AS(
 SELECT cm.entity_id,cm.role,ev.entity_type,ev.name,count(DISTINCT cm.claim_id) AS n FROM claim_mentions cm
 JOIN owner_memory_records r ON(r.owner_id,r.id,r.version)=(cm.owner_id,cm.claim_id,cm.claim_version) AND r.state='active'
 JOIN owner_memory_records er ON(er.owner_id,er.id)=(cm.owner_id,cm.entity_id) AND er.state='active'
 JOIN entity_versions ev ON(ev.owner_id,ev.entity_id,ev.version)=(er.owner_id,er.id,er.version)
 WHERE cm.owner_id=$1 AND cm.role IN('person','place','project','topic','area') AND claim_source_is_current($1,cm.claim_id,cm.claim_version,now())
 AND `+CurrentMemorySQL("cm.owner_id", "cm.claim_id")+`
 GROUP BY cm.entity_id,cm.role,ev.entity_type,ev.name), expanded AS(
 SELECT entity_id,role,name,CASE WHEN role='topic' AND entity_type IN('place','organization') THEN (
 SELECT count(*) FROM owner_memory_records member JOIN claim_revisions revision
 ON(revision.owner_id,revision.claim_id,revision.version)=(member.owner_id,member.id,member.version)
 WHERE member.owner_id=$1 AND member.state='active' AND member.kind='claim'
 AND claim_source_is_current($1,member.id,member.version,now()) AND `+CurrentMemorySQL("member.owner_id", "member.id")+`
 AND (revision.subject_id=counts.entity_id OR EXISTS(SELECT 1 FROM claim_mentions mention
 WHERE (mention.owner_id,mention.claim_id,mention.claim_version)=(member.owner_id,member.id,member.version) AND mention.entity_id=counts.entity_id)))
 ELSE n END AS n FROM counts), ranked AS(
 SELECT *,row_number() OVER(PARTITION BY role ORDER BY n DESC,name,entity_id) AS ordinal FROM expanded)
 SELECT entity_id::text,name,n,role FROM ranked WHERE ordinal<=50 OR role IN('project','topic','area') ORDER BY role,ordinal`, string(scope.OwnerID))
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var f workspace.MemoryFacet
		var role string
		if err := rows.Scan(&f.EntityID, &f.Name, &f.Count, &role); err != nil {
			return out, err
		}
		if role == "person" {
			out.People = append(out.People, f)
		} else if role == "place" {
			out.Places = append(out.Places, f)
		} else {
			out.Groups = append(out.Groups, workspace.MemoryGroupFacet{EntityID: f.EntityID, Name: f.Name, Type: role, Count: f.Count})
		}
	}
	return out, rows.Err()
}
