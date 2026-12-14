package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/cmd/pcas-eval/bench"
	"github.com/soaringjerry/PCAS/cmd/pcas-eval/fixture"
	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/app"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/worker"
)

const benchmarkAgent = "bench-reader"
const benchmarkVector = "bench-vector"
const snapshotPrefix = "pcas-benchmark-v1:"

type snapshot struct {
	Schema, Reader, Embedding string
	Owners                    map[string]memory.ID
}

// Do not let query parameters override the host or database when a clone
// URI is constructed. A frozen database is identified from postgres, without
// enabling connections to it or connecting to any candidate product data.
func benchmarkAdmin(dsn string) (*pgx.ConnConfig, string, error) {
	u, err := url.Parse(dsn)
	invalid := fmt.Errorf("use a dedicated local postgres:// URI with a pcas_eval_* database and only optional sslmode")
	if err != nil || u.Scheme != "postgres" && u.Scheme != "postgresql" || u.Fragment != "" || u.RawPath != "" {
		return nil, "", invalid
	}
	if !regexp.MustCompile(`^/pcas_eval_[a-z0-9_]{1,53}$`).MatchString(u.Path) {
		return nil, "", invalid
	}
	params, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, "", invalid
	}
	for k := range params {
		if k != "sslmode" {
			return nil, "", invalid
		}
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg.Database != u.Path[1:] || cfg.Host != u.Hostname() || len(cfg.RuntimeParams) > 0 {
		return nil, "", invalid
	}
	local := func(h string) bool { return h == "127.0.0.1" || h == "::1" || h == "localhost" }
	if !local(cfg.Host) {
		return nil, "", invalid
	}
	for _, fb := range cfg.Fallbacks {
		if !local(fb.Host) {
			return nil, "", invalid
		}
	}
	name := cfg.Database
	cfg.Database = "postgres"
	return cfg, name, nil
}

func prepareBenchmark(ctx context.Context, dsn string, qs []bench.Question, models *ai.Registry) error {
	cfg, name, err := benchmarkAdmin(dsn)
	if err != nil {
		return err
	}
	admin, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return fmt.Errorf("cannot connect to local clone administrator")
	}
	defer admin.Close(context.Background())
	var clean bool
	if err = admin.QueryRow(ctx, `SELECT datallowconn AND NOT datistemplate AND shobj_description(oid,'pg_database') IS NULL FROM pg_database WHERE datname=$1`, name).Scan(&clean); err != nil || !clean {
		return fmt.Errorf("expected a new unmarked disposable database")
	}
	db, pool, remove, err := openTemporary(ctx, dsn)
	if err != nil {
		return err
	}
	// Only the new schema belongs to this invocation. Keep it after sealing.
	sealed := false
	defer func() {
		if !sealed {
			remove()
		}
	}()
	store := app.Compose(db, models)
	reader, _ := models.Get(benchmarkAgent)
	vector, _ := models.Get(benchmarkVector)
	snap := snapshot{Reader: reader.Model, Embedding: vector.Model, Owners: map[string]memory.ID{}}
	if err = pool.QueryRow(ctx, "SELECT current_schema()").Scan(&snap.Schema); err != nil {
		return err
	}
	for _, q := range qs {
		if _, ok := snap.Owners[q.History]; ok {
			continue
		}
		sessions, err := q.Sessions()
		if err != nil {
			return err
		}
		// Bootstrap agent grants and timezone with an empty, non-gold corpus.
		seed, err := fixture.Seed(ctx, db, pool, fixture.Corpus{Timezone: "UTC"}, q.At, benchmarkAgent, false)
		if err != nil {
			return err
		}
		snap.Owners[q.History] = seed.Scope.OwnerID
		for i, s := range sessions {
			_, err = db.Ingest(ctx, seed.Scope, memory.IngestRequest{Connector: "capture", ExternalID: fmt.Sprintf("session/%d", i+1), ExternalVersion: "1", MediaType: "text/plain", Text: s.Text, ExpressedAt: &s.At})
			if err != nil {
				return err
			}
		}
	}
	if err = drainBenchmark(ctx, store); err != nil {
		return err
	}
	for _, owner := range snap.Owners {
		scope := memory.Scope{OwnerID: owner, PrincipalID: "owner", IsOwner: true}
		if _, err = readTierPreparation(ctx, pool, scope); err != nil {
			return err
		}
		var ready bool
		if err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM embeddings WHERE owner_id=$1 AND model=$2) AND NOT EXISTS(
    SELECT FROM sources s LEFT JOIN source_extractions e ON (e.owner_id,e.source_id,e.source_version)=(s.owner_id,s.id,1)
    WHERE s.owner_id=$1 AND (e.state IS NULL OR e.state='failed'))`, string(owner), benchmarkVector+":"+vector.Model).Scan(&ready); err != nil {
			return err
		}
		if !ready {
			return fmt.Errorf("missing source extraction or embedding")
		}
	}
	db.Close()
	pool.Close()
	data, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	marker := snapshotPrefix + base64.StdEncoding.EncodeToString(data)
	ident := pgx.Identifier{name}.Sanitize()
	err = pgx.BeginFunc(ctx, admin, func(tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, "COMMENT ON DATABASE "+ident+" IS '"+marker+"'"); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, "ALTER DATABASE "+ident+" ALLOW_CONNECTIONS false")
		return e
	})
	sealed = err == nil
	return err
}

func drainBenchmark(ctx context.Context, store app.Store) error {
	w := worker.New(store, app.Handlers(store), slog.Default())
	// Schedule only after the preceding queue has drained. Another pass picks
	// up work exposed by prior comparison batches and deferred reservations.
	for _, schedule := range []func(context.Context, time.Time) (int, error){nil, store.ScheduleOrganize, store.ScheduleCompare, store.ScheduleStatus} {
		for {
			did, err := w.RunOnce(ctx)
			if err != nil {
				return err
			}
			if did {
				continue
			}
			var pending, failed int
			if err = store.Pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE state IN ('queued','leased')),count(*) FILTER(WHERE state IN ('blocked','failed')) FROM memory_jobs`).Scan(&pending, &failed); err != nil {
				return err
			}
			if failed > 0 {
				return fmt.Errorf("preparation has %d failed or blocked jobs", failed)
			}
			if pending > 0 {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(time.Second):
				}
				continue
			}
			if schedule == nil {
				break
			}
			count, err := schedule(ctx, time.Now())
			if err != nil {
				return err
			}
			if count == 0 {
				break
			}
		}
	}
	return nil
}

func openBenchmark(ctx context.Context, dsn string, qs []bench.Question, workers int, models *ai.Registry) (snapshot, chan *tierDatabase, func(), error) {
	var snap snapshot
	cfg, name, err := benchmarkAdmin(dsn)
	if err != nil {
		return snap, nil, nil, err
	}
	admin, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return snap, nil, nil, fmt.Errorf("cannot connect to local clone administrator")
	}
	defer admin.Close(context.Background())
	var marker string
	err = admin.QueryRow(ctx, `SELECT shobj_description(oid,'pg_database') FROM pg_database WHERE datname=$1 AND NOT datallowconn AND NOT datistemplate`, name).Scan(&marker)
	if err != nil || !strings.HasPrefix(marker, snapshotPrefix) {
		return snap, nil, nil, fmt.Errorf("expected a sealed benchmark template")
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(marker, snapshotPrefix))
	vector, _ := models.Get(benchmarkVector)
	reader, _ := models.Get(benchmarkAgent)
	if err != nil || json.Unmarshal(data, &snap) != nil || !regexp.MustCompile(`^pcas_eval_[a-f0-9]{32}$`).MatchString(snap.Schema) || snap.Embedding != vector.Model || snap.Reader != reader.Model {
		return snap, nil, nil, fmt.Errorf("template format, reader or embedding mismatch")
	}
	for _, q := range qs {
		if !snap.Owners[q.History].Valid() {
			return snap, nil, nil, fmt.Errorf("question %s history absent from template", q.ID)
		}
	}
	u, _ := url.Parse(dsn)
	params := u.Query()
	params.Set("search_path", snap.Schema+",public")
	u.RawQuery = params.Encode()
	copies, cleanup, err := clonePrepared(ctx, u.String(), memory.Scope{}, workers, func(d *tierDatabase) { d.app = app.Compose(d.store, models) })
	return snap, copies, cleanup, err
}
