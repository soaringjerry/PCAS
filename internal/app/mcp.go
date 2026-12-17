package app

import "github.com/soaringjerry/PCAS/internal/postgres/mcpstore"

// MCP binds the local transports to the same owner command executor.
func MCP(db Store) mcpstore.Adapter { return mcpstore.Adapter{Commands: db.Commands} }
