package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"syscall"
)

// Match the existing Codex adapter's maximum RPC frame size. Overflow fails the
// capture/replay explicitly, rather than truncating a model request or response.
const maxReplayFrameBytes = 8 << 20

type shimConfig struct {
	Mode       string `json:"mode"`
	CaseID     string `json:"case_id"`
	RecordFile string `json:"record_file"`
	StateFile  string `json:"state_file"`
	RealBinary string `json:"real_binary,omitempty"`
	CallLimit  int    `json:"call_limit,omitempty"`
}

type shimStateError struct {
	Code         string `json:"code"`
	ActualSHA256 any    `json:"actual_sha256"`
}

type shimState struct {
	CaseID             string           `json:"case_id"`
	Requests           int              `json:"requests"`
	Cursor             int              `json:"cursor"`
	Completed          int              `json:"completed"`
	LiveProviderStarts int              `json:"live_provider_starts"`
	Suppressed         int              `json:"suppressed"`
	Errors             []shimStateError `json:"errors"`
}

type shimRecord struct {
	Version      int              `json:"version"`
	Ordinal      int              `json:"ordinal"`
	CaseID       string           `json:"case_id"`
	Complete     bool             `json:"complete"`
	Thread       map[string]any   `json:"thread"`
	Turn         map[string]any   `json:"turn"`
	TurnRaw      json.RawMessage  `json:"-"`
	TurnResult   map[string]any   `json:"turn_result"`
	TurnError    map[string]any   `json:"turn_error"`
	Events       []map[string]any `json:"events"`
	InputSHA256  string           `json:"input_sha256"`
	OutputSHA256 string           `json:"output_sha256"`
	SchemaRaw    json.RawMessage  `json:"-"`
}

func compactJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte{'\n'}), nil
}

// compactOrderedJSON serializes raw JSON bytes preserving object key order and
// emitting raw UTF-8 with no whitespace (matching Python json.dumps(..., ensure_ascii=False, separators=(',',':'))).
func compactOrderedJSON(raw json.RawMessage) ([]byte, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return []byte("null"), nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var buf bytes.Buffer
	if err := writeOrderedValue(dec, &buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeOrderedValue(dec *json.Decoder, buf *bytes.Buffer) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			buf.WriteByte('{')
			first := true
			for dec.More() {
				if !first {
					buf.WriteByte(',')
				}
				first = false
				keyTok, err := dec.Token()
				if err != nil {
					return err
				}
				keyStr, ok := keyTok.(string)
				if !ok {
					return errors.New("expected JSON object key")
				}
				kb, err := compactJSON(keyStr)
				if err != nil {
					return err
				}
				buf.Write(kb)
				buf.WriteByte(':')
				if err := writeOrderedValue(dec, buf); err != nil {
					return err
				}
			}
			endTok, err := dec.Token()
			if err != nil || endTok != json.Delim('}') {
				return errors.New("unterminated JSON object")
			}
			buf.WriteByte('}')
		case '[':
			buf.WriteByte('[')
			first := true
			for dec.More() {
				if !first {
					buf.WriteByte(',')
				}
				first = false
				if err := writeOrderedValue(dec, buf); err != nil {
					return err
				}
			}
			endTok, err := dec.Token()
			if err != nil || endTok != json.Delim(']') {
				return errors.New("unterminated JSON array")
			}
			buf.WriteByte(']')
		default:
			return fmt.Errorf("unexpected JSON delimiter %v", t)
		}
	case json.Number:
		buf.WriteString(string(t))
	case string, bool, nil:
		b, err := compactJSON(t)
		if err != nil {
			return err
		}
		buf.Write(b)
	default:
		b, err := compactJSON(t)
		if err != nil {
			return err
		}
		buf.Write(b)
	}
	return nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func shimDigest(v any) (string, error) {
	b, err := compactJSON(v)
	if err != nil {
		return "", err
	}
	return sha256Hex(b), nil
}

func extractRawField(obj json.RawMessage, field string) json.RawMessage {
	if len(bytes.TrimSpace(obj)) == 0 {
		return nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(obj, &m); err != nil {
		return nil
	}
	return m[field]
}

func shimBinding(thread, turn map[string]any, rawSchema json.RawMessage) (map[string]any, error) {
	ephemeral, _ := thread["ephemeral"].(bool)
	if thread["sandbox"] != "read-only" || thread["approvalPolicy"] != "never" || !ephemeral {
		return nil, errors.New("replay requires the existing ephemeral read-only text mode")
	}
	tCopy := make(map[string]any, len(thread))
	for k, v := range thread {
		if k != "cwd" {
			tCopy[k] = v
		}
	}
	turnCopy := make(map[string]any, len(turn))
	for k, v := range turn {
		if k != "threadId" {
			turnCopy[k] = v
		}
	}
	var schemaBytes []byte
	var err error
	if len(bytes.TrimSpace(rawSchema)) > 0 {
		schemaBytes, err = compactOrderedJSON(rawSchema)
	} else if s, ok := turn["outputSchema"]; ok {
		schemaBytes, err = compactJSON(s)
	} else {
		schemaBytes = []byte("null")
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"thread":              tCopy,
		"turn":                turnCopy,
		"schema_order_sha256": sha256Hex(schemaBytes),
	}, nil
}

func writePrivateReplace(path string, value any) error {
	resolved, err := privatePath(path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(resolved), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(resolved), ".shim-tmp-*")
	if err != nil {
		return err
	}
	tmpName := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := f.Chmod(0600); err != nil {
		_ = f.Close()
		return err
	}
	b, err := compactJSON(value)
	if err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(tmpName, resolved); err != nil {
		return err
	}
	cleanup = false
	return nil
}

type shimStateStore struct {
	path   string
	lock   string
	caseID string
}

func newShimStateStore(cfg shimConfig) (*shimStateStore, error) {
	p, err := privatePath(cfg.StateFile)
	if err != nil {
		return nil, err
	}
	return &shimStateStore{
		path:   p,
		lock:   p + ".lock",
		caseID: cfg.CaseID,
	}, nil
}

func (s *shimStateStore) change(action func(*shimState) (any, error)) (any, error) {
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return nil, err
	}
	lf, err := os.OpenFile(s.lock, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	defer lf.Close()
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX); err != nil {
		return nil, err
	}
	defer func() { _ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN) }()

	state := shimState{CaseID: s.caseID, Errors: []shimStateError{}}
	if raw, err := os.ReadFile(s.path); err == nil {
		if err := decodeUseNumber(raw, &state); err != nil {
			return nil, err
		}
		if state.Errors == nil {
			state.Errors = []shimStateError{}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if state.CaseID != s.caseID {
		return nil, errors.New("replay state belongs to another case")
	}
	res, err := action(&state)
	if err != nil {
		return nil, err
	}
	if err := writePrivateReplace(s.path, state); err != nil {
		return nil, err
	}
	return res, nil
}

func (s *shimStateStore) recordError(code string, actual any) {
	_, _ = s.change(func(st *shimState) (any, error) {
		st.Errors = append(st.Errors, shimStateError{Code: code, ActualSHA256: actual})
		return nil, nil
	})
}

func decodeUseNumber(raw []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return dec.Decode(dst)
}

func rpcErrorMsg(id any, message string) map[string]any {
	return map[string]any{
		"id":    id,
		"error": map[string]any{"code": -32090, "message": message},
	}
}

type codexReplayMachine struct {
	cfg      shimConfig
	emit     func(map[string]any) error
	state    *shimStateStore
	records  []shimRecord
	threads  map[string]map[string]any
	sequence int
}

func newCodexReplayMachine(cfg shimConfig, emit func(map[string]any) error) (*codexReplayMachine, error) {
	st, err := newShimStateStore(cfg)
	if err != nil {
		return nil, err
	}
	recPath, err := privatePath(cfg.RecordFile)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(recPath)
	if err != nil {
		return nil, err
	}
	var records []shimRecord
	for _, line := range bytes.Split(raw, []byte{'\n'}) {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			continue
		}
		var rec shimRecord
		if err := decodeUseNumber(trimmed, &rec); err != nil {
			return nil, err
		}
		turnRaw := extractRawField(trimmed, "turn")
		rec.TurnRaw = turnRaw
		rec.SchemaRaw = extractRawField(turnRaw, "outputSchema")
		records = append(records, rec)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Ordinal < records[j].Ordinal })
	for idx, rec := range records {
		ordinal := idx + 1
		if rec.Version != 1 || rec.Ordinal != ordinal {
			return nil, errors.New("recording has an unsupported format or duplicate invocation")
		}
		outHash, err := shimDigest(map[string]any{
			"result": rec.TurnResult,
			"error":  rec.TurnError,
			"events": rec.Events,
		})
		if err != nil || rec.OutputSHA256 != outHash {
			return nil, errors.New("recorded reply fingerprint does not match its content")
		}
		if rec.CaseID != cfg.CaseID || !rec.Complete {
			return nil, errors.New("recording is incomplete or belongs to another case")
		}
		bound, err := shimBinding(rec.Thread, rec.Turn, rec.SchemaRaw)
		if err != nil {
			return nil, err
		}
		inHash, err := shimDigest(bound)
		if err != nil || rec.InputSHA256 != inHash {
			return nil, errors.New("recorded request fingerprint does not match its content")
		}
	}
	return &codexReplayMachine{
		cfg:     cfg,
		emit:    emit,
		state:   st,
		records: records,
		threads: map[string]map[string]any{},
	}, nil
}

func (m *codexReplayMachine) handleRaw(line []byte) error {
	var req map[string]any
	if err := decodeUseNumber(line, &req); err != nil {
		return err
	}
	rawParams := extractRawField(line, "params")
	return m.handle(req, rawParams)
}

func (m *codexReplayMachine) handle(req map[string]any, rawParams json.RawMessage) error {
	method, _ := req["method"].(string)
	id, hasID := req["id"]
	if !hasID {
		if method != "initialized" {
			m.state.recordError("unexpected_notification", nil)
		}
		return nil
	}
	params, _ := req["params"].(map[string]any)
	if params == nil {
		params = map[string]any{}
	}
	switch method {
	case "initialize":
		return m.emit(map[string]any{"id": id, "result": map[string]any{}})
	case "account/read":
		return m.emit(map[string]any{"id": id, "result": map[string]any{"account": map[string]any{"type": "chatgpt"}}})
	case "thread/start":
		if _, err := shimBinding(params, map[string]any{}, nil); err != nil {
			m.state.recordError("unsupported_thread_mode", nil)
			return m.emit(rpcErrorMsg(id, "Recorded replay rejected thread mode"))
		}
		m.sequence++
		tid := "replay-thread-" + strconv.Itoa(m.sequence)
		m.threads[tid] = params
		return m.emit(map[string]any{"id": id, "result": map[string]any{"thread": map[string]any{"id": tid}}})
	case "turn/start":
		tid, _ := params["threadId"].(string)
		thread, ok := m.threads[tid]
		if !ok {
			m.state.recordError("unknown_thread", nil)
			return m.emit(rpcErrorMsg(id, "Recorded replay has no matching thread"))
		}
		rawSchema := extractRawField(rawParams, "outputSchema")
		bound, err := shimBinding(thread, params, rawSchema)
		if err != nil {
			m.state.recordError("unsupported_thread_mode", nil)
			return m.emit(rpcErrorMsg(id, "Recorded replay rejected turn mode"))
		}
		fp, err := shimDigest(bound)
		if err != nil {
			return err
		}
		res, err := m.state.change(func(st *shimState) (any, error) {
			st.Requests++
			idx := st.Cursor
			if idx >= len(m.records) {
				st.Errors = append(st.Errors, shimStateError{Code: "missing_reply", ActualSHA256: fp})
				_ = writePrivateReplace(filepath.Join(filepath.Dir(m.state.path), fmt.Sprintf("codex-unmatched-%d.json", st.Requests)), map[string]any{
					"actual":                bound,
					"expected_input_sha256": nil,
				})
				return nil, nil
			}
			rec := m.records[idx]
			if rec.InputSHA256 != fp {
				st.Errors = append(st.Errors, shimStateError{Code: "input_mismatch", ActualSHA256: fp})
				_ = writePrivateReplace(filepath.Join(filepath.Dir(m.state.path), fmt.Sprintf("codex-unmatched-%d.json", st.Requests)), map[string]any{
					"actual":                bound,
					"expected_input_sha256": rec.InputSHA256,
					"recorded_ordinal":      rec.Ordinal,
				})
				return nil, nil
			}
			st.Cursor++
			st.Completed++
			return &rec, nil
		})
		if err != nil {
			return err
		}
		if res == nil {
			return m.emit(rpcErrorMsg(id, "Recorded replay has no matching reply"))
		}
		rec := res.(*shimRecord)
		if rec.TurnError != nil {
			return m.emit(map[string]any{"id": id, "error": rec.TurnError})
		}
		turnID := "replay-turn-" + strconv.Itoa(m.sequence)
		result := map[string]any{}
		for k, v := range rec.TurnResult {
			result[k] = v
		}
		turnObj := map[string]any{}
		if prevTurn, ok := result["turn"].(map[string]any); ok {
			for k, v := range prevTurn {
				turnObj[k] = v
			}
		}
		turnObj["id"] = turnID
		result["turn"] = turnObj
		if err := m.emit(map[string]any{"id": id, "result": result}); err != nil {
			return err
		}
		for _, ev := range rec.Events {
			evCopy := deepCopyMap(ev)
			if ep, ok := evCopy["params"].(map[string]any); ok {
				ep["threadId"] = tid
				if _, has := ep["turnId"]; has {
					ep["turnId"] = turnID
				}
				if tMap, ok := ep["turn"].(map[string]any); ok {
					if _, has := tMap["id"]; has {
						tMap["id"] = turnID
					}
				}
			}
			if err := m.emit(evCopy); err != nil {
				return err
			}
		}
		return nil
	case "thread/archive":
		tid, _ := params["threadId"].(string)
		delete(m.threads, tid)
		return m.emit(map[string]any{"id": id, "result": map[string]any{}})
	default:
		m.state.recordError("unexpected_rpc_method", nil)
		return m.emit(rpcErrorMsg(id, "Recorded replay rejected RPC method"))
	}
}

func deepCopyMap(m map[string]any) map[string]any {
	b, _ := compactJSON(m)
	var out map[string]any
	_ = decodeUseNumber(b, &out)
	return out
}
