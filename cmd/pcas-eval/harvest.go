package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"github.com/soaringjerry/PCAS/cmd/pcas-eval/evalfile"
	"github.com/soaringjerry/PCAS/cmd/pcas-eval/harvest"
)

func runHarvest(args []string) error {
	f := flag.NewFlagSet("pcas-eval harvest", flag.ContinueOnError)
	path := f.String("traces", "", "recorded trace JSONL with reviewed lineage")
	dsn := f.String("database-url", "", "PostgreSQL DSN for a read-only snapshot")
	partial := f.Bool("allow-partial", false, "lower the minimum to one eligible sample")
	scores := f.String("judge-passes", "", "optional benchmark _scores.jsonl for JEV")
	out := f.String("out", "/tmp/pcas-lora", "private dataset prefix")
	list := f.String("tracks", strings.Join(harvest.Tracks, ","), "comma-separated specialist tracks")
	minimum := f.Int("min-samples", 500, "minimum eligible distinct examples")
	maximum := f.Int("max-samples", 1500, "total cap across tracks")
	if err := f.Parse(args); err != nil {
		return err
	}
	if (*path == "" && *dsn == "") || *out == "" || f.NArg() != 0 {
		return fmt.Errorf("expected --traces or --database-url and an output prefix")
	}
	if err := evalfile.CheckNew(*out + "_manifest.json"); err != nil {
		return err
	}
	tracks, err := distinctList(*list, harvest.Tracks)
	if err != nil {
		return err
	}
	if *partial {
		*minimum = 1
	}
	var db harvest.Source
	if *dsn != "" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		db = func(emit func(harvest.Trace)) error { return harvestDatabase(ctx, *dsn, emit) }
	}
	return harvest.ExportSources(*path, db, *scores, *out, tracks, *minimum, *maximum)
}
