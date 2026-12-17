package skins

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func mountPack(t *testing.T, dir, id string, p SkinPack) string {
	t.Helper()
	root := filepath.Join(dir, id)
	if err := os.MkdirAll(filepath.Join(root, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "skin.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestLoaderKeepsDefaultFirstAndSkipsBrokenMounts(t *testing.T) {
	dir := t.TempDir()
	for _, id := range []string{"z-pack", "a-pack", "default-minimal", "Bad", ".hidden", "bad-avatar", "bad-color", "overlong", "wrong-id", "bad-json", "link-json"} {
		p := Default()
		p.ID = id
		switch id {
		case "bad-avatar":
			p.WorldlinePresets[0].Avatar = "../bad.jpg"
		case "bad-color":
			p.AccentColor = "#abc"
		case "overlong":
			p.Name = strings.Repeat("皮", 65)
		case "wrong-id":
			p.ID = "elsewhere"
		}
		root := mountPack(t, dir, id, p)
		file := filepath.Join(root, "skin.json")
		switch id {
		case "bad-json":
			if err := os.WriteFile(file, []byte("{"), 0600); err != nil {
				t.Fatal(err)
			}
		case "link-json":
			if err := os.Rename(file, file+".bak"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(file+".bak", file); err != nil {
				t.Fatal(err)
			}
		}
	}
	l := NewLoader(dir)
	got := l.List()
	if len(got) != 3 || !got[0].BuiltIn || got[0].ID != "default-minimal" || got[1].ID != "a-pack" || got[1].BuiltIn || got[2].ID != "z-pack" {
		t.Fatalf("unexpected packs %v", got)
	}
	got[1].WorldlinePresets[0].Key = "modified"
	if p, ok := l.Get("a-pack"); !ok || p.WorldlinePresets[0].Key == "modified" {
		t.Fatal("shared mutable manifest")
	}
	if p, ok := l.Get("unknown"); ok || !p.BuiltIn || len(NewLoader("").List()) != 1 {
		t.Fatal("missing fallback")
	}
}

func TestAssetsRejectTraversalSymlinksAndOversizeFiles(t *testing.T) {
	dir := t.TempDir()
	p := Default()
	p.ID = "synth-worldline-pack"
	root := mountPack(t, dir, p.ID, p)
	assets := filepath.Join(root, "assets")
	l := NewLoader(dir)
	for name, kind := range map[string]string{"img.png": "image/png", "img.jpeg": "image/jpeg", "img.jpg": "image/jpeg", "img.webp": "image/webp", "img.svg": "", "bad..png": "", "img.png.exe": ""} {
		file := filepath.Join(assets, name)
		if err := os.WriteFile(file, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
		path, got, ok := l.ResolveAssetPath(p.ID, name)
		if ok != (kind != "") || got != kind || (ok && path != file) {
			t.Errorf("wrong asset result for %q", name)
		}
	}
	file := filepath.Join(assets, "img.png")
	if err := os.Symlink(file, filepath.Join(assets, "link.png")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../img.png", "..\\img.png", "/img.png", "link.png", "a/../img.png"} {
		if _, _, ok := l.ResolveAssetPath(p.ID, name); ok {
			t.Errorf("served %q", name)
		}
	}
	if err := os.Truncate(file, 5<<20); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := l.ResolveAssetPath(p.ID, "img.png"); !ok {
		t.Fatal("rejected file at limit")
	}
	if err := os.Truncate(file, (5<<20)+1); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := l.ResolveAssetPath(p.ID, "img.png"); ok {
		t.Fatal("accepted oversized file")
	}
	if err := os.Rename(assets, assets+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(assets+"-old", assets); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := l.ReadAsset(p.ID, "img.jpg"); ok {
		t.Fatal("followed directory symlink")
	}
}

func TestWorldlineOverridesAndAnchorBounds(t *testing.T) {
	p := Default()
	p.Avatar = "hall.png"
	p.Worldlines = map[string]WorldlinePreset{
		"project": {Label: "绑定", Avatar: "project.webp"},
		"life":    {Label: "自定义"},
	}
	for _, tc := range []struct{ id, name, key, label string }{
		{"", "", "life", "日常大厅"}, {"project", "demo", "life", "绑定"}, {"other", "demo", "life", "自定义"},
		{"other", "demo", "research", "深度研读线"}, {"other", "demo", "missing", "demo · 专职线"}, {"other", "", "", "项目专职线"},
	} {
		w := ResolveWorldline(p, tc.id, tc.name, tc.key)
		if w.WorldlineLabel != tc.label || w.CompanionName != p.CompanionName {
			t.Errorf("bad resolution %+v", w)
		}
		avatar := "hall.png"
		if tc.id == "project" {
			avatar = "project.webp"
		}
		if w.AvatarURL != "/v1/workspace/skins/"+p.ID+"/assets/"+avatar {
			t.Error(w.AvatarURL)
		}
	}
	w := ResolveWorldline(p, "", "", "")
	w.PersonaNote = strings.Repeat("注", 400)
	w.ToneGuidelines = make([]string, 20)
	for i := range w.ToneGuidelines {
		w.ToneGuidelines[i] = "style\n- " + strings.Repeat("调", 200)
	}
	text := FormatWorldlineAnchor(w)
	if text != FormatWorldlineAnchor(w) || utf8.RuneCountInString(text) > 1100 || strings.Count(text, "style") != 6 || strings.Contains(text, "style\n") {
		t.Fatal("unstable or unbounded skin data")
	}
	w.ChipMetaphor = false
	if FormatWorldlineAnchor(w) == text {
		t.Fatal("metaphor flag ignored")
	}
}
