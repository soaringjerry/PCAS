package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type stubRunner struct {
	mu      sync.Mutex
	calls   []string
	onOut   func(dir string, env []string, name string, args ...string) ([]byte, error)
	onRun   func(dir string, env []string, stdin io.Reader, stdout, stderr io.Writer, name string, args ...string) error
	lastEnv map[string][]string
}

func (s *stubRunner) record(name string, args []string, env []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := name + " " + strings.Join(args, " ")
	s.calls = append(s.calls, key)
	if s.lastEnv == nil {
		s.lastEnv = map[string][]string{}
	}
	s.lastEnv[key] = append([]string(nil), env...)
}

func (s *stubRunner) Output(_ context.Context, dir string, env []string, name string, args ...string) ([]byte, error) {
	s.record(name, args, env)
	if s.onOut != nil {
		return s.onOut(dir, env, name, args...)
	}
	return nil, errors.New("unexpected Output call: " + name)
}

func (s *stubRunner) Run(_ context.Context, dir string, env []string, stdin io.Reader, stdout, stderr io.Writer, name string, args ...string) error {
	s.record(name, args, env)
	if s.onRun != nil {
		return s.onRun(dir, env, stdin, stdout, stderr, name, args...)
	}
	return errors.New("unexpected Run call: " + name)
}

func TestPackVolumeTarGzExcludesTransientCodexLogsAndKeepsSecretsAndBlobs(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("blobs/sample.bin", "blob-data")
	write("model-api.json", `{"ok":true}`)
	write("codex/auth.json", `{"token":"synthetic"}`)
	write("codex/logs_2.sqlite", strings.Repeat("log", 200))
	write("codex/logs_2.sqlite-wal", "wal")
	write("codex/logs_2.sqlite-shm", "shm")
	write("codex/tmp/scratch.txt", "scratch")
	write("codex/models_cache.json", "{}")
	write("codex/shell_snapshots/snap.sh", "echo hi")

	tarPath := filepath.Join(t.TempDir(), "file-volume.tar.gz")
	if err := packVolumeTarGz(root, tarPath, false); err != nil {
		t.Fatal(err)
	}
	entries := readTarNames(t, tarPath)
	for _, want := range []string{"./blobs/sample.bin", "./model-api.json", "./codex/auth.json"} {
		if !entries[want] {
			t.Fatalf("missing required entry %s in %v", want, entries)
		}
	}
	for _, unwanted := range []string{
		"./codex/logs_2.sqlite",
		"./codex/logs_2.sqlite-wal",
		"./codex/logs_2.sqlite-shm",
		"./codex/tmp/scratch.txt",
		"./codex/models_cache.json",
		"./codex/shell_snapshots/snap.sh",
	} {
		if entries[unwanted] {
			t.Fatalf("transient entry %s was not excluded", unwanted)
		}
	}

	tarAllPath := filepath.Join(t.TempDir(), "file-volume-all.tar.gz")
	if err := packVolumeTarGz(root, tarAllPath, true); err != nil {
		t.Fatal(err)
	}
	allEntries := readTarNames(t, tarAllPath)
	if !allEntries["./codex/logs_2.sqlite"] {
		t.Fatal("includeCodexLogs=true should retain codex/logs_2.sqlite")
	}
}

func readTarNames(t *testing.T, tarGzPath string) map[string]bool {
	t.Helper()
	f, err := os.Open(tarGzPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	names := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return names
		}
		if err != nil {
			t.Fatal(err)
		}
		names[hdr.Name] = true
	}
}

func TestDeployBacksUpWithZstdConcurrentlyAndRollsBackOnFailure(t *testing.T) {
	oldSHA := "1111111111111111111111111111111111111111"
	newSHA := "2222222222222222222222222222222222222222"
	ownerID := "11111111-1111-4111-8111-111111111111"

	for _, failMigrate := range []bool{false, true} {
		name := "success"
		if failMigrate {
			name = "rollback_on_migrate_error"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			releases := filepath.Join(root, "releases")
			backups := filepath.Join(root, "backups")
			volume := filepath.Join(root, "vol")
			envFile := filepath.Join(root, ".env")
			modelsFile := filepath.Join(root, "models.json")
			for _, d := range []string{filepath.Join(releases, oldSHA), filepath.Join(releases, newSHA), filepath.Join(volume, "codex")} {
				if err := os.MkdirAll(d, 0755); err != nil {
					t.Fatal(err)
				}
			}
			_ = os.WriteFile(filepath.Join(releases, oldSHA, "compose.sh"), []byte("#!/bin/sh\n"), 0755)
			_ = os.WriteFile(filepath.Join(releases, newSHA, "compose.sh"), []byte("#!/bin/sh\n"), 0755)
			_ = os.WriteFile(envFile, []byte("PCAS_API_TOKEN=synthetic\n"), 0600)
			_ = os.WriteFile(modelsFile, []byte(`{"providers":[]}`), 0600)
			_ = os.WriteFile(filepath.Join(volume, "codex", "auth.json"), []byte(`{"ok":true}`), 0600)
			_ = os.WriteFile(filepath.Join(volume, "codex", "logs_2.sqlite"), []byte("big-log"), 0600)

			liveImg := "pcas-memory:release-" + oldSHA
			var mu sync.Mutex
			var sawZstd, sawRollback bool

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/readyz" {
					w.WriteHeader(http.StatusOK)
					return
				}
				w.WriteHeader(http.StatusNotFound)
			}))
			defer srv.Close()

			runner := &stubRunner{
				onOut: func(_ string, _ []string, name string, args ...string) ([]byte, error) {
					joined := strings.Join(args, " ")
					if name == "docker" && strings.Contains(joined, "inspect pcas-api-1 pcas-worker-1") {
						mu.Lock()
						img := liveImg
						mu.Unlock()
						ctrs := []containerInspect{
							makeInspect("cid-api", img, ownerID, "tok", volume, modelsFile),
							makeInspect("cid-worker", img, ownerID, "tok", volume, modelsFile),
						}
						return json.Marshal(ctrs)
					}
					if name == "docker" && strings.Contains(joined, "psql") {
						return []byte(`{"memory_records":10,"claims":20,"sources":5,"work_items":3,"model_calls":8,"model_usage":8}`), nil
					}
					return nil, errors.New("unexpected output call: " + joined)
				},
				onRun: func(_ string, _ []string, _ io.Reader, stdout, _ io.Writer, name string, args ...string) error {
					joined := strings.Join(args, " ")
					if name == "docker" && strings.Contains(joined, "stop --time") {
						return nil
					}
					if name == "docker" && strings.Contains(joined, "pg_dump") {
						if strings.Contains(joined, "--compress=zstd:1") {
							mu.Lock()
							sawZstd = true
							mu.Unlock()
						}
						_, _ = stdout.Write([]byte("PGDMP-synthetic"))
						return nil
					}
					if name == "docker" && strings.Contains(joined, "pg_restore --list") {
						_, _ = stdout.Write([]byte("; TOC ok\n"))
						return nil
					}
					if strings.HasSuffix(name, filepath.Join(newSHA, "compose.sh")) && strings.Contains(joined, "migrate") {
						if failMigrate {
							return errors.New("synthetic migration failure")
						}
						return nil
					}
					if strings.HasSuffix(name, filepath.Join(newSHA, "compose.sh")) && strings.Contains(joined, "up -d --no-build api worker") {
						mu.Lock()
						liveImg = "pcas-memory:release-" + newSHA
						mu.Unlock()
						return nil
					}
					if strings.HasSuffix(name, filepath.Join(oldSHA, "compose.sh")) && strings.Contains(joined, "up -d --no-build api worker") {
						mu.Lock()
						sawRollback = true
						mu.Unlock()
						return nil
					}
					return errors.New("unexpected run call: " + name + " " + joined)
				},
			}

			var out bytes.Buffer
			cfg := opsConfig{
				DockerHost:        defaultDockerHost,
				ReleasesDir:       releases,
				BackupsDir:        backups,
				EnvFile:           envFile,
				BaseURL:           srv.URL,
				DumpCompress:      "zstd:1",
				StopTimeoutSec:    45,
				ReadyTimeout:      2 * time.Second,
				ReadyPollInterval: 10 * time.Millisecond,
				Runner:            runner,
				HTTPClient:        srv.Client(),
				Stdout:            &out,
			}

			err := deployRelease(context.Background(), cfg, newSHA)
			if failMigrate {
				if err == nil {
					t.Fatal("expected deploy error on migration failure")
				}
				if !sawRollback {
					t.Fatal("expected rollback compose up to run")
				}
			} else {
				if err != nil {
					t.Fatalf("deploy failed: %v\noutput=%s", err, out.String())
				}
				if !sawZstd {
					t.Fatal("expected pg_dump to use --compress=zstd:1")
				}
				var parsed map[string]any
				if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
					t.Fatal(err)
				}
				if parsed["ready"] != true {
					t.Fatalf("expected ready=true in report: %v", parsed)
				}
			}
		})
	}
}

func TestLiveCheckRunsFourTurnsPollsDeputyAndCleansSmokeGroup(t *testing.T) {
	sha := "3333333333333333333333333333333333333333"
	ownerID := "11111111-1111-4111-8111-111111111111"
	runID := "22222222-2222-4222-8222-222222222222"

	var deletedSmoke string
	turnNum := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			_, _ = w.Write([]byte(`{"providers":[{"id":"chatgpt","protocol":"codex","available":true}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/desk/turn":
			turnNum++
			switch turnNum {
			case 1:
				_, _ = w.Write([]byte(`{"conversationId":"conv-1","turn":{"reply":"运行正常","receipts":[]}}`))
			case 2:
				_, _ = w.Write([]byte(`{"conversationId":"conv-1","turn":{"reply":"已建","receipts":[{"op":"create_task","status":"done","text":"ok"}]}}`))
			case 3:
				_, _ = w.Write([]byte(`{"conversationId":"conv-1","turn":{"reply":"已改","receipts":[{"op":"reschedule_task","status":"done","text":"ok"}]}}`))
			case 4:
				_, _ = w.Write([]byte(`{"conversationId":"conv-1","turn":{"reply":"已派","receipts":[{"op":"delegate","status":"done","text":"ok"}]}}`))
			}
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/desk/smoke/"):
			deletedSmoke = strings.TrimPrefix(r.URL.Path, "/v1/desk/smoke/")
			_, _ = w.Write([]byte(`{"deleted":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	pollCount := 0
	runner := &stubRunner{
		onOut: func(_ string, _ []string, name string, args ...string) ([]byte, error) {
			joined := strings.Join(args, " ")
			if strings.Contains(joined, "inspect pcas-api-1") {
				return json.Marshal([]containerInspect{
					makeInspect("cid-api", "pcas-memory:release-"+sha, ownerID, "synthetic-token", "/vol", "/models.json"),
				})
			}
			if strings.Contains(joined, "FROM claims") {
				return []byte(`{"claims":10,"sources":5,"workItems":2}`), nil
			}
			if strings.Contains(joined, "FROM agent_runs") {
				pollCount++
				if pollCount == 1 {
					return []byte(`[{"id":"` + runID + `","status":"running"}]`), nil
				}
				return []byte(`[{"id":"` + runID + `","status":"done"}]`), nil
			}
			if strings.Contains(joined, "root_execution_id='"+runID+"'") {
				return []byte(`[{"function":"deputy","stage":"answer","provider":"chatgpt","outcome":"returned","accounting":"settled","error":"","recovery":""}]`), nil
			}
			if strings.Contains(joined, "FROM model_calls") {
				return []byte(`[{"function":"secretary","stage":"answer","provider":"chatgpt","outcome":"returned","accounting":"settled","error":"","recovery":"","fallback":false,"schema":"secretary-output"}]`), nil
			}
			return nil, errors.New("unexpected output: " + joined)
		},
	}

	var out bytes.Buffer
	cfg := liveCheckConfig{
		opsConfig: opsConfig{
			DockerHost: defaultDockerHost,
			BaseURL:    srv.URL,
			Runner:     runner,
			HTTPClient: srv.Client(),
			Stdout:     &out,
		},
		ExpectedRevision: sha,
		DeputyPoll:       5 * time.Millisecond,
		DeputyTimeout:    2 * time.Second,
	}
	if err := runLiveCheck(context.Background(), cfg); err != nil {
		t.Fatalf("liveCheck failed: %v\noutput=%s", err, out.String())
	}
	if deletedSmoke == "" || !isValidUUID(deletedSmoke) {
		t.Fatalf("expected smoke cleanup with valid UUID, got %q", deletedSmoke)
	}
	if pollCount != 2 {
		t.Fatalf("expected 2 deputy polls, got %d", pollCount)
	}
	if strings.Contains(out.String(), "synthetic-token") {
		t.Fatal("API token leaked into live-check output")
	}
}

func TestLiveCheckSupportsConfiguredNonCodexChannelAndArrayFallback(t *testing.T) {
	sha := "4444444444444444444444444444444444444444"
	ownerID := "11111111-1111-4111-8111-111111111111"
	runID := "22222222-2222-4222-8222-222222222222"
	customID := "openai-compat-default"

	turnNum := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			_, _ = w.Write([]byte(`{"providers":[{"id":"chatgpt","protocol":"codex","available":true},{"id":"` + customID + `","protocol":"openai","available":true}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/models/routing/preview":
			_, _ = w.Write([]byte(`{"role":"secretary","provider_id":"` + customID + `"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/desk/turn":
			turnNum++
			switch turnNum {
			case 1:
				_, _ = w.Write([]byte(`{"conversationId":"conv-2","turn":{"reply":"运行正常","receipts":[]}}`))
			case 2:
				_, _ = w.Write([]byte(`{"conversationId":"conv-2","turn":{"reply":"已建","receipts":[{"op":"create_task","status":"done","text":"ok"}]}}`))
			case 3:
				_, _ = w.Write([]byte(`{"conversationId":"conv-2","turn":{"reply":"已改","receipts":[{"op":"update_task","status":"done","text":"ok"}]}}`))
			case 4:
				_, _ = w.Write([]byte(`{"conversationId":"conv-2","turn":{"reply":"已派","receipts":[{"op":"delegate","status":"done","text":"ok"}]}}`))
			}
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/desk/smoke/"):
			_, _ = w.Write([]byte(`{"cleaned":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var sawSafeTypeof bool
	runner := &stubRunner{
		onOut: func(_ string, _ []string, _ string, args ...string) ([]byte, error) {
			joined := strings.Join(args, " ")
			if strings.Contains(joined, "inspect pcas-api-1") {
				return json.Marshal([]containerInspect{
					makeInspect("cid-api", "pcas-memory:release-"+sha, ownerID, "synthetic-token", "/vol", "/models.json"),
				})
			}
			if strings.Contains(joined, "FROM claims") {
				return []byte(`{"claims":10,"sources":5,"workItems":2}`), nil
			}
			if strings.Contains(joined, "FROM agent_runs") {
				return []byte(`[{"id":"` + runID + `","status":"done"}]`), nil
			}
			if strings.Contains(joined, "FROM model_calls") {
				if strings.Contains(joined, "jsonb_typeof(actual_mode->'unsupportedFallback')") {
					sawSafeTypeof = true
				}
				if strings.Contains(joined, "root_execution_id='"+runID+"'") {
					return []byte(`[{"function":"deputy","stage":"answer","provider":"chatgpt-direct","outcome":"returned","accounting":"settled","error":"","recovery":"","fallback":false,"unsupportedFallback":[]}]`), nil
				}
				return []byte(`[{"function":"secretary","stage":"answer","provider":"` + customID + `","outcome":"returned","accounting":"settled","error":"","recovery":"","fallback":true,"unsupportedFallback":["output_schema"],"schema":"secretary-output"}]`), nil
			}
			return nil, errors.New("unexpected output: " + joined)
		},
	}

	var out bytes.Buffer
	cfg := liveCheckConfig{
		opsConfig: opsConfig{
			DockerHost: defaultDockerHost,
			BaseURL:    srv.URL,
			Runner:     runner,
			HTTPClient: srv.Client(),
			Stdout:     &out,
		},
		ExpectedRevision: sha,
		DeputyPoll:       5 * time.Millisecond,
		DeputyTimeout:    2 * time.Second,
	}
	if err := runLiveCheck(context.Background(), cfg); err != nil {
		t.Fatalf("liveCheck failed on configured non-Codex channel: %v\noutput=%s", err, out.String())
	}
	if !sawSafeTypeof {
		t.Fatal("expected model_calls query to guard unsupportedFallback with jsonb_typeof")
	}
	var report map[string]any
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report["expectedProvider"] != customID || report["expectedProtocol"] != "openai" {
		t.Fatalf("expected report to record configured channel, got provider=%v protocol=%v", report["expectedProvider"], report["expectedProtocol"])
	}
	if answerCallValid([]liveCallRecord{{Provider: "chatgpt", Outcome: "returned", Accounting: "settled", Fallback: true}}, "chatgpt", "codex") {
		t.Fatal("Codex channel must still reject unsupportedFallback")
	}
}

func makeInspect(id, image, ownerID, token, volSrc, modelsSrc string) containerInspect {
	var c containerInspect
	c.ID = id
	c.Config.Image = image
	c.Config.Env = []string{
		"PCAS_OWNER_ID=" + ownerID,
		"PCAS_API_TOKEN=" + token,
	}
	c.State.Running = true
	c.Mounts = []struct {
		Source      string `json:"Source"`
		Destination string `json:"Destination"`
	}{
		{Source: volSrc, Destination: "/var/lib/pcas"},
		{Source: modelsSrc, Destination: "/etc/pcas/models.json"},
	}
	return c
}

func TestExtractGitArchiveDrainsTrailingTarBlockPadding(t *testing.T) {
	// git archive --format=tar pads archives out to 10 KiB blocks after the two
	// 512-byte EOF zero blocks. archive/tar stops at EOF, so extractGitArchive
	// must drain the remaining bytes before closing the pipe reader.
	var payload bytes.Buffer
	tw := tar.NewWriter(&payload)
	body := []byte("hello permanent pointers\n")
	if err := tw.WriteHeader(&tar.Header{
		Name:     "docs/note.txt",
		Mode:     0644,
		Size:     int64(len(body)),
		Typeflag: tar.TypeReg,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	padding := make([]byte, 8192)
	runner := &stubRunner{
		onRun: func(_ string, _ []string, _ io.Reader, stdout, _ io.Writer, _ string, _ ...string) error {
			if _, err := stdout.Write(payload.Bytes()); err != nil {
				return err
			}
			// Simulate git archive flushing trailing 10 KiB record padding in a
			// separate write after tar.Reader has already returned io.EOF.
			time.Sleep(10 * time.Millisecond)
			_, err := stdout.Write(padding)
			return err
		},
	}

	dst := filepath.Join(t.TempDir(), "source")
	if err := extractGitArchive(context.Background(), runner, "/unused", "e78a4507", dst); err != nil {
		t.Fatalf("extractGitArchive failed on padded tar stream: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dst, "docs", "note.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(body) {
		t.Fatalf("got %q, want %q", got, body)
	}
}

func TestExtractGitArchiveLeavesNoPartialDirOnFailure(t *testing.T) {
	runner := &stubRunner{
		onRun: func(_ string, _ []string, _ io.Reader, stdout, _ io.Writer, _ string, _ ...string) error {
			_, _ = stdout.Write([]byte("not-a-valid-tar-stream"))
			return errors.New("git archive exited 128")
		},
	}
	dst := filepath.Join(t.TempDir(), "source")
	if err := extractGitArchive(context.Background(), runner, "/unused", "e78a4507", dst); err == nil {
		t.Fatal("expected error for invalid tar stream")
	}
	if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected failed extraction to leave no partial destination dir, stat err=%v", err)
	}
}
