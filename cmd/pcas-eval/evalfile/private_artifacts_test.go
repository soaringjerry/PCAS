package evalfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestArtifactsArePrivateAndNeverOverwriteEvidence(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "new", "artifact")
	if err := Write(path, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, []byte("second")); err == nil {
		t.Fatal("overwrote previous run")
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "first" {
		t.Fatal(string(data), err)
	}
}

func TestRejectsWorktreeAndSymlinkIntoRepository(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/main"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(repo, link); err != nil {
		t.Fatal(err)
	}
	if err := Write(filepath.Join(link, "sub", "private"), nil); err == nil {
		t.Fatal("followed link")
	}
	if err := os.WriteFile(filepath.Join(root, ".git"), []byte("gitdir: elsewhere"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Write(filepath.Join(root, "private"), nil); err == nil {
		t.Fatal("wrote inside worktree")
	}
}
