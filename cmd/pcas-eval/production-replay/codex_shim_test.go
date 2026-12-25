package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type shimTestHarness struct {
	t      *testing.T
	root   string
	cfg    shimConfig
	thread map[string]any
	turn   map[string]any
	schema json.RawMessage
	rec    shimRecord
}

func newShimHarness(t *testing.T) *shimTestHarness {
	t.Helper()
	root := t.TempDir()
	h := &shimTestHarness{
		t:    t,
		root: root,
		cfg: shimConfig{
			Mode:       "replay",
			CaseID:     "fictional-case",
			RecordFile: filepath.Join(root, "record.jsonl"),
			StateFile:  filepath.Join(root, "state.json"),
		},
		thread: map[string]any{
			"model":                 "fictional-model",
			"cwd":                   "/fictional/scratch",
			"sandbox":               "read-only",
			"approvalPolicy":        "never",
			"ephemeral":             true,
			"baseInstructions":      "Fictional instruction",
			"developerInstructions": "Fictional format",
		},
		schema: json.RawMessage(`{"type":"object","properties":{"first":{"type":"string"},"second":{"type":"string"}},"required":["first","second"]}`),
	}
	var schemaMap map[string]any
	_ = decodeUseNumber(h.schema, &schemaMap)
	h.turn = map[string]any{
		"threadId":     "original-thread",
		"input":        []any{map[string]any{"type": "text", "text": "Fictional input"}},
		"outputSchema": schemaMap,
	}
	h.rec = shimRecord{
		Version:    1,
		Ordinal:    1,
		CaseID:     h.cfg.CaseID,
		Complete:   true,
		Thread:     h.thread,
		Turn:       h.turn,
		SchemaRaw:  h.schema,
		TurnResult: map[string]any{"turn": map[string]any{"id": "original-turn"}},
		TurnError:  nil,
		Events: []map[string]any{
			{"method": "thread/tokenUsage/updated", "params": map[string]any{"threadId": "original-thread", "tokenUsage": map[string]any{"last": map[string]any{"inputTokens": json.Number("123"), "outputTokens": json.Number("45")}}}},
			{"method": "item/completed", "params": map[string]any{"threadId": "original-thread", "item": map[string]any{"type": "agentMessage", "text": `{"first":"a","second":"b"}`}}},
			{"method": "turn/completed", "params": map[string]any{"threadId": "original-thread", "turn": map[string]any{"id": "original-turn", "status": "completed"}}},
		},
	}
	h.seal(&h.rec)
	h.saveRecords(h.rec)
	return h
}

func (h *shimTestHarness) seal(rec *shimRecord) {
	h.t.Helper()
	bound, err := shimBinding(rec.Thread, rec.Turn, rec.SchemaRaw)
	if err != nil {
		h.t.Fatal(err)
	}
	rec.InputSHA256, err = shimDigest(bound)
	if err != nil {
		h.t.Fatal(err)
	}
	rec.OutputSHA256, err = shimDigest(map[string]any{
		"result": rec.TurnResult,
		"error":  rec.TurnError,
		"events": rec.Events,
	})
	if err != nil {
		h.t.Fatal(err)
	}
}

func (h *shimTestHarness) saveRecords(recs ...shimRecord) {
	h.t.Helper()
	var buf bytes.Buffer
	for _, r := range recs {
		turnRaw := h.buildRawTurn(r.Turn, r.SchemaRaw)
		obj := map[string]any{
			"version":       r.Version,
			"ordinal":       r.Ordinal,
			"case_id":       r.CaseID,
			"complete":      r.Complete,
			"thread":        r.Thread,
			"turn":          turnRaw,
			"turn_result":   r.TurnResult,
			"turn_error":    r.TurnError,
			"events":        r.Events,
			"input_sha256":  r.InputSHA256,
			"output_sha256": r.OutputSHA256,
		}
		b, err := compactJSON(obj)
		if err != nil {
			h.t.Fatal(err)
		}
		buf.Write(b)
		buf.WriteByte('\n')
	}
	if err := os.WriteFile(h.cfg.RecordFile, buf.Bytes(), 0600); err != nil {
		h.t.Fatal(err)
	}
}

func (h *shimTestHarness) buildRawTurn(turn map[string]any, rawSchema json.RawMessage) json.RawMessage {
	m := map[string]any{}
	for k, v := range turn {
		m[k] = v
	}
	if len(bytes.TrimSpace(rawSchema)) > 0 {
		m["outputSchema"] = rawSchema
	}
	b, _ := compactJSON(m)
	return json.RawMessage(b)
}

func (h *shimTestHarness) readState() shimState {
	h.t.Helper()
	raw, err := os.ReadFile(h.cfg.StateFile)
	if err != nil {
		h.t.Fatal(err)
	}
	var st shimState
	if err := decodeUseNumber(raw, &st); err != nil {
		h.t.Fatal(err)
	}
	return st
}

func TestShimExactReplyAndUsageWithoutStartingLiveProvider(t *testing.T) {
	h := newShimHarness(t)
	turnWithThread := deepCopyMap(h.turn)
	turnWithThread["threadId"] = "replay-thread-1"
	reqs := []map[string]any{
		{"id": 0, "method": "initialize"},
		{"id": 1, "method": "thread/start", "params": h.thread},
		{"id": 2, "method": "turn/start", "params": h.buildRawTurn(turnWithThread, h.schema)},
	}
	var in bytes.Buffer
	for _, r := range reqs {
		b, _ := compactJSON(r)
		in.Write(b)
		in.WriteByte('\n')
	}
	var out bytes.Buffer
	if err := runCodexShimConfig(h.cfg, &in, &out, nil); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) < 4 {
		t.Fatalf("expected >=4 output messages, got %d", len(lines))
	}
	var msgItem map[string]any
	_ = decodeUseNumber([]byte(lines[len(lines)-2]), &msgItem)
	gotText := msgItem["params"].(map[string]any)["item"].(map[string]any)["text"]
	wantText := h.rec.Events[1]["params"].(map[string]any)["item"].(map[string]any)["text"]
	if gotText != wantText {
		t.Fatalf("reply mismatch: got %v want %v", gotText, wantText)
	}
	st := h.readState()
	if st.LiveProviderStarts != 0 || st.Completed != 1 {
		t.Fatalf("unexpected state: %+v", st)
	}
}

func TestShimRejectsChangedInstructionsContextModelAndSchemaOrder(t *testing.T) {
	for _, kind := range []string{"instructions", "context", "model", "schema_order"} {
		t.Run(kind, func(t *testing.T) {
			h := newShimHarness(t)
			thread := deepCopyMap(h.thread)
			turn := deepCopyMap(h.turn)
			schema := h.schema
			switch kind {
			case "instructions":
				thread["baseInstructions"] = thread["baseInstructions"].(string) + " Changed"
			case "context":
				turn["input"].([]any)[0].(map[string]any)["text"] = "Fictional input Changed"
			case "model":
				thread["model"] = "different-model"
			case "schema_order":
				schema = json.RawMessage(`{"type":"object","properties":{"second":{"type":"string"},"first":{"type":"string"}},"required":["first","second"]}`)
			}
			var output []map[string]any
			machine, err := newCodexReplayMachine(h.cfg, func(m map[string]any) error {
				output = append(output, m)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := machine.handle(map[string]any{"id": 1, "method": "thread/start", "params": thread}, nil); err != nil {
				t.Fatal(err)
			}
			tid := output[len(output)-1]["result"].(map[string]any)["thread"].(map[string]any)["id"].(string)
			turn["threadId"] = tid
			rawTurn := h.buildRawTurn(turn, schema)
			if err := machine.handle(map[string]any{"id": 2, "method": "turn/start", "params": turn}, rawTurn); err != nil {
				t.Fatal(err)
			}
			if output[len(output)-1]["error"] == nil {
				t.Fatal("expected RPC error on mismatch")
			}
			st := h.readState()
			if st.Cursor != 0 || len(st.Errors) == 0 || st.Errors[0].Code != "input_mismatch" {
				t.Fatalf("unexpected state: %+v", st)
			}
		})
	}
}

func TestShimScratchPathIgnoredButToolModeBound(t *testing.T) {
	h := newShimHarness(t)
	thread := deepCopyMap(h.thread)
	thread["cwd"] = "/another/private/scratch"
	var output []map[string]any
	machine, err := newCodexReplayMachine(h.cfg, func(m map[string]any) error {
		output = append(output, m)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := machine.handle(map[string]any{"id": 1, "method": "thread/start", "params": thread}, nil); err != nil {
		t.Fatal(err)
	}
	tid := output[len(output)-1]["result"].(map[string]any)["thread"].(map[string]any)["id"].(string)
	turn := deepCopyMap(h.turn)
	turn["threadId"] = tid
	if err := machine.handle(map[string]any{"id": 2, "method": "turn/start", "params": turn}, h.buildRawTurn(turn, h.schema)); err != nil {
		t.Fatal(err)
	}
	if h.readState().Completed != 1 {
		t.Fatal("expected completed=1 with different scratch cwd")
	}
	thread["sandbox"] = "workspace-write"
	if err := machine.handle(map[string]any{"id": 3, "method": "thread/start", "params": thread}, nil); err != nil {
		t.Fatal(err)
	}
	if output[len(output)-1]["error"] == nil {
		t.Fatal("expected error for workspace-write sandbox")
	}
}

func TestShimMissingOrDuplicateReplyIsVisibleAndNeverReused(t *testing.T) {
	h := newShimHarness(t)
	var output []map[string]any
	machine, err := newCodexReplayMachine(h.cfg, func(m map[string]any) error {
		output = append(output, m)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = machine.handle(map[string]any{"id": 1, "method": "thread/start", "params": h.thread}, nil)
	tid := output[len(output)-1]["result"].(map[string]any)["thread"].(map[string]any)["id"].(string)
	turn := deepCopyMap(h.turn)
	turn["threadId"] = tid
	rawTurn := h.buildRawTurn(turn, h.schema)
	_ = machine.handle(map[string]any{"id": 2, "method": "turn/start", "params": turn}, rawTurn)
	_ = machine.handle(map[string]any{"id": 3, "method": "turn/start", "params": turn}, rawTurn)
	if output[len(output)-1]["error"] == nil {
		t.Fatal("expected error on missing second reply")
	}
	st := h.readState()
	if st.Completed != 1 || len(st.Errors) == 0 || st.Errors[0].Code != "missing_reply" {
		t.Fatalf("unexpected state: %+v", st)
	}
}

func TestShimRejectsTamperedOutputIncompleteAndDuplicateRecording(t *testing.T) {
	for _, change := range []string{"output", "incomplete", "duplicate"} {
		t.Run(change, func(t *testing.T) {
			h := newShimHarness(t)
			rec := h.rec
			rec.Events = []map[string]any{deepCopyMap(h.rec.Events[0]), deepCopyMap(h.rec.Events[1]), deepCopyMap(h.rec.Events[2])}
			switch change {
			case "output":
				rec.Events[1]["params"].(map[string]any)["item"].(map[string]any)["text"] = "Changed output"
				h.saveRecords(rec)
			case "incomplete":
				rec.Complete = false
				h.saveRecords(rec)
			case "duplicate":
				h.saveRecords(rec, rec)
			}
			if _, err := newCodexReplayMachine(h.cfg, func(map[string]any) error { return nil }); err == nil {
				t.Fatalf("expected error for %s", change)
			}
		})
	}
}

func TestShimRefusesLiveBinaryInReplayMode(t *testing.T) {
	h := newShimHarness(t)
	cfg := h.cfg
	cfg.RealBinary = "/not/a/replay/binary"
	if err := runCodexShimConfig(cfg, bytes.NewReader(nil), &bytes.Buffer{}, nil); err == nil {
		t.Fatal("expected error when real_binary configured in replay mode")
	}
}

func TestShimRecorderOmitsAccountCredentialsAndPreservesTerminalFailure(t *testing.T) {
	h := newShimHarness(t)
	_ = os.Remove(h.cfg.RecordFile)
	cfg := h.cfg
	cfg.Mode = "record"
	cfg.CallLimit = 1
	rec, err := newCodexRecorder(cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = rec.onRequest(map[string]any{"id": 0, "method": "account/read"}, nil)
	_ = rec.onResponse(map[string]any{"id": 0, "result": map[string]any{"account": map[string]any{"type": "chatgpt", "email": "private@example.invalid", "accessToken": "secret"}}})
	_, _ = rec.onRequest(map[string]any{"id": 1, "method": "thread/start", "params": h.thread}, nil)
	_ = rec.onResponse(map[string]any{"id": 1, "result": map[string]any{"thread": map[string]any{"id": "original-thread"}}})
	ok, err := rec.onRequest(map[string]any{"id": 2, "method": "turn/start", "params": h.turn}, h.buildRawTurn(h.turn, h.schema))
	if err != nil || !ok {
		t.Fatalf("first turn rejected: ok=%v err=%v", ok, err)
	}
	failure := map[string]any{"code": json.Number("-32000"), "message": "Fictional provider error"}
	if err := rec.onResponse(map[string]any{"id": 2, "error": failure}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(cfg.RecordFile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, "private@example.invalid") || strings.Contains(text, "accessToken") {
		t.Fatal("account credentials leaked into recording")
	}
	var saved shimRecord
	_ = decodeUseNumber(raw, &saved)
	if saved.TurnError["message"] != "Fictional provider error" {
		t.Fatalf("terminal error lost: %+v", saved.TurnError)
	}
	ok2, err := rec.onRequest(map[string]any{"id": 3, "method": "turn/start", "params": h.turn}, h.buildRawTurn(h.turn, h.schema))
	if err != nil || ok2 {
		t.Fatalf("call_limit did not suppress second turn: ok=%v err=%v", ok2, err)
	}
	st := h.readState()
	if st.Suppressed != 1 || len(st.Errors) == 0 || st.Errors[0].Code != "capture_call_limit" {
		t.Fatalf("unexpected state: %+v", st)
	}
	info, _ := os.Stat(cfg.RecordFile)
	if info.Mode().Perm() != 0600 {
		t.Fatalf("expected 0600 mode, got %o", info.Mode().Perm())
	}
}

func TestShimInterruptedCaptureRemainsIncomplete(t *testing.T) {
	h := newShimHarness(t)
	_ = os.Remove(h.cfg.RecordFile)
	cfg := h.cfg
	cfg.Mode = "record"
	cfg.CallLimit = 1
	rec, err := newCodexRecorder(cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = rec.onRequest(map[string]any{"id": 1, "method": "thread/start", "params": h.thread}, nil)
	_ = rec.onResponse(map[string]any{"id": 1, "result": map[string]any{"thread": map[string]any{"id": "original-thread"}}})
	_, _ = rec.onRequest(map[string]any{"id": 2, "method": "turn/start", "params": h.turn}, h.buildRawTurn(h.turn, h.schema))
	if err := rec.close(); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(cfg.RecordFile)
	var saved shimRecord
	_ = decodeUseNumber(raw, &saved)
	if saved.Complete {
		t.Fatal("interrupted capture should remain complete=false")
	}
	st := h.readState()
	if len(st.Errors) == 0 || st.Errors[0].Code != "capture_incomplete" {
		t.Fatalf("unexpected state: %+v", st)
	}
}
