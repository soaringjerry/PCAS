// Package mcpstore adapts scoped MCP calls to owner views and reversible commands.
package mcpstore

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/mcp"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/commandstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/workspacestore"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/memorypolicy"
)

type Adapter struct{ Commands *commandstore.Commands }

var _ mcp.Store = Adapter{}

func owner(k mcp.Key) memory.Scope {
	return memory.Scope{OwnerID: k.OwnerID, PrincipalID: "mcp", IsOwner: true}
}

// A record cannot disclose an out-of-scope original, extracted assertion or chunk.
const allowed = `r.state='active' AND r.privacy_drawer=ANY($2::text[])
 AND NOT EXISTS (SELECT 1 FROM owner_privacy_links l JOIN owner_memory_records linked
 ON linked.owner_id=l.owner_id AND linked.id=CASE WHEN l.id=r.id THEN l.linked_id ELSE l.id END
 WHERE l.owner_id=r.owner_id AND (l.id=r.id OR l.linked_id=r.id)
 AND NOT linked.privacy_drawer=ANY($2::text[]))`

func (s Adapter) Memories(ctx context.Context, k mcp.Key, a mcp.Arguments, recall bool) ([]mcp.Record, error) {
	rows, err := s.Commands.Pool.Query(ctx, `SELECT r.id::text,t.body,r.privacy_drawer,coalesce(c.nature,r.kind),r.memory_origin,r.version
 FROM owner_memory_records r JOIN owner_memory_text t ON (t.owner_id,t.id,t.version)=(r.owner_id,r.id,r.version)
 LEFT JOIN owner_claims cl ON (cl.owner_id,cl.id)=(r.owner_id,r.id)
 LEFT JOIN owner_claim_revisions c ON (c.owner_id,c.claim_id,c.version)=(r.owner_id,r.id,r.version)
 LEFT JOIN owner_sources s ON (s.owner_id,s.id)=(r.owner_id,r.id)
 WHERE r.owner_id=$1 AND `+allowed+`
 AND (r.kind<>'claim' OR (cl.retired='' AND claim_source_is_current(r.owner_id,r.id,r.version,now())))
 AND (s.connector IS NULL OR s.connector NOT IN ('mcp','actions'))
 AND ($3='' OR r.kind=$3 OR c.nature=$3)
 AND ($4='' OR c.scope->>'project_id'=$4)
 AND strpos(lower(t.body),lower($5))>0
 ORDER BY CASE WHEN $6 THEN strpos(lower(t.body),lower($5)) END,r.updated_at DESC,r.id LIMIT $7`,
		string(k.OwnerID), k.AllowedDrawers, a.Kind, a.ProjectID, a.Query, recall, a.Limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[mcp.Record])
}

const visibleItem = `NOT EXISTS (
 SELECT 1 FROM jsonb_array_elements(coalesce(nullif(w.document->'sources','null'),'[]')) src
 WHERE coalesce(src->>'sourceId','')<>'' AND NOT EXISTS(
 SELECT 1 FROM owner_memory_records r WHERE r.owner_id=w.owner_id AND r.id::text=src->>'sourceId' AND ` + allowed + `))
 AND NOT EXISTS(SELECT 1 FROM owner_sources receipt WHERE receipt.owner_id=w.owner_id AND receipt.connector='actions'
 AND receipt.external_id=w.id::text AND NOT receipt.privacy_drawer=ANY($2::text[]))`

func (s Adapter) Items(ctx context.Context, k mcp.Key, kind, id string, a mcp.Arguments) ([]mcp.Item, error) {
	if !k.Allows("work") {
		return nil, memory.ErrForbidden
	}
	rows, err := s.Commands.Pool.Query(ctx, `SELECT document FROM work_items w WHERE w.owner_id=$1 AND `+visibleItem+`
 AND w.kind=$3 AND ($4='' OR w.id::text=$4)
 AND ($5='' OR w.project_id::text=$5) AND ($6='' OR w.status=$6 OR ($6='open' AND w.status IN ('todo','doing','waiting')))
 ORDER BY w.updated_at DESC,w.id LIMIT $7`, string(k.OwnerID), k.AllowedDrawers, kind, id, a.ProjectID, a.Status, a.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []mcp.Item{}
	for rows.Next() {
		var i workspace.Item
		if err := rows.Scan(&i); err != nil {
			return nil, err
		}
		item := mcp.Item{ID: i.ID, Kind: i.Kind, Title: i.Title, Status: i.Status, ProjectID: i.ProjectID, Due: i.Due, Version: i.Version, Notes: i.Notes, Checklist: i.Checklist}
		if kind == "project" {
			item.Notes = i.Goal
		}
		if k.Visible(item) {
			out = append(out, item)
		}
	}
	return out, rows.Err()
}

func (s Adapter) Handover(ctx context.Context, k mcp.Key, id string) (workspace.ProjectHandover, error) {
	var h workspace.ProjectHandover
	err := pgx.BeginTxFunc(ctx, s.Commands.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		h, err = workspacestore.ProjectHandoverTx(ctx, tx, owner(k), id)
		if err != nil {
			return err
		}
		for _, part := range []*[]workspace.ProjectSentence{&h.Conclusion, &h.Blockers, &h.NextSteps} {
			safe := []workspace.ProjectSentence{}
			for _, line := range *part {
				if !k.Visible(mcp.Item{Notes: line.Text}) || len(line.Evidence) == 0 {
					continue
				}
				permitted := false
				for _, ref := range line.Evidence {
					query := ""
					switch ref.Kind {
					case "memory":
						query = `SELECT EXISTS(SELECT 1 FROM owner_memory_records r WHERE r.owner_id=$1 AND r.id=$3 AND ` + allowed + `)`
					case "item":
						query = `SELECT EXISTS(SELECT 1 FROM work_items w WHERE w.owner_id=$1 AND w.id=$3 AND ` + visibleItem + `)`
					}
					if query == "" || !memory.ID(ref.ID).Valid() {
						permitted = false
						break
					}
					if err := tx.QueryRow(ctx, query, string(k.OwnerID), k.AllowedDrawers, ref.ID).Scan(&permitted); err != nil {
						return err
					}
					if !permitted {
						break
					}
				}
				if permitted {
					safe = append(safe, line)
				}
			}
			*part = safe
		}
		return nil
	})
	return h, err
}

func (s Adapter) Execute(ctx context.Context, k mcp.Key, c workspace.Command) (string, error) {
	if !k.AllowWrite || k.RevokedAt != nil {
		return "", memory.ErrForbidden
	}
	switch c.Type {
	case "addTask", "addIdea", "setTaskStatus", "toggleCheck", "setNotes":
		if !k.Allows("work") {
			return "", memory.ErrForbidden
		}
	case "saveMCPMemory":
		_, minimum, _ := memorypolicy.ScoreSensitivity(memorypolicy.SensitivityInput{Text: c.Text})
		if !k.Allows(c.Drawer) || memorypolicy.DrawerRank(c.Drawer) < memorypolicy.DrawerRank(minimum) {
			return "", memory.ErrForbidden
		}
	default:
		return "", memory.ErrForbidden
	}

	write := &commandstore.MCPWrite{Check: func(ctx context.Context, tx pgx.Tx) error {
		var active bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM mcp_keys WHERE owner_id=$1 AND id=$2 AND revoked_at IS NULL AND allow_write AND allowed_drawers=$3::text[] FOR SHARE)`, string(k.OwnerID), string(k.ID), k.AllowedDrawers).Scan(&active); err != nil {
			return err
		}
		if !active {
			return memory.ErrForbidden
		}
		for kind, id := range map[string]string{"task": c.ID, "project": c.ProjectID} {
			if id == "" || kind == "task" && (c.Type == "addTask" || c.Type == "addIdea") {
				continue
			}
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_items w WHERE w.owner_id=$1 AND w.id=$3 AND w.kind=$4 AND `+visibleItem+`)`, string(k.OwnerID), k.AllowedDrawers, id, kind).Scan(&active); err != nil {
				return err
			}
			if !active {
				return memory.ErrForbidden
			}
		}
		return nil
	}}
	ctx = commandstore.WithMCPWrite(kernel.WithActor(ctx, "mcp"), write)
	_, err := s.Commands.ExecuteWith(ctx, owner(k), c, nil)
	if c.Type == "saveMCPMemory" {
		return write.MemoryID, err
	}
	return c.ID, err
}
