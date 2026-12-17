package skins

import (
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	maxAssetBytes    = 5 << 20
	maxManifestBytes = 1 << 20
)

var assetPattern = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9._-]*[.](png|jpg|jpeg|webp)$`)

func assetType(name string) string {
	if !assetPattern.MatchString(name) || strings.Contains(name, "..") {
		return ""
	}
	switch filepath.Ext(name) {
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	default:
		return "image/jpeg"
	}
}

// Loader holds a startup snapshot. Assets are checked again on every read.
type Loader struct {
	dir   string
	packs []SkinPack
}

func isDirectory(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir()
}

func NewLoader(dir string) *Loader {
	l := &Loader{packs: []SkinPack{Default()}}
	if dir == "" {
		return l
	}
	root, err := filepath.Abs(dir)
	if err != nil || !isDirectory(root) {
		return l
	}
	l.dir = root
	// ReadDir sorts by filename, which must match the manifest ID.
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		id := e.Name()
		if !e.IsDir() || !keyPattern.MatchString(id) || id == defaultID {
			continue
		}
		data, ok := l.readFile(filepath.Join(id, "skin.json"), maxManifestBytes)
		var pack SkinPack
		if !ok || json.Unmarshal(data, &pack) != nil || pack.ID != id || !pack.valid() {
			continue
		}
		pack.BuiltIn = false
		l.packs = append(l.packs, pack)
	}
	return l
}

func (p SkinPack) clone() SkinPack {
	p.Worldlines = maps.Clone(p.Worldlines)
	p.WorldlinePresets = slices.Clone(p.WorldlinePresets)
	p.Voice.ToneGuidelines = slices.Clone(p.Voice.ToneGuidelines)
	p.Voice.ForbiddenCliches = slices.Clone(p.Voice.ForbiddenCliches)
	return p
}

func (l *Loader) List() []SkinPack {
	out := make([]SkinPack, len(l.packs))
	for i, p := range l.packs {
		out[i] = p.clone()
	}
	return out
}

func (l *Loader) Get(id string) (SkinPack, bool) {
	for _, p := range l.packs {
		if p.ID == id {
			return p.clone(), true
		}
	}
	return Default(), false
}

// readFile confines the open to the mount and verifies that the descriptor
// still refers to the regular file checked before opening.
func (l *Loader) readFile(relative string, limit int64) ([]byte, bool) {
	info, err := os.Lstat(filepath.Join(l.dir, relative))
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, false
	}
	f, err := os.OpenInRoot(l.dir, relative)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	return data, err == nil && int64(len(data)) <= limit
}

func (l *Loader) ResolveAssetPath(packID, assetName string) (absPath, contentType string, ok bool) {
	kind := assetType(assetName)
	if kind == "" || !keyPattern.MatchString(packID) || packID == defaultID || l.dir == "" {
		return "", "", false
	}
	if !slices.ContainsFunc(l.packs, func(p SkinPack) bool { return p.ID == packID }) {
		return "", "", false
	}
	packDir := filepath.Join(l.dir, packID)
	assets := filepath.Join(packDir, "assets")
	path := filepath.Clean(filepath.Join(assets, assetName))
	if !strings.HasPrefix(path, assets+string(filepath.Separator)) || !isDirectory(l.dir) || !isDirectory(packDir) || !isDirectory(assets) {
		return "", "", false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxAssetBytes {
		return "", "", false
	}
	return path, kind, true
}

func (l *Loader) ReadAsset(packID, assetName string) ([]byte, string, bool) {
	_, kind, ok := l.ResolveAssetPath(packID, assetName)
	if !ok {
		return nil, "", false
	}
	data, ok := l.readFile(filepath.Join(packID, "assets", assetName), maxAssetBytes)
	return data, kind, ok
}
