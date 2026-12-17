package intakestore

import (
	"context"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/interpretation/extraction"
	"github.com/soaringjerry/PCAS/internal/postgres/accessstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

// Adjacent context remains bounded, keeps roles, and cannot supply extraction quotes.
func (s *Intake) adjacentContext(ctx context.Context, scope memory.Scope, source memory.SourceResult) ([]map[string]any, error) {
	if kernel.OneOf(source.Source.Connector, "desk", "desk-incomplete") {
		return s.deskExtractionContext(ctx, scope, source.Source.ExternalID)
	}
	out := []map[string]any{}
	if source.Context == nil || source.Context.Conversation == "" {
		return out, nil
	}
	at := source.Source.RecordedAt
	if source.Source.ExpressedAt != nil {
		at = *source.Source.ExpressedAt
	}
	rows, err := s.Pool.Query(ctx, `SELECT v.source_id::text,c.role,c.branch,left(v.body,1200),rv.expressed_at FROM source_contexts c JOIN source_versions v ON(v.owner_id,v.source_id,v.version)=(c.owner_id,c.source_id,c.source_version) JOIN sources src ON(src.owner_id,src.id)=(v.owner_id,v.source_id) JOIN owner_memory_records r ON(r.owner_id,r.id,r.version)=(v.owner_id,v.source_id,v.version) JOIN record_versions rv ON(rv.owner_id,rv.record_id,rv.version)=(v.owner_id,v.source_id,v.version) WHERE c.owner_id=$1 AND c.conversation_key=$2 AND c.source_id!=$3 AND r.state='active' AND rv.state='active' AND ($4 OR EXISTS(SELECT 1 FROM record_grants g WHERE g.owner_id=r.owner_id AND g.record_id=r.id AND g.principal_id=$5)) ORDER BY (src.external_id LIKE '%/'||$6) DESC,abs(extract(epoch from(coalesce(rv.expressed_at,rv.recorded_at)-$7))) LIMIT 6`, string(scope.OwnerID), source.Context.Conversation, string(source.Source.ID), scope.IsOwner, scope.PrincipalID, source.Context.Parent, at)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, role, branch, text string
		var at any
		if err := rows.Scan(&id, &role, &branch, &text, &at); err != nil {
			return out, err
		}
		out = append(out, map[string]any{"id": id, "role": role, "branch": branch, "text": text, "expressed_at": at})
	}
	return out, rows.Err()
}

// Only earlier exchanges in this request's conversation can resolve references.
// Failed/canceled requests have no desk_turns row; their admission metadata still
// identifies the conversation, while all context bodies come from desk_turns.
func (s *Intake) deskExtractionContext(ctx context.Context, scope memory.Scope, request string) ([]map[string]any, error) {
	out := []map[string]any{}
	if !memory.ID(request).Valid() {
		return out, nil
	}
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `WITH anchor AS (
 SELECT t.conversation_id,t.created_at,t.id,o.admission_order FROM desk_turns t
 LEFT JOIN desk_turn_order o ON (o.owner_id,o.request_id)=(t.owner_id,t.request_id)
 WHERE t.owner_id=$1 AND t.request_id=$2
 UNION ALL
 SELECT conversation_id,accepted_at,'ffffffff-ffff-ffff-ffff-ffffffffffff'::uuid,admission_order FROM desk_turn_order
 WHERE owner_id=$1 AND request_id=$2 AND NOT EXISTS(SELECT 1 FROM desk_turns WHERE owner_id=$1 AND request_id=$2)
), recent AS (
 SELECT t.id,t.question,t.answer,t.dependencies,t.agent_id,t.thing_id,t.created_at,
 coalesce(o.accepted_at,t.created_at) AS ordered_at,o.admission_order
 FROM desk_turns t JOIN anchor a ON t.conversation_id=a.conversation_id
 LEFT JOIN desk_turn_order o ON (o.owner_id,o.request_id)=(t.owner_id,t.request_id)
 WHERE t.owner_id=$1 AND t.question<>'' AND (
  (a.admission_order IS NOT NULL AND o.admission_order IS NOT NULL AND o.admission_order<a.admission_order)
  OR ((a.admission_order IS NULL OR o.admission_order IS NULL) AND (t.created_at,t.id)<(a.created_at,a.id)))
 ORDER BY ordered_at DESC,o.admission_order DESC NULLS LAST,t.id DESC LIMIT 6
)
SELECT id::text,left(question,1200),left(answer,1200),dependencies,agent_id,coalesce(thing_id::text,''),created_at
FROM recent ORDER BY ordered_at,admission_order NULLS FIRST,id`, string(scope.OwnerID), request)
		if err != nil {
			return err
		}
		turns, err := verifiedDeskExchanges(ctx, tx, scope, rows)
		if err != nil {
			return err
		}
		for _, turn := range turns {
			for _, message := range []struct{ role, text string }{{"user", turn.question}, {"assistant", turn.answer}} {
				out = append(out, map[string]any{"id": turn.id, "role": message.role, "branch": "current", "text": message.text, "expressed_at": turn.at})
			}
		}
		return nil
	})
	if err == nil {
		var attachmentContext string
		e := s.Pool.QueryRow(ctx, "SELECT coalesce(response->>'attachmentContext','') FROM desk_turns WHERE owner_id=$1 AND request_id=$2", string(scope.OwnerID), request).Scan(&attachmentContext)
		if e != nil && e != pgx.ErrNoRows {
			return out, e
		}
		if attachmentContext != "" {
			out = append(out, map[string]any{"role": "assistant", "branch": "current", "text": BoundedAttachmentText(attachmentContext, 1200), "kind": "attachment_context"})
		}
	}
	return out, err
}

type deskExchange struct {
	id, question, answer string
	run                  workspace.Run
	at                   time.Time
}

// Close the result set before checking each answer's dependencies on the same transaction.
func verifiedDeskExchanges(ctx context.Context, tx pgx.Tx, scope memory.Scope, rows pgx.Rows) ([]deskExchange, error) {
	turns, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (deskExchange, error) {
		var turn deskExchange
		err := row.Scan(&turn.id, &turn.question, &turn.answer, &turn.run.ContextVersions, &turn.run.AgentID, &turn.run.ThingID, &turn.at)
		return turn, err
	})
	if err != nil {
		return nil, err
	}
	for i, turn := range turns {
		if len(turn.run.ContextVersions) > 0 && accessstore.VerifyRunTx(ctx, tx, scope, turn.run) != nil {
			turns[i].answer = OutdatedDeskAnswer
		}
	}
	return turns, nil
}

const archiveEntrySQL = `SELECT EXISTS(SELECT 1 FROM archive_entries WHERE owner_id=$1 AND source_id=$2 AND source_version=$3)`

// Associations can resolve names but never supply evidence for a statement.
type associations struct {
	entries []map[string]any
	known   []string
	seen    map[string]bool
}

func (a *associations) addKnown(text string) {
	if text != "" && !a.seen[text] {
		a.seen[text] = true
		a.known = append(a.known, text)
	}
}

func (s *Intake) associativeContext(ctx context.Context, scope memory.Scope, source memory.SourceResult, adjacent []map[string]any) ([]map[string]any, []string, error) {
	src := source.Source
	if !kernel.OneOf(src.Connector, "capture", "desk", "desk-incomplete", "telegram", "memory-input") ||
		source.Context != nil && (source.Context.Role != "user" || source.Context.Branch == "historical") {
		return nil, nil, nil
	}
	out := associations{seen: make(map[string]bool)}
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		owner := string(scope.OwnerID)
		var imported bool
		if err := tx.QueryRow(ctx, archiveEntrySQL, owner, string(src.ID), src.Version).Scan(&imported); err != nil || imported {
			return err
		}
		at := src.RecordedAt
		if ts := extraction.ExpressedAt(source); ts != nil && !ts.IsZero() {
			at = *ts
		} else if at.IsZero() {
			at = time.Now()
		}
		if kernel.OneOf(src.Connector, "capture", "memory-input", "telegram") && (source.Context == nil || source.Context.Conversation == "") {
			if err := out.recentFocus(ctx, tx, scope, src.ID, at); err != nil {
				return err
			}
		}
		var ctxParts []string
		for _, msg := range adjacent {
			if txt, _ := msg["text"].(string); txt != "" && txt != OutdatedDeskAnswer {
				ctxParts = append(ctxParts, txt)
			}
		}
		for _, entry := range out.entries {
			for _, field := range []string{"question", "answer", "text"} {
				if txt, _ := entry[field].(string); txt != "" && txt != OutdatedDeskAnswer {
					ctxParts = append(ctxParts, txt)
				}
			}
		}
		tokens := memory.SearchTokens(src.Text)
		tokens = tokens[:min(16, len(tokens))]
		if err := out.knownEntities(ctx, tx, owner, src.Text, tokens, strings.Join(ctxParts, "\n")); err != nil {
			return err
		}
		return out.relatedMemories(ctx, tx, owner, tokens, at)
	})
	if err != nil {
		return nil, nil, err
	}
	return out.entries, out.known, nil
}

func (a *associations) recentFocus(ctx context.Context, tx pgx.Tx, scope memory.Scope, id memory.ID, at time.Time) error {
	owner := string(scope.OwnerID)
	from, to := at.Add(-45*time.Minute), at.Add(5*time.Second)
	rows, err := tx.Query(ctx, `
SELECT id::text,left(question,400),left(answer,400),dependencies,agent_id,coalesce(thing_id::text,''),created_at
FROM desk_turns
WHERE owner_id=$1 AND question<>'' AND created_at BETWEEN $2 AND $3
ORDER BY created_at DESC, id DESC LIMIT 3`, owner, from, to)
	if err != nil {
		return err
	}
	turns, err := verifiedDeskExchanges(ctx, tx, scope, rows)
	if err != nil {
		return err
	}
	for _, turn := range turns {
		a.entries = append(a.entries, map[string]any{"kind": "recent_focus", "surface": "secretary",
			"question": turn.question, "answer": turn.answer, "expressed_at": turn.at})
		a.addKnown(turn.question)
		if turn.answer != OutdatedDeskAnswer {
			a.addKnown(turn.answer)
		}
	}
	rows, err = tx.Query(ctx, `
SELECT left(sv.body,400),coalesce(rv.expressed_at,rv.recorded_at) AS at
FROM sources src
JOIN owner_memory_records r ON (r.owner_id,r.id)=(src.owner_id,src.id)
JOIN source_versions sv ON (sv.owner_id,sv.source_id,sv.version)=(r.owner_id,r.id,r.version)
JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
WHERE src.owner_id=$1 AND src.connector IN ('capture','memory-input') AND src.id<>$4
 AND r.state='active' AND rv.state='active' AND coalesce(rv.expressed_at,rv.recorded_at) BETWEEN $2 AND $3
 AND NOT EXISTS (SELECT 1 FROM source_contexts sc WHERE (sc.owner_id,sc.source_id,sc.source_version)=(r.owner_id,r.id,r.version) AND (sc.role<>'user' OR sc.branch='historical'))
 AND NOT EXISTS (SELECT 1 FROM archive_entries ae WHERE (ae.owner_id,ae.source_id,ae.source_version)=(r.owner_id,r.id,r.version))
ORDER BY at DESC, src.id DESC LIMIT 2`, owner, from, to, string(id))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var text string
		var expressed time.Time
		if err := rows.Scan(&text, &expressed); err != nil {
			return err
		}
		a.entries = append(a.entries, map[string]any{"kind": "recent_focus", "surface": "capture", "text": text, "expressed_at": expressed})
		a.addKnown(text)
	}
	return rows.Err()
}

func (a *associations) knownEntities(ctx context.Context, tx pgx.Tx, owner, srcText string, tokens []string, contextText string) error {
	candidates, err := EntityCandidatesTx(ctx, tx, owner)
	if err != nil {
		return err
	}
	ranked := extraction.RankEntities(candidates, srcText, tokens, contextText)
	var entities []map[string]any
	for _, c := range ranked {
		entity := map[string]any{"name": c.Name, "type": c.Type}
		if len(c.Aliases) > 0 {
			entity["aliases"] = c.Aliases[:min(4, len(c.Aliases))]
		}
		if c.CoreProject {
			entity["core_project"] = true
		}
		if c.Mentions > 0 {
			entity["mentions"] = c.Mentions
		}
		if c.NearMatch != "" {
			entity["near_match"] = c.NearMatch
		}
		entities = append(entities, entity)
		a.addKnown(c.Name)
		for _, alias := range c.Aliases {
			a.addKnown(alias)
		}
	}
	if len(entities) > 0 {
		a.entries = append(a.entries, map[string]any{"kind": "known_entities", "entities": entities})
	}
	return nil
}

// The claim writer stores a JSON string with separate confirmation and subject columns.
func (a *associations) relatedMemories(ctx context.Context, tx pgx.Tx, owner string, tokens []string, at time.Time) error {
	rows, err := tx.Query(ctx, `
WITH ranked AS (
 SELECT r.id, cr.subject_id, cr.value->>'subject' AS subject, left(body.text,240) AS text,
        coalesce(rv.expressed_at,rv.recorded_at) AS at, matches.token_matches
 FROM claims c
 JOIN owner_memory_records r ON (r.owner_id,r.id)=(c.owner_id,c.id)
 JOIN claim_revisions cr ON (cr.owner_id,cr.claim_id,cr.version)=(r.owner_id,r.id,r.version)
 JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 LEFT JOIN record_search rs ON (rs.owner_id,rs.record_id,rs.record_version)=(r.owner_id,r.id,r.version)
 CROSS JOIN LATERAL (SELECT coalesce(cr.value->>'text',cr.value #>> '{}','') AS text) body
 CROSS JOIN LATERAL (
  SELECT count(*) AS token_matches FROM unnest($2::text[]) tok
  WHERE strpos(coalesce(rs.search_text,lower(body.text)),tok)>0
 ) matches
 WHERE c.owner_id=$1 AND r.state='active' AND rv.state='active' AND c.retired=''
  AND coalesce(cr.value->>'confirmation',cr.confirmation) IN ('adopted','confirmed')
  AND (matches.token_matches>0 OR coalesce(rv.expressed_at,rv.recorded_at)
       BETWEEN $3::timestamptz - interval '14 days' AND $3::timestamptz + interval '5 minutes')
 ORDER BY token_matches DESC, at DESC, r.id LIMIT 10
)
SELECT ranked.text,coalesce(ranked.subject,ev.name,''),ranked.at
FROM ranked
LEFT JOIN owner_memory_records er ON er.owner_id=$1 AND er.id=ranked.subject_id AND er.state='active'
LEFT JOIN entity_versions ev ON (ev.owner_id,ev.entity_id,ev.version)=(er.owner_id,er.id,er.version)
ORDER BY ranked.token_matches DESC,ranked.at DESC,ranked.id`, owner, tokens, at)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var text, subject string
		var expressed time.Time
		if err := rows.Scan(&text, &subject, &expressed); err != nil {
			return err
		}
		a.entries = append(a.entries, map[string]any{"kind": "related_memory", "text": text, "subject": subject, "expressed_at": expressed})
	}
	return rows.Err()
}

type ExtractedWhen = extraction.When

// EntityCandidatesTx counts each current claim once even if it both names
// the entity as its subject and mentions it in another role.
func EntityCandidatesTx(ctx context.Context, tx pgx.Tx, owner string) ([]extraction.EntityCandidate, error) {
	rows, err := tx.Query(ctx, `
WITH current_claims AS MATERIALIZED (
 SELECT mr.id, mr.version, cr.subject_id
 FROM claims cl
 JOIN owner_memory_records mr ON (mr.owner_id,mr.id)=(cl.owner_id,cl.id)
 JOIN claim_revisions cr ON (cr.owner_id,cr.claim_id,cr.version)=(mr.owner_id,mr.id,mr.version)
 WHERE cl.owner_id=$1 AND cl.retired='' AND mr.state='active'
), memberships AS (
 SELECT subject_id AS entity_id,id AS claim_id FROM current_claims
 UNION
 SELECT cm.entity_id,c.id FROM current_claims c
 JOIN claim_mentions cm ON cm.owner_id=$1 AND cm.claim_id=c.id AND cm.claim_version=c.version
), counts AS (
 SELECT entity_id,count(*) AS n FROM memberships GROUP BY entity_id
)
SELECT ev.name,ev.entity_type,
 (SELECT array_agg(a.alias ORDER BY a.alias) FROM aliases a
  WHERE (a.owner_id,a.entity_id,a.entity_version)=(er.owner_id,er.id,er.version)),
 (EXISTS (SELECT 1 FROM work_items w WHERE w.owner_id=er.owner_id AND w.kind='project'
          AND w.status<>'done' AND lower(btrim(w.title))=lower(btrim(ev.name)))
  OR (ev.entity_type='project' AND ev.disambiguation ? 'work_item_id')) AS core_project,
 coalesce(counts.n,0) AS mentions,er.updated_at
FROM owner_memory_records er
JOIN entity_versions ev ON (ev.owner_id,ev.entity_id,ev.version)=(er.owner_id,er.id,er.version)
LEFT JOIN counts ON counts.entity_id=er.id
WHERE er.owner_id=$1 AND er.kind='entity' AND er.state='active'
 AND ev.entity_type IN ('organization','person','project','place','topic')
 AND NOT EXISTS (SELECT 1 FROM entity_merges m WHERE m.owner_id=er.owner_id AND m.merged_id=er.id AND m.undone_at IS NULL)
ORDER BY (ev.entity_type IN ('project','organization','person')) DESC, core_project DESC,
 mentions DESC,er.updated_at DESC,er.id LIMIT 250`, owner)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (extraction.EntityCandidate, error) {
		var e extraction.EntityCandidate
		err := row.Scan(&e.Name, &e.Type, &e.Aliases, &e.CoreProject, &e.Mentions, &e.UpdatedAt)
		return e, err
	})
}
