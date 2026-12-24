package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

type fixture struct {
	Store
	key    Key
	task   Item
	writes []workspace.Command
}

func newFixture() *fixture {
	return &fixture{key: Key{OwnerID: memory.NewID(), KeyInput: KeyInput{AllowedDrawers: []string{"work"}}}, task: Item{ID: string(memory.NewID()), Kind: "task", Title: "Release", Version: 3, Notes: "one", Checklist: []workspace.Check{{ID: "step", Text: "Review"}}}}
}
func (f *fixture) AuthenticateMCPKey(_ context.Context, token string) (Key, error) {
	if token != Prefix+"fixture" {
		return Key{}, memory.ErrForbidden
	}
	return f.key, nil
}
func (f *fixture) Memories(context.Context, Key, Arguments, bool) ([]Record, error) {
	return []Record{{Origin: "owner", Text: "visible", Drawer: "work"}, {Origin: "system_self", Text: "hidden", Drawer: "work"}, {Origin: "owner", Text: "secret", Drawer: "vault"}}, nil
}
func (f *fixture) Items(context.Context, Key, string, string, Arguments) ([]Item, error) {
	return []Item{f.task}, nil
}
func (f *fixture) Execute(_ context.Context, _ Key, c workspace.Command) (string, error) {
	f.writes = append(f.writes, c)
	return c.ID, nil
}

func (f *fixture) rpc(method string, params any) string {
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": "fixture", "method": method, "params": params})
	data, _ := json.Marshal((Server{f}).Handle(context.Background(), f.key, raw))
	return string(data)
}
func (f *fixture) invoke(name string, args map[string]any) string {
	return f.rpc("tools/call", map[string]any{"name": name, "arguments": args})
}

func TestReadOnlyKeyFiltersMemoryAndCannotCallHiddenWrites(t *testing.T) {
	f := newFixture()
	for _, version := range []string{"2024-11-05", "2025-03-26"} {
		if !strings.Contains(f.rpc("initialize", map[string]string{"protocolVersion": version}), version) {
			t.Fatal(version)
		}
	}
	if strings.Contains(f.rpc("tools/list", nil), "create_task") {
		t.Fatal("advertised writes")
	}
	got := f.invoke("recall_memories", map[string]any{"query": "test"})
	if !strings.Contains(got, "visible") || strings.Contains(got, "hidden") || strings.Contains(got, "secret") {
		t.Fatal(got)
	}
	f.invoke("create_task", map[string]any{"title": "test"})
	f.key.AllowWrite = true
	f.invoke("save_memory", map[string]any{"text": "password: hunter2-secret", "drawer": "work"})
	f.invoke("save_memory", map[string]any{"text": "test", "kind": "system_self"})
	if len(f.writes) != 0 {
		t.Fatal(f.writes)
	}
	f.key.AllowedDrawers = append(f.key.AllowedDrawers, "vault")
	f.invoke("save_memory", map[string]any{"text": "password: hunter2-secret", "drawer": "work"})
	if len(f.writes) != 1 || f.writes[0].Drawer != "vault" {
		t.Fatal(f.writes)
	}
}

func TestTaskToolsUseCurrentVersionAndAbsoluteStepState(t *testing.T) {
	f := newFixture()
	f.key.AllowWrite = true
	f.invoke("append_task_note", map[string]any{"taskId": f.task.ID, "note": "two", "baseVersion": 2})
	f.invoke("toggle_checklist_item", map[string]any{"taskId": f.task.ID, "stepId": "step", "done": false})
	if len(f.writes) != 0 {
		t.Fatal(f.writes)
	}
	f.invoke("append_task_note", map[string]any{"taskId": f.task.ID, "note": "two"})
	f.invoke("toggle_checklist_item", map[string]any{"taskId": f.task.ID, "stepIndex": 0, "done": true})
	f.invoke("update_task_status", map[string]any{"taskId": f.task.ID, "status": "waiting"})
	if len(f.writes) != 3 || f.writes[0].Text != "one\ntwo" || f.writes[1].ItemID != "step" || f.writes[2].Status != "waiting" {
		t.Fatal(f.writes)
	}
	for _, c := range f.writes {
		if c.ExpectedItemVersion != 3 || c.Reason == "" || c.Summary == "" {
			t.Fatal(c)
		}
	}
}

func TestLocalHTTPAndStdioAuthenticateAndIgnoreNotifications(t *testing.T) {
	s := Server{newFixture()}
	ping := `{"jsonrpc":"2.0","method":"ping","id":5}`
	note := `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	for _, tc := range []struct {
		remote, token, raw string
		code               int
	}{
		{"192.0.2.1:1234", Prefix + "fixture", ping, 403}, {"127.0.0.1:1", "invalid", ping, 401}, {"[::1]:2", Prefix + "fixture", ping, 200}, {"127.0.0.1:2", Prefix + "fixture", note, 202},
	} {
		r := httptest.NewRequest("POST", "/mcp", strings.NewReader(tc.raw))
		r.RemoteAddr = tc.remote
		r.Header.Set("Authorization", "Bearer "+tc.token)
		r.Header.Set("X-Forwarded-For", "127.0.0.1")
		w := httptest.NewRecorder()
		s.HTTP(false).ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatal(w.Code, tc)
		}
	}
	var buf bytes.Buffer
	if err := s.Stdio(context.Background(), strings.NewReader(note+"\n"+ping+"\n"), &buf, Prefix+"fixture", ""); err != nil || strings.Count(buf.String(), "\n") != 1 || !strings.Contains(buf.String(), `"id":5`) {
		t.Fatal(err, buf.String())
	}
}
