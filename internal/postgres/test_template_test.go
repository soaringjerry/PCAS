package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/soaringjerry/PCAS/internal/app/stagelimits"
	"github.com/soaringjerry/PCAS/internal/blob"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/itemstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/workspacestore"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

const disposablePostgresImage = "pgvector/pgvector:0.8.2-pg16-bookworm"

func TestMain(m *testing.M) {
	if exportDir := os.Getenv("PCAS_EXPORT_FIXTURE_DIR"); exportDir != "" {
		err := exportCITemplates(exportDir)
		cleanupTestTemplates()
		if err != nil {
			fmt.Fprintf(os.Stderr, "export CI fixture templates: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	code := m.Run()
	cleanupTestTemplates()
	os.Exit(code)
}

type phase26TemplateMeta struct {
	Scope    memory.Scope `json:"scope"`
	Claims   []memory.ID  `json:"claims"`
	Entities []memory.ID  `json:"entities"`
	Sources  []memory.Ref `json:"sources"`
}

type phase3TemplateMeta struct {
	FileRefs map[string][]memory.Ref `json:"file_refs"`
	BlobDir  string                  `json:"-"`
}

type exportedFixtureMeta struct {
	Phase26 phase26TemplateMeta `json:"phase26"`
	Phase3  phase3TemplateMeta  `json:"phase3"`
}

type disposablePGCluster struct {
	mu      sync.Mutex
	cloneMu sync.Mutex

	external      bool
	containerName string
	addr          string
	baseDSN       string
	admin         *Store

	migratedTpl string
	phase26Tpl  string
	phase26Meta *phase26TemplateMeta
	phase3Tpl   string
	phase3Meta  *phase3TemplateMeta
}

var sharedDisposablePG disposablePGCluster

type storeTemplateEntry struct {
	mu          sync.Mutex
	cloneMu     sync.Mutex
	initialized bool
	canCreateDB bool
	external    bool
	admin       *Store
	baseDSN     string
	tplName     string
}

var (
	storeTemplatesMu sync.Mutex
	storeTemplates   = map[string]*storeTemplateEntry{}
)

func cleanupTestTemplates() {
	storeTemplatesMu.Lock()
	entries := make([]*storeTemplateEntry, 0, len(storeTemplates))
	for _, e := range storeTemplates {
		entries = append(entries, e)
	}
	storeTemplates = map[string]*storeTemplateEntry{}
	storeTemplatesMu.Unlock()

	for _, e := range entries {
		e.mu.Lock()
		if e.admin != nil {
			if e.tplName != "" && !e.external {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				_, _ = e.admin.Pool.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{e.tplName}.Sanitize()+" WITH (FORCE)")
				cancel()
			}
			e.admin.Close()
			e.admin = nil
		}
		e.mu.Unlock()
	}

	sharedDisposablePG.cleanup()
}

func runLocalDocker(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", append([]string{"--host=unix:///var/run/docker.sock"}, args...)...)
	for _, e := range os.Environ() {
		key, _, _ := strings.Cut(e, "=")
		switch key {
		case "DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_TLS", "DOCKER_TLS_VERIFY", "DOCKER_CERT_PATH":
			continue
		}
		cmd.Env = append(cmd.Env, e)
	}
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func dumpContainerDatabase(ctx context.Context, containerName, dbName, dstPath string) error {
	cmd := exec.CommandContext(ctx, "docker", "--host=unix:///var/run/docker.sock",
		"exec", containerName, "pg_dump", "-Fc", "-U", "postgres", dbName)
	for _, e := range os.Environ() {
		key, _, _ := strings.Cut(e, "=")
		switch key {
		case "DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_TLS", "DOCKER_TLS_VERIFY", "DOCKER_CERT_PATH":
			continue
		}
		cmd.Env = append(cmd.Env, e)
	}
	f, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd.Stdout = f
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	closeErr := f.Close()
	if runErr != nil {
		return fmt.Errorf("pg_dump %s: %w: %s", dbName, runErr, strings.TrimSpace(stderr.String()))
	}
	return closeErr
}

func exportCITemplates(exportDir string) error {
	if err := os.MkdirAll(exportDir, 0o755); err != nil {
		return err
	}
	sharedDisposablePG.mu.Lock()
	err := sharedDisposablePG.ensurePhase3Locked()
	containerName := sharedDisposablePG.containerName
	p26Meta := sharedDisposablePG.phase26Meta
	p3Meta := sharedDisposablePG.phase3Meta
	sharedDisposablePG.mu.Unlock()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	for _, item := range []struct {
		db, file string
	}{
		{"pcas_tpl_migrated", "migrated.dump"},
		{"pcas_tpl_phase26", "phase26.dump"},
		{"pcas_tpl_phase3", "phase3.dump"},
	} {
		if err := dumpContainerDatabase(ctx, containerName, item.db, filepath.Join(exportDir, item.file)); err != nil {
			return err
		}
	}

	blobsDst := filepath.Join(exportDir, "phase3-blobs")
	if err := os.MkdirAll(blobsDst, 0o755); err != nil {
		return err
	}
	if err := copyDirContents(p3Meta.BlobDir, blobsDst); err != nil {
		return fmt.Errorf("copy phase3 blobs: %w", err)
	}

	raw, err := json.Marshal(exportedFixtureMeta{
		Phase26: *p26Meta,
		Phase3:  phase3TemplateMeta{FileRefs: p3Meta.FileRefs},
	})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(exportDir, "meta.json"), raw, 0o644)
}

func shortTestDBID() string {
	return strings.ReplaceAll(string(memory.NewID()), "-", "")[:16]
}

func dsnWithDatabase(baseDSN, dbName string) (string, error) {
	u, err := url.Parse(baseDSN)
	if err != nil {
		return "", err
	}
	u.Path = "/" + dbName
	q := u.Query()
	q.Del("search_path")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func cloneTemplateDatabase(ctx context.Context, admin *Store, cloneMu *sync.Mutex, tplName, dbName string) error {
	cloneMu.Lock()
	defer cloneMu.Unlock()

	conn, err := admin.Pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()

	// Serialize CREATE DATABASE ... TEMPLATE across sibling test processes sharing
	// a CI Postgres container so PostgreSQL never sees concurrent template readers.
	lockKey := "pcas_tpl:" + tplName
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock(hashtextextended($1, 0))", lockKey); err != nil {
		return err
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, "SELECT pg_advisory_unlock(hashtextextended($1, 0))", lockKey)
	}()

	sql := "CREATE DATABASE " + pgx.Identifier{dbName}.Sanitize() + " TEMPLATE " + pgx.Identifier{tplName}.Sanitize()
	for attempt := 0; attempt < 20; attempt++ {
		if _, err = conn.Exec(ctx, sql); err == nil {
			return nil
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "55006" {
			// Wait briefly for recently closed template connections to finish exiting on the server.
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(50 * time.Millisecond):
				continue
			}
		}
		return err
	}
	return err
}

func dropDatabaseBestEffort(admin *Store, dbName string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, _ = admin.Pool.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{dbName}.Sanitize()+" WITH (FORCE)")
}

func (c *disposablePGCluster) cleanup() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.admin != nil {
		c.admin.Close()
		c.admin = nil
	}
	if !c.external && c.phase3Meta != nil && c.phase3Meta.BlobDir != "" {
		_ = os.RemoveAll(c.phase3Meta.BlobDir)
		c.phase3Meta.BlobDir = ""
	}
	if !c.external && c.containerName != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = runLocalDocker(ctx, "rm", "--force", "--volumes", c.containerName)
		c.containerName = ""
	}
	c.external = false
	c.addr = ""
	c.baseDSN = ""
	c.migratedTpl = ""
	c.phase26Tpl = ""
	c.phase26Meta = nil
	c.phase3Tpl = ""
	c.phase3Meta = nil
}

func (c *disposablePGCluster) tryInitExternalCITemplatesLocked() (bool, error) {
	ciDSN := os.Getenv("PCAS_CI_TEMPLATE_DSN")
	ciDir := os.Getenv("PCAS_CI_FIXTURE_DIR")
	if ciDSN == "" || ciDir == "" {
		return false, nil
	}
	u, err := url.Parse(ciDSN)
	if err != nil {
		return false, fmt.Errorf("parse PCAS_CI_TEMPLATE_DSN: %w", err)
	}
	raw, err := os.ReadFile(filepath.Join(ciDir, "meta.json"))
	if err != nil {
		return false, fmt.Errorf("read CI fixture meta: %w", err)
	}
	var exported exportedFixtureMeta
	if err := json.Unmarshal(raw, &exported); err != nil {
		return false, fmt.Errorf("decode CI fixture meta: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admin, err := Open(ctx, ciDSN, stagelimits.Hourly())
	if err != nil {
		return false, fmt.Errorf("open CI template server: %w", err)
	}
	c.external = true
	c.addr = u.Host
	c.baseDSN = ciDSN
	c.admin = admin
	c.migratedTpl = "pcas_tpl_migrated"
	c.phase26Tpl = "pcas_tpl_phase26"
	c.phase26Meta = &exported.Phase26
	c.phase3Tpl = "pcas_tpl_phase3"
	c.phase3Meta = &phase3TemplateMeta{
		FileRefs: exported.Phase3.FileRefs,
		BlobDir:  filepath.Join(ciDir, "phase3-blobs"),
	}
	return true, nil
}

func (c *disposablePGCluster) ensureMigratedLocked() error {
	if c.migratedTpl != "" {
		return nil
	}
	if ok, err := c.tryInitExternalCITemplatesLocked(); ok || err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	name := "pcas-test-tpl-" + shortTestDBID()
	// Real PostgreSQL WAL may approach 1 GiB during repeated scale writes.
	// Allow 2 GiB of ephemeral storage; allocation follows actual use.
	// A killed test process runs no cleanup; timeout stops the container after 2 hours.
	out, err := runLocalDocker(ctx, "run", "--detach", "--rm", "--name", name,
		"--label", "pcas.acceptance=shared-disposable",
		"--tmpfs", "/var/lib/postgresql/data:rw,size=2g",
		"--env", "POSTGRES_PASSWORD=fictitious-test-password",
		"--publish", "127.0.0.1::5432",
		"--entrypoint", "timeout", disposablePostgresImage, "7200",
		"docker-entrypoint.sh", "postgres",
		"-c", "fsync=off",
		"-c", "synchronous_commit=off",
		"-c", "full_page_writes=off",
		"-c", "max_connections=300",
	)
	if err != nil {
		return fmt.Errorf("create shared disposable postgres container: %w: %s", err, out)
	}
	c.containerName = name

	address, err := runLocalDocker(ctx, "port", name, "5432/tcp")
	if err != nil {
		return fmt.Errorf("disposable container port: %w: %s", err, address)
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" {
		return fmt.Errorf("expected one loopback test port, got %q", address)
	}
	c.addr = address

	adminDSN := "postgres://postgres:fictitious-test-password@" + address + "/postgres?sslmode=disable"
	c.baseDSN = adminDSN
	deadline := time.Now().Add(30 * time.Second)
	var admin *Store
	for time.Now().Before(deadline) {
		admin, err = Open(ctx, adminDSN, stagelimits.Hourly())
		if err == nil {
			if _, err = admin.Pool.Exec(ctx, "SELECT 1"); err == nil {
				break
			}
			admin.Close()
			admin = nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	if admin == nil {
		return fmt.Errorf("shared disposable database readiness: %w", err)
	}
	c.admin = admin

	tplName := "pcas_tpl_migrated"
	if _, err := admin.Pool.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{tplName}.Sanitize()); err != nil {
		return fmt.Errorf("create migrated template db: %w", err)
	}
	tplDSN, err := dsnWithDatabase(c.baseDSN, tplName)
	if err != nil {
		return err
	}
	tplStore, err := Open(ctx, tplDSN, stagelimits.Hourly())
	if err != nil {
		return fmt.Errorf("open migrated template db: %w", err)
	}
	migrateErr := tplStore.Migrate(ctx)
	tplStore.Close()
	if migrateErr != nil {
		return fmt.Errorf("migrate template db: %w", migrateErr)
	}
	c.migratedTpl = tplName
	return nil
}

func (c *disposablePGCluster) ensurePhase26Locked() error {
	if c.phase26Tpl != "" {
		return nil
	}
	if err := c.ensureMigratedLocked(); err != nil {
		return err
	}
	if c.phase26Tpl != "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	tplName := "pcas_tpl_phase26"
	if err := cloneTemplateDatabase(ctx, c.admin, &c.cloneMu, c.migratedTpl, tplName); err != nil {
		return fmt.Errorf("clone migrated template for phase26: %w", err)
	}
	tplDSN, err := dsnWithDatabase(c.baseDSN, tplName)
	if err != nil {
		return err
	}
	s, err := Open(ctx, tplDSN, stagelimits.Hourly())
	if err != nil {
		return fmt.Errorf("open phase26 template db: %w", err)
	}
	meta, seedErr := seedPhase26Fixture(ctx, s)
	s.Close()
	if seedErr != nil {
		dropDatabaseBestEffort(c.admin, tplName)
		return fmt.Errorf("seed phase26 template db: %w", seedErr)
	}
	c.phase26Tpl = tplName
	c.phase26Meta = meta
	return nil
}

func (c *disposablePGCluster) ensurePhase3Locked() error {
	if c.phase3Tpl != "" {
		return nil
	}
	if err := c.ensurePhase26Locked(); err != nil {
		return err
	}
	if c.phase3Tpl != "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	tplName := "pcas_tpl_phase3"
	if err := cloneTemplateDatabase(ctx, c.admin, &c.cloneMu, c.phase26Tpl, tplName); err != nil {
		return fmt.Errorf("clone phase26 template for phase3: %w", err)
	}
	blobDir, err := os.MkdirTemp("", "pcas-phase3-blobs-*")
	if err != nil {
		dropDatabaseBestEffort(c.admin, tplName)
		return fmt.Errorf("create phase3 blob template dir: %w", err)
	}
	tplDSN, err := dsnWithDatabase(c.baseDSN, tplName)
	if err != nil {
		_ = os.RemoveAll(blobDir)
		dropDatabaseBestEffort(c.admin, tplName)
		return err
	}
	s, err := Open(ctx, tplDSN, stagelimits.Hourly())
	if err != nil {
		_ = os.RemoveAll(blobDir)
		dropDatabaseBestEffort(c.admin, tplName)
		return fmt.Errorf("open phase3 template db: %w", err)
	}
	meta, seedErr := seedPhase3Fixture(ctx, s, c.phase26Meta, blobDir)
	s.Close()
	if seedErr != nil {
		_ = os.RemoveAll(blobDir)
		dropDatabaseBestEffort(c.admin, tplName)
		return fmt.Errorf("seed phase3 template db: %w", seedErr)
	}
	c.phase3Tpl = tplName
	c.phase3Meta = meta
	return nil
}

func (c *disposablePGCluster) cloneDatabase(t *testing.T, tplName string, timeout time.Duration) (string, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	t.Cleanup(cancel)

	dbName := "pcas_d_" + shortTestDBID()
	if err := cloneTemplateDatabase(ctx, c.admin, &c.cloneMu, tplName, dbName); err != nil {
		t.Fatalf("clone template %s: %v", tplName, err)
	}
	admin := c.admin
	t.Cleanup(func() {
		dropDatabaseBestEffort(admin, dbName)
	})
	dsn, err := dsnWithDatabase(c.baseDSN, dbName)
	if err != nil {
		t.Fatal(err)
	}
	return dsn, ctx
}

// NewDisposableTestDatabase returns a fresh, fully migrated PostgreSQL database
// cloned from the shared disposable tmpfs container's migrated template.
// Available to external package postgres_test fixtures during `go test`.
func NewDisposableTestDatabase(t *testing.T, timeout time.Duration) (string, context.Context) {
	t.Helper()
	sharedDisposablePG.mu.Lock()
	err := sharedDisposablePG.ensureMigratedLocked()
	tplName := sharedDisposablePG.migratedTpl
	sharedDisposablePG.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	return sharedDisposablePG.cloneDatabase(t, tplName, timeout)
}

func phase26DisposableStoreFromTemplate(t *testing.T) (*Store, context.Context) {
	t.Helper()
	dsn, ctx := NewDisposableTestDatabase(t, 3*time.Minute)
	s, err := Open(ctx, dsn, stagelimits.Hourly())
	if err != nil {
		t.Fatal(err)
	}
	// Registered after DROP DATABASE cleanup, so LIFO closes pool first.
	t.Cleanup(s.Close)
	return s, ctx
}

func phase26LoadFixtureFromTemplate(t *testing.T) *phase26LoadedFixture {
	t.Helper()
	sharedDisposablePG.mu.Lock()
	err := sharedDisposablePG.ensurePhase26Locked()
	tplName := sharedDisposablePG.phase26Tpl
	meta := sharedDisposablePG.phase26Meta
	sharedDisposablePG.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	dsn, ctx := sharedDisposablePG.cloneDatabase(t, tplName, 3*time.Minute)
	s, err := Open(ctx, dsn, stagelimits.Hourly())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return &phase26LoadedFixture{
		Store:    s,
		Context:  ctx,
		Scope:    meta.Scope,
		Corpus:   phase26CorpusSeed(),
		Claims:   slices.Clone(meta.Claims),
		Entities: slices.Clone(meta.Entities),
		Sources:  slices.Clone(meta.Sources),
	}
}

func phase3LoadFixtureFromTemplate(t *testing.T) *phase3LoadedFixture {
	t.Helper()
	sharedDisposablePG.mu.Lock()
	err := sharedDisposablePG.ensurePhase3Locked()
	tplName := sharedDisposablePG.phase3Tpl
	p26Meta := sharedDisposablePG.phase26Meta
	p3Meta := sharedDisposablePG.phase3Meta
	sharedDisposablePG.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	dsn, ctx := sharedDisposablePG.cloneDatabase(t, tplName, 3*time.Minute)
	s, err := Open(ctx, dsn, stagelimits.Hourly())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)

	blobDst := t.TempDir()
	if err := copyDirContents(p3Meta.BlobDir, blobDst); err != nil {
		t.Fatalf("copy phase3 template blobs: %v", err)
	}
	files, err := blob.NewFiles(blobDst)
	if err != nil {
		t.Fatal(err)
	}
	s.SetBlobs(files)

	gold := phase3CorpusSeed()
	fileRefs := make(map[string][]memory.Ref, len(p3Meta.FileRefs))
	for k, v := range p3Meta.FileRefs {
		fileRefs[k] = slices.Clone(v)
	}
	return &phase3LoadedFixture{
		phase26LoadedFixture: &phase26LoadedFixture{
			Store:    s,
			Context:  ctx,
			Scope:    p26Meta.Scope,
			Corpus:   gold.Base,
			Claims:   slices.Clone(p26Meta.Claims),
			Entities: slices.Clone(p26Meta.Entities),
			Sources:  slices.Clone(p26Meta.Sources),
		},
		Gold:     gold,
		FileRefs: fileRefs,
	}
}

func seedPhase26Fixture(ctx context.Context, s *Store) (*phase26TemplateMeta, error) {
	scope := memory.Scope{OwnerID: memory.NewID(), PrincipalID: "fictitious-phase26-owner", IsOwner: true}
	corpus := phase26CorpusSeed()
	meta := &phase26TemplateMeta{Scope: scope}

	// 200 entity / 100 claim batches respect the existing commit API. No rows
	// are discarded. Limits apply only to constructing the test precondition.
	for i := 0; i < 1000; i += 200 {
		in := memory.CommitRequest{RequestID: memory.NewID()}
		for _, e := range corpus.Entities[i : i+200] {
			id := memory.NewID()
			meta.Entities = append(meta.Entities, id)
			in.Entities = append(in.Entities, memory.Entity{Revision: memory.Revision{Ref: memory.Ref{ID: id, Version: 1, Kind: memory.EntityKind}, State: "active"}, Type: e.Kind, Name: e.Name})
		}
		if _, err := s.Commit(ctx, scope, in); err != nil {
			return nil, err
		}
	}
	for i := 0; i < 5000; i += 100 {
		var body strings.Builder
		for _, m := range corpus.Memories[i : i+100] {
			body.WriteString(m.Text)
			body.WriteByte('\n')
		}
		source, err := s.Ingest(ctx, scope, memory.IngestRequest{Connector: "phase2_6-fictitious", ExternalID: fmt.Sprintf("batch-%d", i/100), Title: "Fictitious acceptance source", Text: body.String()})
		if err != nil {
			return nil, err
		}
		meta.Sources = append(meta.Sources, source.Ref)
		in := memory.CommitRequest{RequestID: memory.NewID()}
		for _, m := range corpus.Memories[i : i+100] {
			id := memory.NewID()
			meta.Claims = append(meta.Claims, id)
			value, _ := json.Marshal(m.Text)
			ref := memory.Ref{ID: id, Version: 1, Kind: memory.ClaimKind}
			in.Claims = append(in.Claims, memory.Claim{Revision: memory.Revision{Ref: ref, State: "active", ExpressedAt: &m.SaidAt}, SubjectID: meta.Entities[998], Predicate: "fictitious_acceptance_note", Value: value, Nature: "fact", Acquisition: "direct", Confirmation: "unknown"})
			in.Evidence = append(in.Evidence, memory.Evidence{ID: memory.NewID(), Source: source.Ref, Target: ref, Acquisition: "direct", Stance: "supports"})
		}
		if _, err := s.Commit(ctx, scope, in); err != nil {
			return nil, err
		}
	}
	// SQL only establishes labels/memberships, not output under acceptance.
	// Real migrations, constraints and triggers stay enabled.
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		batch := &pgx.Batch{}
		for i, m := range corpus.Memories {
			batch.Queue(`UPDATE claim_revisions SET category=$3,durable=true WHERE owner_id=$1 AND claim_id=$2 AND version=1`, scope.OwnerID, meta.Claims[i], m.Category)
		}
		results := tx.SendBatch(ctx, batch)
		if err := results.Close(); err != nil {
			return err
		}
		rows := [][]any{}
		for g, group := range corpus.Groups {
			if group.Entity < 0 {
				continue
			}
			for _, i := range group.Members {
				rows = append(rows, []any{scope.OwnerID, meta.Claims[i], 1, meta.Entities[g], group.Kind})
			}
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"claim_mentions"}, []string{"owner_id", "claim_id", "claim_version", "entity_id", "role"}, pgx.CopyFromRows(rows)); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Fresh disposable databases otherwise lack production-scale planner statistics.
	// Analyze only this owned synthetic database; retain all real indexes/triggers.
	if _, err := s.Pool.Exec(ctx, "ANALYZE"); err != nil {
		return nil, err
	}
	return meta, nil
}

func seedPhase3Fixture(ctx context.Context, s *Store, base *phase26TemplateMeta, blobDir string) (*phase3TemplateMeta, error) {
	gold := phase3CorpusSeed()
	scope := base.Scope
	fileRefs := map[string][]memory.Ref{}

	if _, err := s.Snapshot(ctx, scope); err != nil {
		return nil, err
	} // Explicit owner/agent setup, outside read acceptance.
	files, err := blob.NewFiles(blobDir)
	if err != nil {
		return nil, err
	}
	s.SetBlobs(files)

	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		for _, p := range gold.Projects {
			project := workspace.Item{ID: p.ID, Kind: "project", Version: 1, Title: p.Name, Name: p.Name, Status: "active", Goal: "完成虚构青湾展览", CreatedAt: gold.Base.Now.AddDate(0, 0, -14).Format(time.RFC3339), UpdatedAt: gold.Base.Now.Format(time.RFC3339)}
			if err := itemstore.SaveItem(ctx, tx, scope, project); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE entity_versions SET disambiguation=disambiguation || jsonb_build_object('work_item_id',$3::text) WHERE owner_id=$1 AND entity_id=$2`, scope.OwnerID, base.Entities[p.Entity], p.ID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE claim_revisions SET scope=scope || jsonb_build_object('project_id',$3::text) WHERE owner_id=$1 AND claim_id=$2`, scope.OwnerID, base.Claims[p.ScopedMemory], p.ID); err != nil {
				return err
			}
			// Add a correction pair with independent provenance, leaving exactly 5,000 memories.
			for _, x := range []struct {
				index int
				text  string
			}{{p.ScopedMemory, gold.Base.Memories[p.ScopedMemory].Text}, {p.OldMemory, gold.Base.Memories[p.OldMemory].Text}, {p.CurrentMemory, gold.Base.Memories[p.CurrentMemory].Text}} {
				if _, err := tx.Exec(ctx, `UPDATE claim_revisions SET value=to_jsonb($3::text),scope=scope || jsonb_build_object('project_id',$4::text) WHERE owner_id=$1 AND claim_id=$2`, scope.OwnerID, base.Claims[x.index], x.text, p.ID); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(ctx, `UPDATE claims SET retired='superseded',retired_by=$3,retired_at=now() WHERE owner_id=$1 AND id=$2`, scope.OwnerID, base.Claims[p.OldMemory], base.Claims[p.CurrentMemory]); err != nil {
				return err
			}
			// Existing extracted deadline is H1 INPUT, not extraction output under test.
			if _, err := tx.Exec(ctx, `INSERT INTO deadlines(owner_id,id,claim_id,claim_version,kind,at,title,original_text) VALUES($1,$2,$3,1,'deadline','2026-11-05T17:00:00Z',$4,$5)`, scope.OwnerID, phase3ID(5, int(p.ScopedMemory-4800), 0), base.Claims[p.ScopedMemory], "Fictitious project proposal deadline", gold.Base.Memories[p.ScopedMemory].Text); err != nil {
				return err
			}
			for _, it := range p.Items {
				if err := itemstore.SaveItem(ctx, tx, scope, it); err != nil {
					return err
				}
			}
			for _, doc := range p.Documents {
				for _, v := range doc.Versions {
					d := workspace.Doc{ID: doc.ID, ThingID: p.ID, Title: doc.Title, Body: v.Body, By: v.Author, CreatedAt: doc.Versions[0].At.Format(time.RFC3339), UpdatedAt: v.At.Format(time.RFC3339)}
					// Production writer, not a hand-built version table. A missing D1 implementation
					// is detected independently by the version-list acceptance.
					if err := workspacestore.SaveDoc(kernel.WithActor(ctx, v.Author), tx, scope, d); err != nil {
						return err
					}
				}
			}
			for _, run := range p.Runs {
				if _, err := tx.Exec(ctx, `INSERT INTO agent_runs(owner_id,id,thing_id,agent_id,status,reserved_cost,created_at,document) VALUES($1,$2,$3,$4,'done',0,$5,$6)`, scope.OwnerID, run.ID, p.ID, run.AgentID, run.CreatedAt, kernel.JSON(run)); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, p := range gold.Projects {
		for k, file := range p.Files {
			var result memory.IngestResult
			// Use the published project upload API as soon as implemented. The
			// initial integration lacks it: retain raw inputs with oracle project
			// associations; TestPhase3T1ProjectFileScope stays skipped S-P3-004.
			scoped := false
			if reflect.ValueOf(s).MethodByName("UploadProjectFile").IsValid() {
				values, uploadErr := phase3ReflectCall(s, "UploadProjectFile", ctx, scope, p.ID, file.Title, file.MediaType, bytes.NewReader(file.Bytes))
				if uploadErr == nil {
					var uploaded phase3FileUpload
					if err := json.Unmarshal(kernel.JSON(values[0].Interface()), &uploaded); err != nil {
						return nil, err
					}
					if uploaded.File.ProjectID != p.ID {
						return nil, fmt.Errorf("fixture upload lost project scope")
					}
					result.Ref = memory.Ref{ID: memory.ID(uploaded.File.SourceID), Version: 1, Kind: memory.SourceKind}
					scoped = true
				} else if !errors.Is(uploadErr, memory.ErrUnavailable) {
					return nil, uploadErr
				}
			}
			if !scoped {
				result, err = s.IngestAttachment(ctx, scope, memory.IngestRequest{Connector: "phase3-fictitious", ExternalID: fmt.Sprintf("%s-%d", p.ID, k), ExternalVersion: "1", Title: file.Title, MediaType: file.MediaType}, bytes.NewReader(file.Bytes))
			}
			if err != nil {
				return nil, err
			}
			fileRefs[p.ID] = append(fileRefs[p.ID], result.Ref)
		}
	}
	for _, batch := range []int{47, 48} {
		var original strings.Builder
		for _, m := range gold.Base.Memories[batch*100 : (batch+1)*100] {
			original.WriteString(m.Text)
			original.WriteByte('\n')
		}
		if _, err := s.Pool.Exec(ctx, `UPDATE source_versions SET body=$3,content_hash=sha256(convert_to($3,'UTF8')) WHERE owner_id=$1 AND source_id=$2 AND version=1`, scope.OwnerID, base.Sources[batch].ID, original.String()); err != nil {
			return nil, err
		}
	}
	if _, err := s.Pool.Exec(ctx, "ANALYZE"); err != nil {
		return nil, err
	}
	return &phase3TemplateMeta{FileRefs: fileRefs, BlobDir: blobDir}, nil
}

func copyDirContents(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

func testStoreFromTemplate(t *testing.T, dsn string) (*Store, bool) {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		return nil, false
	}

	// If CI pre-restored pcas_tpl_migrated on the job's disposable Postgres
	// container, reuse it directly so sibling test processes skip running
	// migrations altogether.
	if ciDSN := os.Getenv("PCAS_CI_TEMPLATE_DSN"); ciDSN != "" && os.Getenv("PCAS_CI_FIXTURE_DIR") != "" {
		if ciU, err := url.Parse(ciDSN); err == nil && ciU.Host == u.Host {
			clonedDSN, ctx := NewDisposableTestDatabase(t, 30*time.Minute)
			store, err := Open(ctx, clonedDSN, stagelimits.Hourly())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(store.Close)
			return store, true
		}
	}

	// If a test redirected PCAS_TEST_DATABASE_URL to the shared disposable cluster
	// (e.g. TestPhase26A12ExactFB28RegressionNeverSkips), clone from its migrated
	// template directly so no stale admin pool holds a handle to a temporary DB.
	sharedDisposablePG.mu.Lock()
	sharedAddr := sharedDisposablePG.addr
	sharedTpl := sharedDisposablePG.migratedTpl
	sharedDisposablePG.mu.Unlock()
	if sharedAddr != "" && sharedTpl != "" && u.Host == sharedAddr {
		clonedDSN, ctx := sharedDisposablePG.cloneDatabase(t, sharedTpl, 30*time.Minute)
		store, err := Open(ctx, clonedDSN, stagelimits.Hourly())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(store.Close)
		return store, true
	}

	storeTemplatesMu.Lock()
	entry := storeTemplates[dsn]
	if entry == nil {
		entry = &storeTemplateEntry{baseDSN: dsn}
		storeTemplates[dsn] = entry
	}
	storeTemplatesMu.Unlock()

	ctx := context.Background()
	entry.mu.Lock()
	if !entry.initialized {
		entry.initialized = true
		admin, err := Open(ctx, dsn, stagelimits.Hourly())
		if err != nil {
			entry.mu.Unlock()
			t.Fatal(err)
		}
		var encoding string
		if err := admin.Pool.QueryRow(ctx, "SHOW server_encoding").Scan(&encoding); err != nil || encoding != "UTF8" {
			admin.Close()
			entry.mu.Unlock()
			t.Fatalf("integration tests require PostgreSQL UTF8, got %q (%v)", encoding, err)
		}
		tplName := "pcas_tpl_s_" + shortTestDBID()
		if _, err := admin.Pool.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{tplName}.Sanitize()); err != nil {
			// Fall back to schema-per-test if the role lacks CREATEDB privilege.
			admin.Close()
			entry.canCreateDB = false
			entry.mu.Unlock()
			return nil, false
		}
		tplDSN, err := dsnWithDatabase(dsn, tplName)
		if err != nil {
			dropDatabaseBestEffort(admin, tplName)
			admin.Close()
			entry.mu.Unlock()
			t.Fatal(err)
		}
		tplStore, err := Open(ctx, tplDSN, stagelimits.Hourly())
		if err != nil {
			dropDatabaseBestEffort(admin, tplName)
			admin.Close()
			entry.mu.Unlock()
			t.Fatal(err)
		}
		_, extErr := tplStore.Pool.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS vector WITH SCHEMA public")
		var migrateErr error
		if extErr == nil {
			migrateErr = tplStore.Migrate(ctx)
		}
		tplStore.Close()
		if extErr != nil || migrateErr != nil {
			dropDatabaseBestEffort(admin, tplName)
			admin.Close()
			entry.mu.Unlock()
			if extErr != nil {
				t.Fatal(extErr)
			}
			t.Fatal(migrateErr)
		}
		entry.admin = admin
		entry.tplName = tplName
		entry.canCreateDB = true
	}
	canCreateDB := entry.canCreateDB
	admin := entry.admin
	tplName := entry.tplName
	entry.mu.Unlock()

	if !canCreateDB {
		return nil, false
	}

	dbName := "pcas_s_" + shortTestDBID()
	if err := cloneTemplateDatabase(ctx, admin, &entry.cloneMu, tplName, dbName); err != nil {
		t.Fatalf("clone testStore template %s: %v", tplName, err)
	}
	t.Cleanup(func() {
		dropDatabaseBestEffort(admin, dbName)
	})
	clonedDSN, err := dsnWithDatabase(dsn, dbName)
	if err != nil {
		t.Fatal(err)
	}
	store, err := Open(ctx, clonedDSN, stagelimits.Hourly())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	return store, true
}
