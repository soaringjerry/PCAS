package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/roles"
	"github.com/soaringjerry/PCAS/internal/workspace/skins"
)

type skinWorkspace struct {
	workspace.API
	project   string
	selection skinSelection
}

func (s *skinWorkspace) ActiveSkinSelection(context.Context, memory.Scope) (string, map[string]string, error) {
	return s.selection.SkinID, s.selection.WorldlineSkins, nil
}

func (s *skinWorkspace) SaveSkinSelection(_ context.Context, _ memory.Scope, id string, keys map[string]string) error {
	s.selection = skinSelection{SkinID: id, WorldlineSkins: keys}
	return nil
}

func (s *skinWorkspace) RoleRosterData(context.Context, memory.Scope) (map[string]roles.StoredOverride, []roles.ShopRef, []roles.AreaRef, []roles.PurposeStats, error) {
	return nil, []roles.ShopRef{{ID: s.project, Name: "demo"}}, nil, nil, nil
}

func (*skinWorkspace) UpsertRoleProfile(context.Context, memory.Scope, roles.StoredOverride) error {
	return nil
}

func skinRequest(t *testing.T, h http.Handler, method, path, body string, code int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "/v1/workspace/"+path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer synthetic")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != code {
		t.Fatalf("%s %s returned %d, want %d", method, path, w.Code, code)
	}
	return w
}

func skinFixture(t *testing.T) (http.Handler, *skinWorkspace, string) {
	t.Helper()
	dir := t.TempDir()
	p := skins.Default()
	p.ID = "synth-worldline-pack"
	p.CompanionName = "合成伴侣"
	p.Avatar = "hall.png"
	p.Worldlines = map[string]skins.WorldlinePreset{"custom": {Label: "合成世界线", Avatar: "project.png"}}
	root := filepath.Join(dir, p.ID)
	assets := filepath.Join(root, "assets")
	if err := os.MkdirAll(assets, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "skin.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	store := &skinWorkspace{project: string(memory.NewID())}
	return New(nil, nil, NewOwnerToken("synthetic", memory.NewID()), nil, slog.Default(), Options{Workspace: store, SkinsDir: dir}), store, assets
}

func TestSkinSelectionUpdatesRosterAndProjectViews(t *testing.T) {
	h, store, _ := skinFixture(t)
	var list struct {
		Skins          []skins.SkinPack
		SkinID         string
		WorldlineSkins map[string]string
	}
	getList := func() {
		w := skinRequest(t, h, "GET", "skins", "", 200)
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
	}
	getList()
	if len(list.Skins) != 2 || list.Skins[0].ID != "default-minimal" || list.Skins[1].ID != "synth-worldline-pack" || list.SkinID != list.Skins[0].ID || list.WorldlineSkins == nil {
		t.Fatal("unexpected initial selection")
	}
	for _, body := range []string{`{"skinId":"missing"}`, `{"skinId":"default-minimal","worldlineSkins":{"../":"life"}}`, `{"skinId":"default-minimal","worldlineSkins":{"` + store.project + `":"missing"}}`} {
		skinRequest(t, h, "PUT", "skins/active", body, 400)
	}
	if store.selection.SkinID != "" {
		t.Fatal("saved invalid selection")
	}
	skinRequest(t, h, "PUT", "skins/active", `{"skinId":"synth-worldline-pack","worldlineSkins":{"`+store.project+`":"custom"}}`, 200)
	getList()
	if list.SkinID != "synth-worldline-pack" || list.WorldlineSkins[store.project] != "custom" {
		t.Fatal("selection missing on reload")
	}
	var roster roles.RosterResponse
	w := skinRequest(t, h, "GET", "roles", "", 200)
	if err := json.Unmarshal(w.Body.Bytes(), &roster); err != nil {
		t.Fatal(err)
	}
	if roster.ActiveSkin == nil || roster.ActiveSkin.ID != list.SkinID || roster.FrontDoor.Name != "合成伴侣" || len(roster.Shopkeepers) != 1 || roster.Shopkeepers[0].WorldlineLabel != "合成世界线" {
		t.Fatal("selection missing on roster")
	}
	for _, method := range []string{"GET", "PUT"} {
		w := skinRequest(t, h, method, "roles/shop:"+store.project, "{}", 200)
		var profile roles.Profile
		if err := json.Unmarshal(w.Body.Bytes(), &profile); err != nil || profile.AvatarURL != "/v1/workspace/skins/synth-worldline-pack/assets/project.png" {
			t.Fatalf("project skin lost on %s", method)
		}
	}
	store.selection.SkinID = "unmounted"
	getList()
	if list.SkinID != "default-minimal" {
		t.Fatal("removed pack did not fall back")
	}
}

func TestSkinSelectionRequiresOwnerAndOptionalPersistence(t *testing.T) {
	h := New(nil, nil, NewOwnerToken("synthetic", memory.NewID()), nil, slog.Default())
	w := skinRequest(t, h, "GET", "skins", "", 200)
	if !strings.Contains(w.Body.String(), `"skinId":"default-minimal"`) {
		t.Fatal("missing default")
	}
	skinRequest(t, h, "PUT", "skins/active", `{"skinId":"default-minimal"}`, 501)
	agent := New(nil, nil, scopedAuth{memory.Scope{OwnerID: memory.NewID(), PrincipalID: "agent"}}, nil, slog.Default())
	skinRequest(t, agent, "GET", "skins", "", 403)
	skinRequest(t, agent, "PUT", "skins/active", `{"skinId":"default-minimal"}`, 403)
}

func TestSkinAssetsServeOnlyValidatedRasterImages(t *testing.T) {
	h, _, assets := skinFixture(t)
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(assets, "hall.png")
	if err := os.WriteFile(file, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, filepath.Join(assets, "link.png")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bad.svg", "wrong.png"} {
		if err := os.WriteFile(filepath.Join(assets, name), []byte("<svg/>"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const base = "skins/synth-worldline-pack/assets/"
	w := skinRequest(t, h, "GET", base+"hall.png", "", 200)
	if !bytes.Equal(w.Body.Bytes(), buf.Bytes()) || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Cache-Control") != "public, max-age=3600" {
		t.Fatal("wrong raster response")
	}
	for _, name := range []string{"../assets/hall.png", "%2e%2e%2fhall.png", "%2e%2e/hall.png", "bad.svg", "link.png", "wrong.png", "missing.jpg", "a%5chall.png"} {
		skinRequest(t, h, "GET", base+name, "", 404)
	}
}
