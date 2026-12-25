package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultDockerHost = "unix:///var/run/docker.sock"
	defaultBaseURL    = "http://127.0.0.1:12352"
	defaultCompress   = "zstd:1"
)

type opsConfig struct {
	DockerHost        string
	RepoDir           string
	ReleasesDir       string
	BackupsDir        string
	EnvFile           string
	BaseURL           string
	DumpCompress      string
	IncludeCodexLogs  bool
	SkipRemoteCheck   bool
	StopTimeoutSec    int
	ReadyTimeout      time.Duration
	ReadyPollInterval time.Duration
	Runner            cmdRunner
	HTTPClient        *http.Client
	Stdout            io.Writer
}

type cmdRunner interface {
	Output(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error)
	Run(ctx context.Context, dir string, env []string, stdin io.Reader, stdout, stderr io.Writer, name string, args ...string) error
}

type execRunner struct{}

func (execRunner) Output(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		detail := strings.TrimSpace(stderr.String())
		if len(detail) > 400 {
			detail = detail[len(detail)-400:]
		}
		if detail != "" {
			return nil, fmt.Errorf("%s %s: %w (%s)", name, strings.Join(args, " "), err, detail)
		}
		return nil, fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return out, nil
}

func (execRunner) Run(ctx context.Context, dir string, env []string, stdin io.Reader, stdout, stderr io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

func defaultConfig() opsConfig {
	repo := envOr("PCAS_REPO_DIR", detectRepoDir())
	absRepo, err := filepath.Abs(repo)
	if err == nil {
		repo = absRepo
	}
	parent := filepath.Dir(repo)
	return opsConfig{
		DockerHost:        envOr("PCAS_DOCKER_HOST", defaultDockerHost),
		RepoDir:           repo,
		ReleasesDir:       envOr("PCAS_RELEASES_DIR", filepath.Join(parent, "PCAS-deploy", "releases")),
		BackupsDir:        envOr("PCAS_BACKUP_DIR", filepath.Join(parent, "pcas-backups")),
		EnvFile:           envOr("PCAS_ENV_FILE", filepath.Join(repo, ".env")),
		BaseURL:           strings.TrimRight(envOr("PCAS_LIVE_BASE_URL", defaultBaseURL), "/"),
		DumpCompress:      envOr("PCAS_DUMP_COMPRESS", defaultCompress),
		StopTimeoutSec:    45,
		ReadyTimeout:      60 * time.Second,
		ReadyPollInterval: 250 * time.Millisecond,
		Runner:            execRunner{},
		HTTPClient:        &http.Client{Timeout: 2 * time.Second},
		Stdout:            os.Stdout,
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func detectRepoDir() string {
	cwd, err := os.Getwd()
	if err != nil {
		return "."
	}
	dir := cwd
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			if _, err := os.Stat(filepath.Join(dir, "compose.yml")); err == nil {
				return dir
			}
		}
		next := filepath.Dir(dir)
		if next == dir {
			return cwd
		}
		dir = next
	}
}

func addCommonFlags(fs *flag.FlagSet, cfg *opsConfig) {
	fs.StringVar(&cfg.DockerHost, "docker-host", cfg.DockerHost, "Docker daemon host")
	fs.StringVar(&cfg.RepoDir, "repo", cfg.RepoDir, "PCAS Git repository directory")
	fs.StringVar(&cfg.ReleasesDir, "releases", cfg.ReleasesDir, "Pinned releases directory")
	fs.StringVar(&cfg.BackupsDir, "backups", cfg.BackupsDir, "Backups directory")
	fs.StringVar(&cfg.EnvFile, "env-file", cfg.EnvFile, "Live deployment .env file")
	fs.StringVar(&cfg.BaseURL, "base-url", cfg.BaseURL, "Live API base URL")
}

func runPrepareCLI(ctx context.Context, args []string) error {
	cfg := defaultConfig()
	fs := flag.NewFlagSet("prepare", flag.ContinueOnError)
	addCommonFlags(fs, &cfg)
	fs.BoolVar(&cfg.SkipRemoteCheck, "skip-remote-check", false, "Skip checking origin refs/heads/main matches <sha>")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: pcas-ops prepare [flags] <sha>")
	}
	return prepareRelease(ctx, cfg, fs.Arg(0))
}

func runDeployCLI(ctx context.Context, args []string) error {
	cfg := defaultConfig()
	fs := flag.NewFlagSet("deploy", flag.ContinueOnError)
	addCommonFlags(fs, &cfg)
	fs.StringVar(&cfg.DumpCompress, "dump-compress", cfg.DumpCompress, "pg_dump --compress spec (e.g. zstd:1, lz4, gzip:1)")
	fs.BoolVar(&cfg.IncludeCodexLogs, "include-codex-logs", false, "Include transient Codex logs and caches in file-volume backup")
	fs.IntVar(&cfg.StopTimeoutSec, "stop-timeout", cfg.StopTimeoutSec, "Seconds for docker stop graceful timeout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: pcas-ops deploy [flags] <sha>")
	}
	return deployRelease(ctx, cfg, fs.Arg(0))
}

func (c opsConfig) dockerArgs(args ...string) []string {
	return append([]string{"--host=" + c.DockerHost}, args...)
}

type containerInspect struct {
	ID     string `json:"Id"`
	Config struct {
		Image  string            `json:"Image"`
		Env    []string          `json:"Env"`
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	State struct {
		Running bool `json:"Running"`
	} `json:"State"`
	Mounts []struct {
		Source      string `json:"Source"`
		Destination string `json:"Destination"`
	} `json:"Mounts"`
}

func (c opsConfig) inspectContainers(ctx context.Context, names ...string) ([]containerInspect, error) {
	args := append([]string{"inspect"}, names...)
	out, err := c.Runner.Output(ctx, "", nil, "docker", c.dockerArgs(args...)...)
	if err != nil {
		return nil, err
	}
	var list []containerInspect
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("parse docker inspect: %w", err)
	}
	return list, nil
}

func (c opsConfig) liveContainers(ctx context.Context) ([]containerInspect, error) {
	list, err := c.inspectContainers(ctx, "pcas-api-1", "pcas-worker-1")
	if err != nil {
		return nil, err
	}
	if len(list) != 2 {
		return nil, fmt.Errorf("expected 2 live containers, got %d", len(list))
	}
	return list, nil
}

func (c opsConfig) liveRevision(ctx context.Context) (string, error) {
	containers, err := c.liveContainers(ctx)
	if err != nil {
		return "", err
	}
	images := map[string]struct{}{}
	for _, ctr := range containers {
		images[ctr.Config.Image] = struct{}{}
	}
	if len(images) != 1 {
		return "", fmt.Errorf("live containers use mismatched images: %v", images)
	}
	for img := range images {
		return parseReleaseRevision(img)
	}
	return "", errors.New("no live image found")
}

func parseReleaseRevision(image string) (string, error) {
	const marker = "release-"
	idx := strings.Index(image, marker)
	if idx < 0 || idx+len(marker) >= len(image) {
		return "", fmt.Errorf("image %q does not contain %q revision tag", image, marker)
	}
	return image[idx+len(marker):], nil
}

func parseEnvSlice(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, item := range env {
		if k, v, ok := strings.Cut(item, "="); ok {
			m[k] = v
		}
	}
	return m
}

func isValidUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, ch := range s {
		switch i {
		case 8, 13, 18, 23:
			if ch != '-' {
				return false
			}
		default:
			if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')) {
				return false
			}
		}
	}
	return true
}

func isValidSHA(s string) bool {
	if len(s) < 7 || len(s) > 40 {
		return false
	}
	for _, ch := range s {
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f')) {
			return false
		}
	}
	return true
}

func (c opsConfig) sqlJSON(ctx context.Context, query string, dst any) error {
	out, err := c.Runner.Output(ctx, "", nil, "docker", c.dockerArgs(
		"exec", "pcas-db-1", "psql", "-U", "pcas", "-d", "pcas", "-At", "-v", "ON_ERROR_STOP=1", "-c", query,
	)...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(bytes.TrimSpace(out), dst); err != nil {
		return fmt.Errorf("parse psql json output: %w", err)
	}
	return nil
}

func prepareRelease(ctx context.Context, cfg opsConfig, sha string) error {
	totalStart := time.Now()
	if !isValidSHA(sha) {
		return fmt.Errorf("invalid revision %q", sha)
	}
	if !cfg.SkipRemoteCheck {
		out, err := cfg.Runner.Output(ctx, cfg.RepoDir, nil, "git", "ls-remote", "origin", "refs/heads/main")
		if err != nil {
			return err
		}
		fields := strings.Fields(string(out))
		if len(fields) == 0 || fields[0] != sha {
			return fmt.Errorf("origin main is not %s", sha)
		}
	}
	old, err := cfg.liveRevision(ctx)
	if err != nil {
		return err
	}
	releaseDir := filepath.Join(cfg.ReleasesDir, sha)
	sourceDir := filepath.Join(releaseDir, "source")

	extractStart := time.Now()
	if _, err := os.Stat(sourceDir); errors.Is(err, os.ErrNotExist) {
		if err := extractGitArchive(ctx, cfg.Runner, cfg.RepoDir, sha, sourceDir); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	extractMS := time.Since(extractStart).Milliseconds()

	if err := os.WriteFile(filepath.Join(releaseDir, "SOURCE_COMMIT"), []byte(sha+"\n"), 0644); err != nil {
		return err
	}
	oldDeployBytes, err := os.ReadFile(filepath.Join(cfg.ReleasesDir, old, "compose.deploy.yml"))
	if err != nil {
		return fmt.Errorf("read prior compose.deploy.yml: %w", err)
	}
	newDeploy := strings.ReplaceAll(string(oldDeployBytes), old, sha)
	if err := os.WriteFile(filepath.Join(releaseDir, "compose.deploy.yml"), []byte(newDeploy), 0644); err != nil {
		return err
	}
	oldScriptBytes, err := os.ReadFile(filepath.Join(cfg.ReleasesDir, old, "compose.sh"))
	if err != nil {
		return fmt.Errorf("read prior compose.sh: %w", err)
	}
	newScript := strings.ReplaceAll(string(oldScriptBytes), old, sha)
	composePath := filepath.Join(releaseDir, "compose.sh")
	if err := os.WriteFile(composePath, []byte(newScript), 0755); err != nil {
		return err
	}

	buildStart := time.Now()
	buildEnv := []string{"DOCKER_BUILDKIT=1", "COMPOSE_DOCKER_CLI_BUILD=1"}
	if err := cfg.Runner.Run(ctx, "", buildEnv, nil, os.Stderr, os.Stderr, composePath, "build", "api"); err != nil {
		return err
	}
	buildMS := time.Since(buildStart).Milliseconds()

	imgOut, err := cfg.Runner.Output(ctx, "", nil, "docker", cfg.dockerArgs("image", "inspect", "pcas-memory:release-"+sha)...)
	if err != nil {
		return err
	}
	var imgs []struct {
		Config struct {
			Labels map[string]string `json:"Labels"`
		} `json:"Config"`
	}
	if err := json.Unmarshal(imgOut, &imgs); err != nil || len(imgs) == 0 {
		return fmt.Errorf("inspect built image: %w", err)
	}
	if got := imgs[0].Config.Labels["org.opencontainers.image.revision"]; got != sha {
		return fmt.Errorf("built image revision label %q != %q", got, sha)
	}
	return writeJSON(cfg.Stdout, map[string]any{
		"prepared": sha,
		"live":     old,
		"timingMs": map[string]int64{
			"extract": extractMS,
			"build":   buildMS,
			"total":   time.Since(totalStart).Milliseconds(),
		},
	})
}

func deployRelease(ctx context.Context, cfg opsConfig, sha string) error {
	totalStart := time.Now()
	if !isValidSHA(sha) {
		return fmt.Errorf("invalid revision %q", sha)
	}
	old, err := cfg.liveRevision(ctx)
	if err != nil {
		return err
	}
	if old == sha {
		return fmt.Errorf("revision %s is already live", sha)
	}
	compose := filepath.Join(cfg.ReleasesDir, sha, "compose.sh")
	rollback := filepath.Join(cfg.ReleasesDir, old, "compose.sh")
	if _, err := os.Stat(compose); err != nil {
		return fmt.Errorf("prepared release missing %s: %w", compose, err)
	}
	current, err := cfg.liveContainers(ctx)
	if err != nil {
		return err
	}
	env := parseEnvSlice(current[0].Config.Env)
	owner := env["PCAS_OWNER_ID"]
	if !isValidUUID(owner) {
		return fmt.Errorf("invalid PCAS_OWNER_ID in live container")
	}

	tables := []string{"memory_records", "claims", "sources", "work_items", "model_calls", "model_usage"}
	parts := make([]string, 0, len(tables))
	for _, tbl := range tables {
		parts = append(parts, fmt.Sprintf("'%s',(SELECT count(*) FROM %s WHERE owner_id='%s')", tbl, tbl, owner))
	}
	countsQuery := "SELECT json_build_object(" + strings.Join(parts, ",") + ")"

	timing := map[string]int64{}
	report := map[string]any{
		"revision":      sha,
		"priorRevision": old,
		"timingMs":      timing,
	}

	stopStart := time.Now()
	stopArgs := []string{"stop", "--time", fmt.Sprintf("%d", cfg.StopTimeoutSec)}
	for _, ctr := range current {
		stopArgs = append(stopArgs, ctr.ID)
	}
	if err := cfg.Runner.Run(ctx, "", nil, nil, io.Discard, os.Stderr, "docker", cfg.dockerArgs(stopArgs...)...); err != nil {
		return err
	}
	timing["stop"] = time.Since(stopStart).Milliseconds()

	deployErr := func() error {
		var before map[string]int64
		if err := cfg.sqlJSON(ctx, countsQuery, &before); err != nil {
			return err
		}
		report["before"] = before

		backupStart := time.Now()
		rec, err := backupLive(ctx, cfg, sha, current[0])
		if err != nil {
			return err
		}
		timing["backup"] = time.Since(backupStart).Milliseconds()
		report["backup"] = rec

		migStart := time.Now()
		var migErr bytes.Buffer
		if err := cfg.Runner.Run(ctx, "", nil, nil, io.Discard, &migErr, compose, "run", "--rm", "migrate"); err != nil {
			return fmt.Errorf("migrate failed: %w (%s)", err, tailString(migErr.String(), 400))
		}
		timing["migrate"] = time.Since(migStart).Milliseconds()

		var after map[string]int64
		if err := cfg.sqlJSON(ctx, countsQuery, &after); err != nil {
			return err
		}
		report["after"] = after
		if !equalCountMaps(before, after) {
			return fmt.Errorf("record counts changed during migration: before=%v after=%v", before, after)
		}

		upStart := time.Now()
		var upErr bytes.Buffer
		if err := cfg.Runner.Run(ctx, "", nil, nil, io.Discard, &upErr, compose, "up", "-d", "--no-build", "api", "worker"); err != nil {
			return fmt.Errorf("compose up failed: %w (%s)", err, tailString(upErr.String(), 400))
		}
		timing["start"] = time.Since(upStart).Milliseconds()

		readyStart := time.Now()
		if err := waitForReady(ctx, cfg.HTTPClient, cfg.BaseURL+"/readyz", cfg.ReadyTimeout, cfg.ReadyPollInterval); err != nil {
			return err
		}
		timing["ready"] = time.Since(readyStart).Milliseconds()

		liveNow, err := cfg.liveContainers(ctx)
		if err != nil {
			return err
		}
		wantImg := "pcas-memory:release-" + sha
		for _, ctr := range liveNow {
			if ctr.Config.Image != wantImg || !ctr.State.Running {
				return fmt.Errorf("container image=%q running=%v, want image=%q running=true", ctr.Config.Image, ctr.State.Running, wantImg)
			}
		}
		report["ready"] = true
		return nil
	}()

	timing["total"] = time.Since(totalStart).Milliseconds()
	if deployErr != nil {
		report["error"] = deployErr.Error()
		var rbErr bytes.Buffer
		if err := cfg.Runner.Run(context.Background(), "", nil, nil, io.Discard, &rbErr, rollback, "up", "-d", "--no-build", "api", "worker"); err != nil {
			report["rollbackError"] = fmt.Sprintf("%v (%s)", err, tailString(rbErr.String(), 300))
		} else {
			report["rolledBack"] = true
		}
		_ = writeJSON(cfg.Stdout, report)
		return deployErr
	}
	return writeJSON(cfg.Stdout, report)
}

func waitForReady(ctx context.Context, client *http.Client, url string, timeout, interval time.Duration) error {
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Second}
	}
	if interval <= 0 {
		interval = 250 * time.Millisecond
	}
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			lastErr = fmt.Errorf("readyz returned HTTP %d", resp.StatusCode)
		} else {
			lastErr = err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("service did not become ready within %s: %w", timeout, lastErr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
}

func equalCountMaps(a, b map[string]int64) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

func tailString(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[len(s)-max:]
}

func writeJSON(w io.Writer, v any) error {
	if w == nil {
		w = os.Stdout
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	return enc.Encode(v)
}
