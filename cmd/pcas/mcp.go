package main

import (
	"context"
	"errors"
	"flag"
	"os"

	"github.com/soaringjerry/PCAS/internal/app"
	"github.com/soaringjerry/PCAS/internal/app/stagelimits"
	"github.com/soaringjerry/PCAS/internal/mcp"
	"github.com/soaringjerry/PCAS/internal/postgres"
)

func mcpCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("mcp", flag.ContinueOnError)
	var key string
	flags.StringVar(&key, "key", "", "MCP bearer key (defaults to PCAS_MCP_KEY)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if key == "" {
		key = os.Getenv("PCAS_MCP_KEY")
	}
	if key == "" || flags.NArg() != 0 {
		return errors.New("usage: pcas mcp [--key KEY] with PCAS_MCP_KEY or --key")
	}
	var server mcp.Server
	endpoint := os.Getenv("PCAS_MCP_URL")
	if endpoint == "" {
		dsn := os.Getenv("PCAS_DATABASE_URL")
		if dsn == "" {
			return errors.New("PCAS_DATABASE_URL or PCAS_MCP_URL is required")
		}
		db, err := postgres.Open(ctx, dsn, stagelimits.Hourly())
		if err != nil {
			return err
		}
		defer db.Close()
		if err := db.CheckSchema(ctx); err != nil {
			return err
		}
		server.Store = app.MCP(app.Compose(db, nil))
	}
	return server.Stdio(ctx, os.Stdin, os.Stdout, key, endpoint)
}
