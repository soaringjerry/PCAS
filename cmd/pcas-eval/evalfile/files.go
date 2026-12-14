// Package evalfile publishes private artifacts without replacing existing files.
package evalfile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

func Write(path string, b []byte) error {
	if err := CheckNew(path); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".pcas-eval-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Link(f.Name(), path)
}

func JSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return Write(path, append(data, '\n'))
}

// CheckNew rejects tracked workspaces, including worktrees and symlinked
// ancestors. A repository has a gitfile or a metadata directory with HEAD.
func CheckNew(path string) error {
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		if err != nil {
			return err
		}
		return fmt.Errorf("artifact already exists: %s", path)
	}
	dir, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return err
	}
	for {
		resolved, e := filepath.EvalSymlinks(dir)
		if e == nil {
			dir = resolved
			break
		}
		if !os.IsNotExist(e) || filepath.Dir(dir) == dir {
			return e
		}
		dir = filepath.Dir(dir)
	}
	for {
		marker := filepath.Join(dir, ".git")
		info, e := os.Lstat(marker)
		if e == nil {
			if !info.IsDir() {
				return fmt.Errorf("use an output directory outside Git")
			}
			if _, e = os.Stat(filepath.Join(marker, "HEAD")); !os.IsNotExist(e) {
				return fmt.Errorf("use an output directory outside Git")
			}
		} else if !os.IsNotExist(e) {
			return e
		}
		if filepath.Dir(dir) == dir {
			return nil
		}
		dir = filepath.Dir(dir)
	}
}
