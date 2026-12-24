package activitystore

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/usagelog"
	"github.com/soaringjerry/PCAS/internal/workspace/activity"
)

func (s *Activity) UsageCallReplay(ctx context.Context, scope memory.Scope, usageID string) (activity.ObserveReplayBundle, error) {
	var input activity.ReplayInput
	err := s.withReplayInput(ctx, scope, usageID, false, func(_ pgx.Tx, in activity.ReplayInput, _ []replaySelection) error {
		input = in
		return nil
	})
	if err != nil {
		return activity.ObserveReplayBundle{}, err
	}
	return activity.BuildReplayBundle(input), nil
}

// A record read rebuilds the association and its current access checks in
// the same repeatable-read snapshot used to fetch the requested text.
func (s *Activity) withReplayInput(ctx context.Context, scope memory.Scope, usageID string, inspect bool, consume func(pgx.Tx, activity.ReplayInput, []replaySelection) error) error {
	return s.withUsageCallTrace(ctx, scope, usageID, func(tx pgx.Tx, trace usageCallTrace) error {
		var in activity.ReplayInput
		u := trace.Call
		in.ID, in.At, in.ExecutionTiming = string(u.ID), u.At, u.ExecutionTiming
		in.Summary = activity.ReplaySummary{Kind: u.Purpose, Model: u.Model, Status: "unknown", InputTokens: u.InputTokens, CachedInputTokens: u.CachedInputTokens, OutputTokens: u.OutputTokens, CostUSD: u.Cost}
		if u.DurationMS != nil {
			in.Summary.DurationMS = *u.DurationMS
		}
		if trace.Turn != nil {
			in.Query = trace.Turn.Question
		} else if trace.Run != nil {
			in.Query = trace.Run.Prompt
		}
		in.Actions = len(trace.Actions)
		var aliases map[memory.Ref]string
		if inv := trace.Invocation; inv != nil {
			in.Summary.Status, in.Summary.Role = inv.Outcome, inv.RoutingRole
			if inv.Stage == "answer" && len(inv.RecallLinks) > 0 && json.Unmarshal(inv.RecallLinks, &in.RecallLinks) != nil {
				in.RecallLinks = nil
				in.Incomplete = true
			}
			if in.Summary.Model == "" {
				in.Summary.Model = inv.Model
			}
			in.Incomplete = in.Incomplete || len(inv.Gaps) > 0
			comparison, review, err := cacheXRayTx(ctx, tx, scope.OwnerID, inv.ID, "", true)
			if err != nil {
				return err
			}
			report := activity.BuildCacheXRay(comparison)
			in.CacheXRay = &report
			in.PromptJSON, in.RequestMeta = review, comparison.Current.RequestMeta
			if inv.Stage == "answer" {
				in.ReadContextEvents()
			}
			if len(inv.InputMarks) > 0 {
				var marks []memory.InputMark
				if json.Unmarshal(inv.InputMarks, &marks) == nil {
					refs := make([]memory.Ref, len(u.Refs))
					for i, ref := range u.Refs {
						if !ref.Deleted {
							refs[i] = ref.Ref
						}
					}
					in.LocateInputMarks(comparison.Current, refs, marks)
				}
			}
			var prompt struct{ JEV *contextbuilder.JEVTrace }
			if len(review) > 0 && json.Unmarshal(review, &prompt) == nil && prompt.JEV != nil && prompt.JEV.Fallback == "" && len(prompt.JEV.Candidates) != 0 {
				in.LocateCandidates(comparison.Current, prompt.JEV)
				aliases, err = replayReaderRefsTx(ctx, tx, scope.OwnerID, &trace, prompt.JEV)
				if err != nil {
					return err
				}
			}
		}
		// Append reader-only candidates and tool-only references separately
		// so a later investigation never becomes a prompt dependency.
		toolStart := len(trace.Call.Refs)
		if inv := trace.Invocation; inv != nil && len(inv.ToolRefs) > 0 {
			if json.Unmarshal(inv.ToolRefs, &in.ToolRefs) != nil || in.ToolRefs == nil {
				in.ToolRefs = [][]memory.Ref{}
			} else if err := replayToolRefsTx(ctx, tx, scope.OwnerID, &trace, in.ToolRefs); err != nil {
				return err
			} else if len(inv.ToolLinks) > 0 && json.Unmarshal(inv.ToolLinks, &in.ToolLinks) != nil {
				in.ToolLinks = nil
			}
		}
		contextStart := len(trace.Call.Refs)
		if err := appendContextRefs(ctx, tx, scope.OwnerID, &trace, &in); err != nil {
			return err
		}
		index := replayIndex{owner: scope.OwnerID, usage: u.ID, inspect: inspect}
		if err := replayReferencesTx(ctx, tx, scope.OwnerID, trace, len(u.Refs), toolStart, contextStart, aliases, &in, &index); err != nil {
			return err
		}
		return consume(tx, in, index.entries)
	})
}

func replayToolRefsTx(ctx context.Context, tx pgx.Tx, owner memory.ID, trace *usageCallTrace, calls [][]memory.Ref) error {
	seen := map[memory.ID]bool{}
	for _, ref := range trace.Call.Refs {
		seen[ref.ID] = true
	}
	var extra []traceCallRef
	for _, call := range calls {
		for _, ref := range call {
			if !seen[ref.ID] && ref.ID.Valid() && ref.Version > 0 && (ref.Kind == memory.ClaimKind || ref.Kind == memory.SourceKind) {
				extra = append(extra, traceCallRef{Ref: ref})
				seen[ref.ID] = true
			}
		}
	}
	if len(extra) > 0 {
		if err := usagelog.ResolveCallRefsTx(ctx, tx, owner, 120, extra); err != nil {
			return err
		}
		trace.Call.Refs = append(trace.Call.Refs, extra...)
	}
	return nil
}

// judgeEvidence submits one reference per candidate, in prompt order. A
// deduplicated or conflicting journal is insufficient to recover that mapping.
// Shadow readers are never the decision maker. Do not use a nearby turn,
// similarity of previews, or the order of references on the final answer.
func replayReaderRefsTx(ctx context.Context, tx pgx.Tx, owner memory.ID, trace *usageCallTrace, review *contextbuilder.JEVTrace) (map[memory.Ref]string, error) {
	inv := trace.Invocation
	if trace.Call.TurnID == nil || inv.Stage != "answer" {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `SELECT p.model_input,u.memory_refs
 FROM model_calls c
 JOIN model_usage u ON (u.owner_id,u.id)=(c.owner_id,c.usage_id)
 JOIN model_call_payloads p ON (p.owner_id,p.call_id)=(c.owner_id,c.id)
 WHERE c.owner_id=$1 AND c.execution_id=$2::uuid AND c.root_execution_id=$3::uuid
 AND u.turn_id=$4::uuid AND c.stage IN ('reader:jev','reader:jev:canary')
 AND c.outcome='returned' AND p.model_input IS NOT NULL`,
		string(owner), inv.ExecutionID, inv.RootExecutionID, *trace.Call.TurnID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	expected := review.Prompt()
	var matched []memory.Ref
	for rows.Next() {
		var input string
		var refs []memory.Ref
		if err := rows.Scan(&input, &refs); err != nil {
			return nil, err
		}
		if input != expected {
			continue
		}
		if len(refs) != len(review.Candidates) || matched != nil && !slices.Equal(matched, refs) {
			return nil, nil
		}
		matched = refs
	}
	if err := rows.Err(); err != nil || len(matched) == 0 {
		return nil, err
	}
	aliases := make(map[memory.Ref]string, len(matched))
	seen := make(map[string]bool, len(matched))
	var extra []traceCallRef
	for i, ref := range matched {
		c := review.Candidates[i]
		if !ref.ID.Valid() || ref.Version < 1 || seen[c.ID] || aliases[ref] != "" || !strings.HasPrefix(c.Line, c.ID+" | ") {
			return nil, nil
		}
		seen[c.ID], aliases[ref] = true, c.ID
		if !slices.ContainsFunc(trace.Call.Refs, func(r traceCallRef) bool { return r.ID == ref.ID }) {
			extra = append(extra, traceCallRef{Ref: ref})
		}
	}
	// Dropped candidates are absent from the answer. Apply the same current
	// owner, active-record and drawer checks before displaying any preview.
	if len(extra) > 0 {
		if err := usagelog.ResolveCallRefsTx(ctx, tx, owner, 120, extra); err != nil {
			return nil, err
		}
		trace.Call.Refs = append(trace.Call.Refs, extra...)
	}
	return aliases, nil
}

type resolvedReplayRef struct {
	ref         activity.ReplayReference
	dbKind      string
	selfKind    string
	graphKind   string
	version     int
	previewOnly bool
}

// Resolve current drawers in the trace snapshot across both owner_memory_records
// and self_memory_records, and pull 1-hop self_memory_records leaf attachments
// for activated entities so the consciousness lane lights up without leaking diary text.
func replayReferencesTx(ctx context.Context, tx pgx.Tx, owner memory.ID, trace usageCallTrace, answerCount, toolStart, contextStart int, aliases map[memory.Ref]string, in *activity.ReplayInput, index *replayIndex) error {
	ids := []string{}
	var filtered []memory.Ref
	if inv := trace.Invocation; index.inspect && inv != nil && len(inv.FilteredRefs) > 0 {
		if json.Unmarshal(inv.FilteredRefs, &filtered) != nil {
			filtered = nil
		}
		for _, r := range filtered {
			if r.ID.Valid() && r.Version > 0 {
				ids = append(ids, string(r.ID))
			}
		}
	}
	if index.inspect {
		for _, e := range in.ContextEvents {
			if e.Action == "block" && e.Reason == "vault_blocked" && !slices.Contains(filtered, e.Ref) {
				filtered = append(filtered, e.Ref)
				ids = append(ids, string(e.Ref.ID))
			}
		}
	}
	entityIDs := []string{}
	planVersions := map[string]int{}
	for _, e := range in.ContextEvents {
		if e.Source == "plan_entity" && e.Ref.Kind == memory.EntityKind {
			planVersions[string(e.Ref.ID)] = e.Ref.Version
		}
	}
	for _, group := range trace.PlanGroups {
		if id := strings.TrimPrefix(group.Key, "entity:"); group.Kind == "entity" && memory.ID(id).Valid() {
			ids = append(ids, id)
			entityIDs = append(entityIDs, id)
		}
	}
	source := func(index int) string {
		if index >= contextStart {
			return "context"
		}
		if index >= toolStart {
			return "tool"
		}
		if index < answerCount {
			return "reference"
		}
		return "candidate"
	}
	for i, ref := range trace.Call.Refs {
		if ref.Deleted {
			if i < answerCount || aliases[ref.Ref] != "" {
				in.MissingReference(source(i), aliases[ref.Ref])
			}
			continue
		}
		ids = append(ids, string(ref.ID))
	}
	if len(ids) == 0 {
		return nil
	}
	// Match the graph's current visible entity types. A claim or source
	// identity can match edge evidence, never a graph node by name.
	rows, err := tx.Query(ctx, `SELECT r.id::text,r.kind,r.memory_origin,
 CASE WHEN owner_has_vault_records(r.owner_id) AND EXISTS (SELECT 1 FROM owner_vault_refs v WHERE (v.owner_id,v.id)=(r.owner_id,r.id))
 THEN 'vault' ELSE r.privacy_drawer END,
 '' AS self_kind,
 CASE
   WHEN r.state<>'active' OR rv.state IS DISTINCT FROM 'active' THEN ''
   WHEN r.kind='entity' AND coalesce(ev.disambiguation->>'hidden_in_graph','false')<>'true' THEN
     CASE WHEN ev.entity_type='place' THEN 'place'
          WHEN ev.entity_type IN ('project','area','organization','person','topic') THEN 'entity'
          ELSE '' END
   WHEN r.kind='claim' AND cl.retired='' THEN 'claim'
   WHEN r.kind='source' THEN 'source'
   ELSE '' END AS graph_kind, r.version,
 CASE
   WHEN r.state<>'active' OR rv.state IS DISTINCT FROM 'active' THEN false
   WHEN r.kind='chunk' THEN EXISTS (
     SELECT 1 FROM chunks ch JOIN owner_sources s
       ON (s.owner_id,s.id,s.version)=(ch.owner_id,ch.source_id,ch.source_version)
     WHERE (ch.owner_id,ch.id,ch.version)=(r.owner_id,r.id,r.version)
       AND s.state='active' AND s.privacy_drawer IN ('public','work'))
   WHEN r.kind='episode' THEN EXISTS (
     SELECT 1 FROM episodes e WHERE (e.owner_id,e.id,e.version)=(r.owner_id,r.id,r.version) AND btrim(e.title)<>'')
   WHEN r.kind='summary' THEN EXISTS (
     SELECT 1 FROM derived_views d JOIN derived_dependencies dep
       ON (dep.owner_id,dep.view_id,dep.view_version)=(d.owner_id,d.id,d.version)
     LEFT JOIN owner_memory_records m
       ON (m.owner_id,m.id,m.version)=(dep.owner_id,dep.dependency_id,dep.dependency_version)
     WHERE (d.owner_id,d.id,d.version)=(r.owner_id,r.id,r.version) AND NOT d.stale
     HAVING bool_and(m.id IS NOT NULL AND m.state='active' AND m.privacy_drawer IN ('public','work')
       AND (NOT owner_has_vault_records(r.owner_id) OR NOT EXISTS (
         SELECT 1 FROM owner_vault_refs v WHERE (v.owner_id,v.id)=(m.owner_id,m.id)))))
   ELSE false END AS preview_only
 FROM owner_memory_records r
 LEFT JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 LEFT JOIN entity_versions ev ON r.kind='entity' AND (ev.owner_id,ev.entity_id,ev.version)=(r.owner_id,r.id,r.version)
 LEFT JOIN claims cl ON r.kind='claim' AND (cl.owner_id,cl.id)=(r.owner_id,r.id)
 WHERE r.owner_id=$1 AND r.id=ANY($2::uuid[])
 UNION ALL
 SELECT r.id::text,r.kind,r.memory_origin,r.privacy_drawer,coalesce(c.scope->>'self_kind','') AS self_kind,'',r.version,false
 FROM self_memory_records r
 LEFT JOIN claim_revisions c ON (c.owner_id,c.claim_id,c.version)=(r.owner_id,r.id,r.version)
 WHERE r.owner_id=$1 AND r.id=ANY($2::uuid[])
 UNION ALL
 SELECT DISTINCT ON (ch.id) ch.id::text,'chunk',s.memory_origin,
 CASE WHEN owner_has_vault_records(s.owner_id) AND EXISTS (SELECT 1 FROM owner_vault_refs v WHERE (v.owner_id,v.id)=(s.owner_id,s.id))
 THEN 'vault' ELSE s.privacy_drawer END,
 '' AS self_kind,'',ch.version,false
 FROM chunks ch JOIN owner_sources s ON (s.owner_id,s.id)=(ch.owner_id,ch.source_id)
 WHERE ch.owner_id=$1 AND ch.id=ANY($2::uuid[])
   AND NOT EXISTS (SELECT 1 FROM owner_memory_records r WHERE (r.owner_id,r.id)=(ch.owner_id,ch.id))`, string(owner), ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	refs := make(map[string]resolvedReplayRef, len(ids))
	for rows.Next() {
		var id string
		var item resolvedReplayRef
		if err := rows.Scan(&id, &item.dbKind, &item.ref.Origin, &item.ref.Privacy, &item.selfKind, &item.graphKind, &item.version, &item.previewOnly); err != nil {
			return err
		}
		item.ref.Kind = item.dbKind
		if item.selfKind != "" {
			item.ref.Kind = item.selfKind
		}
		refs[id] = item
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, e := range in.ContextEvents {
		id := string(e.Ref.ID)
		item, ok := refs[id]
		if !ok || item.version != e.Ref.Version || item.dbKind != string(e.Ref.Kind) {
			continue
		}
		if e.Drawer == "vault" || e.Drawer == "private" && item.ref.Privacy != "vault" {
			item.ref.Privacy = e.Drawer
			refs[id] = item
		}
	}
	for _, r := range filtered {
		item, ok := refs[string(r.ID)]
		if ok && item.version == r.Version && item.dbKind == string(r.Kind) &&
			(item.graphKind != "" || item.previewOnly) && item.ref.Privacy == "vault" {
			index.bind(r, "vault", "recorded")
		}
	}
	seen := map[string]bool{}
	add := func(id, kind, preview, entityKey, alias, origin string, version int, path string) {
		if seen[id] {
			return
		}
		item, ok := refs[id]
		if !ok || item.dbKind != kind {
			if origin != "tool" && origin != "context" {
				in.MissingReference(origin, alias)
			}
			return
		}
		seen[id] = true
		ref := item.ref
		ref.Source = origin
		ref.EntityKey = entityKey
		ref.Alias = alias
		// Historical plans only stored an identity. Respect the exact
		// version whenever the turn recorded a directory observation.
		legacyPlan := entityKey != "" && version == 0
		ref.Unavailable = item.graphKind == "" && !item.previewOnly || !legacyPlan && version != item.version
		if len(in.ContextEvents) > 0 {
			ref.RecallRef = memory.Ref{ID: memory.ID(id), Version: version, Kind: memory.Kind(kind)}
			if legacyPlan {
				ref.RecallRef.Version = item.version
			}
		}
		if !ref.Unavailable && version > 0 && version == item.version {
			ref.ReviewPath = path
			record := memory.Ref{ID: memory.ID(id), Version: version, Kind: memory.Kind(kind)}
			switch ref.Privacy {
			case "public", "work":
				ref.DetailKey = index.bind(record, ref.Privacy, "")
			case "private", "vault":
				if len(in.ContextEvents) > 0 && ref.Privacy == "private" {
					ref.DetailKey = index.bind(record, ref.Privacy, "")
					break
				}
				if index.inspect && origin != "tool" {
					index.bind(record, ref.Privacy, "current")
				}
			}
		}
		if item.graphKind != "" && !ref.Unavailable && (ref.Privacy == "public" || ref.Privacy == "work") {
			ref.GraphKey = item.graphKind + ":" + id
			ref.RecallRef = memory.Ref{ID: memory.ID(id), Version: item.version, Kind: memory.Kind(item.dbKind)}
		}
		if origin == "context" {
			in.ContextReferences = append(in.ContextReferences, ref.WithPreview(preview))
			return
		}
		if origin == "tool" {
			if ref.RecallRef.ID.Valid() {
				in.ToolReferences = append(in.ToolReferences, ref.WithPreview(preview))
			}
			return
		}
		in.References = append(in.References, ref.WithPreview(preview))
	}
	for _, group := range trace.PlanGroups {
		if group.Kind == "entity" {
			id := strings.TrimPrefix(group.Key, "entity:")
			add(id, group.Kind, group.Name, group.Key, "", "plan", planVersions[id], "")
		}
	}
	var paths []string
	if inv := trace.Invocation; inv != nil && len(inv.ReviewPaths) > 0 {
		if json.Unmarshal(inv.ReviewPaths, &paths) != nil || len(paths) != answerCount {
			paths = nil
		}
	}
	for i, ref := range trace.Call.Refs {
		if !ref.Deleted {
			var path string
			if i < len(paths) {
				path = paths[i]
			}
			origin := source(i)

			add(string(ref.ID), string(ref.Kind), ref.Text, "", aliases[ref.Ref], origin, ref.Version, path)
		}
	}
	if in.ContextEvents != nil {
		return nil
	}
	if len(entityIDs) > 0 {
		leafRows, err := tx.Query(ctx, `SELECT r.id::text, coalesce(c.scope->>'self_kind',''),
 coalesce((SELECT 'entity:' || m.entity_id::text FROM claim_mentions m
   WHERE (m.owner_id,m.claim_id,m.claim_version)=(r.owner_id,r.id,r.version) AND m.entity_id=ANY($2::uuid[])
   ORDER BY m.entity_id LIMIT 1), '')
 FROM self_memory_records r
 JOIN claim_revisions c ON (c.owner_id,c.claim_id,c.version)=(r.owner_id,r.id,r.version)
 JOIN claims cl ON (cl.owner_id,cl.id)=(r.owner_id,r.id)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 WHERE r.owner_id=$1 AND r.state='active' AND rv.state='active' AND cl.retired=''
   AND EXISTS(SELECT 1 FROM claim_mentions m WHERE (m.owner_id,m.claim_id,m.claim_version)=(r.owner_id,r.id,r.version) AND m.entity_id=ANY($2::uuid[]))
 ORDER BY r.created_at DESC, r.id DESC LIMIT 3`, string(owner), entityIDs)
		if err != nil {
			return err
		}
		defer leafRows.Close()
		for leafRows.Next() {
			var leafID, selfKind, entityKey string
			if err := leafRows.Scan(&leafID, &selfKind, &entityKey); err != nil {
				return err
			}
			if seen[leafID] {
				continue
			}
			seen[leafID] = true
			in.References = append(in.References, activity.ReplayReference{
				Kind:      selfKind,
				Origin:    "system_self",
				EntityKey: entityKey,
			})
		}
		if err := leafRows.Err(); err != nil {
			return err
		}
	}
	return nil
}

// Resolve ledger-only candidates in the same owner snapshot. They may have
// been filtered before the reader and are never answer dependencies.
func appendContextRefs(ctx context.Context, tx pgx.Tx, owner memory.ID, trace *usageCallTrace, in *activity.ReplayInput) error {
	if len(in.ContextEvents) == 0 {
		return nil
	}
	seen := map[memory.ID]bool{}
	for _, r := range trace.Call.Refs {
		seen[r.ID] = true
	}
	var extra []traceCallRef
	for _, e := range in.ContextEvents {
		if e.Source == "self_leaf" || e.Action == "block" {
			continue
		}
		for _, ref := range []memory.Ref{e.Ref, e.ParentRef} {
			if ref.ID.Valid() && !seen[ref.ID] {
				extra = append(extra, traceCallRef{Ref: ref})
				seen[ref.ID] = true
			}
		}
	}
	if len(extra) > 0 {
		if err := usagelog.ResolveCallRefsTx(ctx, tx, owner, 120, extra); err != nil {
			return err
		}
		trace.Call.Refs = append(trace.Call.Refs, extra...)
	}
	return nil
}
