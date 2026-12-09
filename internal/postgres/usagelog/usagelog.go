// Package usagelog is the storage of the usage records of model calls and of the owner's view of them.
package usagelog

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
)

// CallLink pairs a usage row with its linked call identity and payload availability.
type CallLink struct {
	CallID     string
	HasPayload bool
}

// Usage works on the store's core.
type Usage struct {
	*kernel.DB
	CallLinks func(ctx context.Context, tx pgx.Tx, owner memory.ID, usageIDs []string) (map[string]CallLink, error)
}
