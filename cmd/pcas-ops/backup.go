package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

func extractGitArchive(ctx context.Context, runner cmdRunner, repoDir, sha, dstDir string) error {
	parent := filepath.Dir(dstDir)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	tmpDir, err := os.MkdirTemp(parent, ".extract-*")
	if err != nil {
		return err
	}
	if err := os.Chmod(tmpDir, 0755); err != nil {
		_ = os.RemoveAll(tmpDir)
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(tmpDir)
		}
	}()

	pr, pw := io.Pipe()
	errCh := make(chan error, 1)
	go func() {
		err := runner.Run(ctx, repoDir, nil, nil, pw, io.Discard, "git", "archive", "--format=tar", sha)
		_ = pw.CloseWithError(err)
		errCh <- err
	}()
	extractErr := untarStream(pr, tmpDir)
	if extractErr == nil {
		// archive/tar stops at the two 512-byte EOF zero blocks without reading
		// git archive's remaining 10 KiB record padding; drain before closing pr
		// so the writer does not hit io.ErrClosedPipe.
		_, _ = io.Copy(io.Discard, pr)
	}
	_ = pr.Close()
	archiveErr := <-errCh
	if extractErr != nil {
		return extractErr
	}
	if archiveErr != nil {
		return archiveErr
	}
	if err := os.Rename(tmpDir, dstDir); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func untarStream(r io.Reader, dstDir string) error {
	absDst, err := filepath.Abs(dstDir)
	if err != nil {
		return err
	}
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read git archive tar: %w", err)
		}
		if hdr.Typeflag == tar.TypeXGlobalHeader || hdr.Typeflag == tar.TypeXHeader {
			continue
		}
		clean := filepath.Clean(hdr.Name)
		if clean == "." || clean == "" {
			continue
		}
		target := filepath.Join(absDst, clean)
		if !strings.HasPrefix(target, absDst+string(os.PathSeparator)) {
			return fmt.Errorf("unsafe tar path %q", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, os.FileMode(hdr.Mode)&0777|0700); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode)&0777)
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, tr); err != nil {
				_ = f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return err
			}
		}
	}
}

type backupRecord struct {
	Backup            string           `json:"backup"`
	DatabaseBytes     int64            `json:"databaseBytes"`
	FileBytes         int64            `json:"fileBytes"`
	PriorImage        string           `json:"priorImage"`
	Revision          string           `json:"revision"`
	Validated         bool             `json:"validated"`
	DumpCompress      string           `json:"dumpCompress"`
	ExcludedCodexLogs bool             `json:"excludedCodexLogs"`
	TimingMS          map[string]int64 `json:"timingMs"`
}

func shouldExcludeVolumePath(relSlash string, includeCodexLogs bool) bool {
	if includeCodexLogs {
		return false
	}
	relSlash = strings.TrimPrefix(relSlash, "./")
	if relSlash == "codex/tmp" || strings.HasPrefix(relSlash, "codex/tmp/") {
		return true
	}
	if relSlash == "codex/shell_snapshots" || strings.HasPrefix(relSlash, "codex/shell_snapshots/") {
		return true
	}
	if relSlash == "codex/models_cache.json" {
		return true
	}
	if strings.HasPrefix(relSlash, "codex/logs_") && strings.Contains(relSlash, ".sqlite") {
		return true
	}
	return false
}

func backupLive(ctx context.Context, cfg opsConfig, sha string, inspection containerInspect) (backupRecord, error) {
	backupStart := time.Now()
	stamp := time.Now().UTC().Format("20060102T150405Z")
	randBytes := make([]byte, 4)
	if _, err := rand.Read(randBytes); err != nil {
		return backupRecord{}, err
	}
	short := sha
	if len(short) > 7 {
		short = short[:7]
	}
	target := filepath.Join(cfg.BackupsDir, fmt.Sprintf("foundation-review-%s-%s-%s", short, stamp, hex.EncodeToString(randBytes)))
	if err := os.MkdirAll(cfg.BackupsDir, 0700); err != nil {
		return backupRecord{}, err
	}
	if err := os.Mkdir(target, 0700); err != nil {
		return backupRecord{}, err
	}

	var dataMount, modelsMount string
	for _, m := range inspection.Mounts {
		switch m.Destination {
		case "/var/lib/pcas":
			dataMount = m.Source
		case "/etc/pcas/models.json":
			modelsMount = m.Source
		}
	}
	if dataMount == "" {
		return backupRecord{}, errors.New("could not find /var/lib/pcas mount on live container")
	}
	if modelsMount == "" {
		return backupRecord{}, errors.New("could not find /etc/pcas/models.json mount on live container")
	}

	var (
		wg        sync.WaitGroup
		dbErr     error
		fileErr   error
		dbBytes   int64
		fileBytes int64
		dbMS      int64
		fileMS    int64
	)

	wg.Add(2)
	// Goroutine 1: PostgreSQL custom-format dump (with fast zstd/lz4 compression) + TOC verification.
	go func() {
		defer wg.Done()
		start := time.Now()
		dumpPath := filepath.Join(target, "database.dump")
		dumpFile, err := os.OpenFile(dumpPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			dbErr = err
			return
		}
		var dumpStderr bytes.Buffer
		dumpArgs := []string{"exec", "pcas-db-1", "pg_dump", "-U", "pcas", "-d", "pcas", "-Fc"}
		if strings.TrimSpace(cfg.DumpCompress) != "" {
			dumpArgs = append(dumpArgs, "--compress="+cfg.DumpCompress)
		}
		err = cfg.Runner.Run(ctx, "", nil, nil, dumpFile, &dumpStderr, "docker", cfg.dockerArgs(dumpArgs...)...)
		closeErr := dumpFile.Close()
		if err != nil {
			dbErr = fmt.Errorf("pg_dump failed: %w (%s)", err, strings.TrimSpace(dumpStderr.String()))
			return
		}
		if closeErr != nil {
			dbErr = closeErr
			return
		}
		info, err := os.Stat(dumpPath)
		if err != nil || info.Size() == 0 {
			dbErr = errors.New("empty database backup")
			return
		}
		dbBytes = info.Size()

		readDump, err := os.Open(dumpPath)
		if err != nil {
			dbErr = err
			return
		}
		defer readDump.Close()
		listPath := filepath.Join(target, "restore-list.txt")
		listFile, err := os.OpenFile(listPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			dbErr = err
			return
		}
		var listStderr bytes.Buffer
		err = cfg.Runner.Run(ctx, "", nil, readDump, listFile, &listStderr, "docker", cfg.dockerArgs("exec", "-i", "pcas-db-1", "pg_restore", "--list")...)
		listCloseErr := listFile.Close()
		if err != nil {
			dbErr = fmt.Errorf("pg_restore --list failed: %w (%s)", err, strings.TrimSpace(listStderr.String()))
			return
		}
		if listCloseErr != nil {
			dbErr = listCloseErr
			return
		}
		listInfo, err := os.Stat(listPath)
		if err != nil || listInfo.Size() == 0 {
			dbErr = errors.New("empty pg_restore TOC list")
			return
		}
		dbMS = time.Since(start).Milliseconds()
	}()

	// Goroutine 2: Copy configs and stream-pack file volume concurrently with BestSpeed gzip.
	go func() {
		defer wg.Done()
		start := time.Now()
		if err := copyFilePrivate(cfg.EnvFile, filepath.Join(target, "environment.env")); err != nil {
			fileErr = fmt.Errorf("copy env file: %w", err)
			return
		}
		if err := copyFilePrivate(modelsMount, filepath.Join(target, "models.json")); err != nil {
			fileErr = fmt.Errorf("copy models.json: %w", err)
			return
		}
		for _, rel := range []string{"model-api.json", "notify.json", "codex/auth.json", "google-oauth.json", "x-oauth.json"} {
			src := filepath.Join(dataMount, filepath.FromSlash(rel))
			if _, err := os.Stat(src); err == nil {
				dst := filepath.Join(target, "private-"+strings.ReplaceAll(rel, "/", "-"))
				if err := copyFilePrivate(src, dst); err != nil {
					fileErr = fmt.Errorf("copy %s: %w", rel, err)
					return
				}
			}
		}
		tarPath := filepath.Join(target, "file-volume.tar.gz")
		if err := packVolumeTarGz(dataMount, tarPath, cfg.IncludeCodexLogs); err != nil {
			fileErr = err
			return
		}
		info, err := os.Stat(tarPath)
		if err != nil || info.Size() == 0 {
			fileErr = errors.New("empty file backup")
			return
		}
		fileBytes = info.Size()
		fileMS = time.Since(start).Milliseconds()
	}()

	wg.Wait()
	if dbErr != nil {
		return backupRecord{}, dbErr
	}
	if fileErr != nil {
		return backupRecord{}, fileErr
	}

	rec := backupRecord{
		Backup:            target,
		DatabaseBytes:     dbBytes,
		FileBytes:         fileBytes,
		PriorImage:        inspection.Config.Image,
		Revision:          sha,
		Validated:         true,
		DumpCompress:      cfg.DumpCompress,
		ExcludedCodexLogs: !cfg.IncludeCodexLogs,
		TimingMS: map[string]int64{
			"dbDump":  dbMS,
			"fileTar": fileMS,
			"total":   time.Since(backupStart).Milliseconds(),
		},
	}
	recBytes, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return backupRecord{}, err
	}
	if err := os.WriteFile(filepath.Join(target, "release-record.json"), append(recBytes, '\n'), 0600); err != nil {
		return backupRecord{}, err
	}
	return rec, nil
}

func copyFilePrivate(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func packVolumeTarGz(rootDir, tarPath string, includeCodexLogs bool) error {
	outFile, err := os.OpenFile(tarPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	gz, err := gzip.NewWriterLevel(outFile, gzip.BestSpeed)
	if err != nil {
		_ = outFile.Close()
		return err
	}
	tw := tar.NewWriter(gz)

	walkErr := filepath.WalkDir(rootDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(rootDir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if shouldExcludeVolumePath(relSlash, includeCodexLogs) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		var linkTarget string
		if info.Mode()&os.ModeSymlink != 0 {
			linkTarget, err = os.Readlink(path)
			if err != nil {
				return err
			}
		} else if !info.Mode().IsRegular() && !info.IsDir() {
			return nil
		}
		hdr, err := tar.FileInfoHeader(info, linkTarget)
		if err != nil {
			return err
		}
		hdr.Name = "./" + relSlash
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(tw, f)
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})

	twErr := tw.Close()
	gzErr := gz.Close()
	fileErr := outFile.Close()
	return errors.Join(walkErr, twErr, gzErr, fileErr)
}
