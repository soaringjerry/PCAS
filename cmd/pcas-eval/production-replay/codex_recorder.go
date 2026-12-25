package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

type pendingRPC struct {
	Method string
	Params map[string]any
}

type codexRecorder struct {
	cfg        shimConfig
	state      *shimStateStore
	recordFile string
	mu         sync.Mutex
	pending    map[string]pendingRPC
	threads    map[string]*shimRecord
}

func newCodexRecorder(cfg shimConfig) (*codexRecorder, error) {
	st, err := newShimStateStore(cfg)
	if err != nil {
		return nil, err
	}
	rp, err := privatePath(cfg.RecordFile)
	if err != nil {
		return nil, err
	}
	return &codexRecorder{
		cfg:        cfg,
		state:      st,
		recordFile: rp,
		pending:    map[string]pendingRPC{},
		threads:    map[string]*shimRecord{},
	}, nil
}

func (r *codexRecorder) onRequest(req map[string]any, rawParams json.RawMessage) (bool, error) {
	method, _ := req["method"].(string)
	params, _ := req["params"].(map[string]any)
	if params == nil {
		params = map[string]any{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if method == "thread/start" {
		if _, err := shimBinding(params, map[string]any{}, nil); err != nil {
			return false, err
		}
	}
	if method == "turn/start" {
		tid, _ := params["threadId"].(string)
		rec, ok := r.threads[tid]
		if !ok {
			return false, errors.New("recording received an unknown thread")
		}
		res, err := r.state.change(func(st *shimState) (any, error) {
			st.Requests++
			if len(st.Errors) > 0 {
				st.Suppressed++
				st.Errors = append(st.Errors, shimStateError{Code: "capture_previously_failed"})
				return nil, nil
			}
			if st.Requests > r.cfg.CallLimit {
				st.Suppressed++
				st.Errors = append(st.Errors, shimStateError{Code: "capture_call_limit"})
				return nil, nil
			}
			return st.Requests, nil
		})
		if err != nil {
			return false, err
		}
		if res == nil {
			return false, nil
		}
		rec.Turn = params
		rec.TurnRaw = rawParams
		rec.SchemaRaw = extractRawField(rawParams, "outputSchema")
		rec.Ordinal = res.(int)
	}
	if id, hasID := req["id"]; hasID && (method == "thread/start" || method == "turn/start") {
		idKey, err := compactJSON(id)
		if err != nil {
			return false, err
		}
		r.pending[string(idKey)] = pendingRPC{Method: method, Params: params}
	}
	return true, nil
}

func (r *codexRecorder) onResponse(resp map[string]any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var pend pendingRPC
	var hasPend bool
	if id, hasID := resp["id"]; hasID {
		if idKey, err := compactJSON(id); err == nil {
			pend, hasPend = r.pending[string(idKey)]
			delete(r.pending, string(idKey))
		}
	}
	if hasPend && pend.Method == "thread/start" {
		if resp["error"] != nil {
			r.state.recordError("thread_start_failed", nil)
			return nil
		}
		resMap, _ := resp["result"].(map[string]any)
		threadMap, _ := resMap["thread"].(map[string]any)
		tid, _ := threadMap["id"].(string)
		if tid == "" {
			r.state.recordError("thread_identity_missing", nil)
			return nil
		}
		r.threads[tid] = &shimRecord{
			Version: 1,
			CaseID:  r.cfg.CaseID,
			Thread:  pend.Params,
			Events:  []map[string]any{},
		}
	} else if hasPend && pend.Method == "turn/start" {
		tid, _ := pend.Params["threadId"].(string)
		if rec := r.threads[tid]; rec != nil {
			rec.TurnResult, _ = resp["result"].(map[string]any)
			rec.TurnError, _ = resp["error"].(map[string]any)
			if rec.TurnError != nil {
				return r.finishLocked(rec, true)
			}
		}
	}
	if method, _ := resp["method"].(string); method != "" {
		if params, ok := resp["params"].(map[string]any); ok {
			tid, _ := params["threadId"].(string)
			if rec := r.threads[tid]; rec != nil && rec.Turn != nil && !rec.Complete {
				rec.Events = append(rec.Events, resp)
				if method == "turn/completed" {
					return r.finishLocked(rec, true)
				}
			}
		}
	}
	return nil
}

func (r *codexRecorder) finishLocked(rec *shimRecord, complete bool) error {
	if rec.Complete {
		return nil
	}
	rec.Complete = complete
	bound, err := shimBinding(rec.Thread, rec.Turn, rec.SchemaRaw)
	if err != nil {
		return err
	}
	rec.InputSHA256, err = shimDigest(bound)
	if err != nil {
		return err
	}
	rec.OutputSHA256, err = shimDigest(map[string]any{
		"result": rec.TurnResult,
		"error":  rec.TurnError,
		"events": rec.Events,
	})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.recordFile), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(r.recordFile, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }()

	// Preserve raw outputSchema key order inside the persisted turn object when available.
	outObj := map[string]any{
		"version":       rec.Version,
		"ordinal":       rec.Ordinal,
		"case_id":       rec.CaseID,
		"complete":      rec.Complete,
		"thread":        rec.Thread,
		"turn":          rec.Turn,
		"turn_result":   rec.TurnResult,
		"turn_error":    rec.TurnError,
		"events":        rec.Events,
		"input_sha256":  rec.InputSHA256,
		"output_sha256": rec.OutputSHA256,
	}
	if len(bytes.TrimSpace(rec.TurnRaw)) > 0 {
		outObj["turn"] = rec.TurnRaw
	}
	line, err := compactJSON(outObj)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if complete {
		_, err = r.state.change(func(st *shimState) (any, error) {
			st.Completed++
			return nil, nil
		})
		return err
	}
	r.state.recordError("capture_incomplete", nil)
	return nil
}

func (r *codexRecorder) close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var firstErr error
	for _, rec := range r.threads {
		if rec.Turn != nil && !rec.Complete {
			if err := r.finishLocked(rec, false); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

func readBoundedFrame(br *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		frag, isPrefix, err := br.ReadLine()
		if err != nil {
			if errors.Is(err, io.EOF) && len(line) > 0 {
				return line, nil
			}
			return nil, err
		}
		line = append(line, frag...)
		if len(line) > maxReplayFrameBytes {
			return nil, errors.New("RPC frame exceeds the existing adapter limit")
		}
		if !isPrefix {
			return line, nil
		}
	}
}

func runCodexShimConfig(cfg shimConfig, in io.Reader, out io.Writer, childArgs []string) error {
	if (cfg.Mode != "record" && cfg.Mode != "replay") || cfg.CaseID == "" {
		return errors.New("invalid replay configuration")
	}
	if _, err := privatePath(cfg.RecordFile); err != nil {
		return err
	}
	if _, err := privatePath(cfg.StateFile); err != nil {
		return err
	}
	var outMu sync.Mutex
	emit := func(msg map[string]any) error {
		b, err := compactJSON(msg)
		if err != nil {
			return err
		}
		outMu.Lock()
		defer outMu.Unlock()
		_, err = out.Write(append(b, '\n'))
		return err
	}
	if cfg.Mode == "replay" {
		if cfg.RealBinary != "" {
			return errors.New("offline replay cannot configure a live binary")
		}
		machine, err := newCodexReplayMachine(cfg, emit)
		if err != nil {
			return err
		}
		br := bufio.NewReaderSize(in, 64<<10)
		for {
			line, err := readBoundedFrame(br)
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			if len(bytes.TrimSpace(line)) == 0 {
				continue
			}
			if err := machine.handleRaw(line); err != nil {
				return err
			}
		}
	}
	if cfg.RealBinary == "" || cfg.CallLimit < 1 {
		return errors.New("capture requires an explicit binary and positive call allowance")
	}
	rec, err := newCodexRecorder(cfg)
	if err != nil {
		return err
	}
	cmd := exec.Command(cfg.RealBinary, childArgs...)
	cmd.Stderr = io.Discard
	childIn, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	childOut, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if _, err := rec.state.change(func(st *shimState) (any, error) {
		st.LiveProviderStarts++
		return nil, nil
	}); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}

	reqErrCh := make(chan error, 1)
	go func() {
		defer childIn.Close()
		br := bufio.NewReaderSize(in, 64<<10)
		for {
			line, err := readBoundedFrame(br)
			if errors.Is(err, io.EOF) {
				reqErrCh <- nil
				return
			}
			if err != nil {
				rec.state.recordError("capture_request_transport_failed", nil)
				_ = cmd.Process.Signal(syscall.SIGTERM)
				reqErrCh <- err
				return
			}
			if len(bytes.TrimSpace(line)) == 0 {
				continue
			}
			var req map[string]any
			if err := decodeUseNumber(line, &req); err != nil {
				rec.state.recordError("capture_request_transport_failed", nil)
				_ = cmd.Process.Signal(syscall.SIGTERM)
				reqErrCh <- err
				return
			}
			ok, err := rec.onRequest(req, extractRawField(line, "params"))
			if err != nil {
				rec.state.recordError("capture_request_transport_failed", nil)
				_ = cmd.Process.Signal(syscall.SIGTERM)
				reqErrCh <- err
				return
			}
			if !ok {
				_ = emit(rpcErrorMsg(req["id"], "Recording call allowance exhausted"))
				continue
			}
			if _, err := childIn.Write(append(line, '\n')); err != nil {
				rec.state.recordError("capture_request_transport_failed", nil)
				_ = cmd.Process.Signal(syscall.SIGTERM)
				reqErrCh <- err
				return
			}
		}
	}()

	var respErr error
	brOut := bufio.NewReaderSize(childOut, 64<<10)
	for {
		line, err := readBoundedFrame(brOut)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			respErr = err
			break
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var resp map[string]any
		if err := decodeUseNumber(line, &resp); err != nil {
			respErr = err
			break
		}
		if err := rec.onResponse(resp); err != nil {
			respErr = err
			break
		}
		outMu.Lock()
		_, wErr := out.Write(append(line, '\n'))
		outMu.Unlock()
		if wErr != nil {
			respErr = wErr
			break
		}
	}
	_ = cmd.Process.Signal(syscall.SIGTERM)
	waitErr := cmd.Wait()
	closeErr := rec.close()
	reqErr := <-reqErrCh
	if reqErr != nil {
		return errors.New("capture request transport failed")
	}
	if respErr != nil {
		return respErr
	}
	if closeErr != nil {
		return closeErr
	}
	return waitErr
}

func runCodexShimCLI(childArgs []string) error {
	homeEnv := strings.TrimSpace(os.Getenv("CODEX_HOME"))
	if homeEnv == "" {
		return errors.New("CODEX_HOME required")
	}
	home, err := privatePath(homeEnv)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(filepath.Join(home, ".pcas-replay.json"))
	if err != nil {
		return err
	}
	var cfg shimConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return err
	}
	if err := runCodexShimConfig(cfg, os.Stdin, os.Stdout, childArgs); err != nil {
		if st, stErr := newShimStateStore(cfg); stErr == nil {
			st.recordError("shim_failed", nil)
		}
		return errors.New("foundation_model_transport_failed; inspect private state")
	}
	return nil
}
