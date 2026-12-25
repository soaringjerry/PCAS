package intakestore

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/postgres/accessstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
)

// Pick one current, readable excerpt per source, preserving retrieval rank.
// Recheck only record metadata here: the matched text is already in Recall.
func TeamSourceExcerptsTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, principal string, thingID *string, excerpts []memory.RecallExcerpt, historyRequests []string, maxSegments, maxCharacters int, db ...*kernel.DB) ([]memory.RecallExcerpt, error) {
	ids := []memory.ID{}
	for _, excerpt := range excerpts {
		if excerpt.Kind == memory.SourceKind {
			ids = append(ids, excerpt.ID)
		}
	}
	selected := []memory.RecallExcerpt{}
	if len(ids) == 0 {
		return selected, nil
	}
	visible := "true"
	if principal != "" && !memoryread.CanReadVault(principal, db...) {
		visible = memoryread.OutsideVaultSQL("r.owner_id", "r.id")
	}
	rows, err := tx.Query(ctx, `SELECT r.id::text,r.version,coalesce(r.short_id,0),`+visible+` FROM owner_memory_records r
 JOIN record_versions v ON (v.owner_id,v.record_id,v.version)=(r.owner_id,r.id,r.version)
 WHERE r.owner_id=$1 AND r.id=ANY($2::uuid[]) AND r.kind='source' AND r.state='active' AND v.state='active'
 AND `+accessstore.TeamSourceVisibleSQL("$1", "r.id", "$3", "$4"), string(scope.OwnerID), ids, principal, thingID)
	if err != nil {
		return nil, err
	}
	current := map[memory.Ref]bool{}
	shortIDs := map[memory.Ref]int64{}
	for rows.Next() {
		ref := memory.Ref{Kind: memory.SourceKind}
		var shortID int64
		var allowed bool
		if err := rows.Scan(&ref.ID, &ref.Version, &shortID, &allowed); err != nil {
			rows.Close()
			return nil, err
		}
		if !allowed {
			modelcall.CountFilteredRef(ctx, ref)
			continue
		}
		current[ref] = true
		if shortID > 0 {
			shortIDs[ref] = shortID
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	history := map[string]bool{}
	for _, requestID := range historyRequests {
		if requestID != "" {
			history[strings.ToLower(requestID)] = true
		}
	}
	deskReqIDs := make([]string, 0)
	for _, excerpt := range excerpts {
		if excerpt.Kind == memory.SourceKind && excerpt.Connector == "desk" && !history[strings.ToLower(excerpt.ExternalID)] {
			deskReqIDs = append(deskReqIDs, excerpt.ExternalID)
		}
	}
	undoneDesk, err := DeskTurnsFullyUndoneTx(ctx, tx, scope.OwnerID, deskReqIDs)
	if err != nil {
		return nil, err
	}
	seen := map[memory.ID]bool{}
	seenText := map[string]bool{}
	characters := 0
	omitted := 0
	for _, excerpt := range excerpts {
		if excerpt.Kind != memory.SourceKind {
			continue
		}
		if seen[excerpt.ID] {
			trimHit(ctx, excerpt.Ref, "duplicate", "source")
			continue
		}
		if excerpt.ShortID == 0 {
			excerpt.ShortID = shortIDs[excerpt.Ref]
		}
		if !current[excerpt.Ref] || !excerpt.Readable || strings.TrimSpace(excerpt.Text) == "" || kernel.OneOf(excerpt.Connector, "actions", "corrections", "memory-input") {
			trimHit(ctx, excerpt.Ref, "source_unavailable", "source")
			continue
		}
		if kernel.OneOf(excerpt.Connector, "desk", "capture", "telegram", "desk-incomplete") && history[strings.ToLower(excerpt.ExternalID)] {
			trimHit(ctx, excerpt.Ref, "duplicate", "history")
			continue
		}
		if excerpt.Connector == "desk" && undoneDesk[strings.ToLower(excerpt.ExternalID)] {
			trimHit(ctx, excerpt.Ref, "outdated", "undone")
			continue
		}
		normText := strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(excerpt.Text))), " ")
		if normText != "" && seenText[normText] {
			e := memory.ProbeFrom(ctx)
			e.Ref, e.Actor, e.Reason, e.DuplicateContent = excerpt.Ref, "budget_trim", "duplicate", true
			memory.GatewayFrom(ctx).Evict(e)
			continue
		}
		seen[excerpt.ID] = true
		if normText != "" {
			seenText[normText] = true
		}
		count := len([]rune(excerpt.Text))
		if len(selected) >= maxSegments || characters+count > maxCharacters {
			trimHit(ctx, excerpt.Ref, "over_budget", "excerpt")
			omitted++
			continue
		}
		if !admitHit(ctx, excerpt.Ref, "", false) {
			continue
		}
		selected = append(selected, excerpt)
		characters += count
	}
	if omitted > 0 {
		if err := kernel.StageEvent(ctx, tx, scope.OwnerID, "secretary", "overflow", "source_excerpt_budget", omitted); err != nil {
			return nil, err
		}
	}
	return selected, nil
}
