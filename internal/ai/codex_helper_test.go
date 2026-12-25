package ai

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	codexHelperModeEnv = "PCAS_CODEX_HELPER_MODE"
	codexHelperCfgEnv  = "PCAS_CODEX_HELPER_CFG"
)

func writeCodexHelperBinary(t *testing.T, dir, name, mode string, cfg any) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var cfgPath string
	if cfg != nil {
		raw, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		cfgPath = filepath.Join(dir, name+".cfg.json")
		if err := os.WriteFile(cfgPath, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	scriptPath := filepath.Join(dir, name)
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	fmt.Fprintf(&b, "export %s=%s\n", codexHelperModeEnv, shQuote(mode))
	if cfgPath != "" {
		fmt.Fprintf(&b, "export %s=%s\n", codexHelperCfgEnv, shQuote(cfgPath))
	}
	fmt.Fprintf(&b, "exec %s -test.run='^TestCodexHelperProcess$' -- \"$@\"\n", shQuote(exe))
	if err := os.WriteFile(scriptPath, []byte(b.String()), 0700); err != nil {
		t.Fatal(err)
	}
	return scriptPath
}

func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func TestCodexHelperProcess(t *testing.T) {
	mode := os.Getenv(codexHelperModeEnv)
	if mode == "" {
		return
	}
	var err error
	switch mode {
	case "failure-diagnostics":
		err = runCodexFailureDiagnosticsHelper(os.Getenv(codexHelperCfgEnv))
	case "process-wrapper":
		err = runCodexProcessWrapperHelper()
	case "process-server":
		err = runCodexProcessServerHelper()
	case "process-leaf":
		time.Sleep(120 * time.Second)
	case "generation-mode":
		err = runCodexGenerationModeHelper()
	case "managed-protocol":
		err = runCodexManagedProtocolHelper()
	case "quota-guard":
		err = runCodexQuotaGuardHelper()
	case "pid-reuse":
		err = runCodexPIDReuseHelper()
	case "vision-rpc":
		err = runCodexVisionRPCHelper()
	default:
		err = fmt.Errorf("unknown helper mode %q", mode)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func helperEmit(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(append(raw, '\n'))
	return err
}

func helperScanRPC(handle func(id json.RawMessage, method string, params json.RawMessage) error) error {
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	for scanner.Scan() {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
			return err
		}
		if len(msg.ID) == 0 {
			continue
		}
		if err := handle(msg.ID, msg.Method, msg.Params); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func runCodexFailureDiagnosticsHelper(cfgPath string) error {
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return err
	}
	var cfg struct {
		Error        json.RawMessage `json:"error"`
		RPC          int             `json:"rpc"`
		Notification bool            `json:"notification"`
		Recovers     bool            `json:"recovers"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return err
	}
	var errObj map[string]any
	if err := json.Unmarshal(cfg.Error, &errObj); err != nil {
		return err
	}
	return helperScanRPC(func(id json.RawMessage, method string, _ json.RawMessage) error {
		out := map[string]any{}
		switch method {
		case "account/read":
			out["account"] = map[string]any{"type": "chatgpt"}
		case "thread/start":
			out["thread"] = map[string]any{"id": "thread"}
		case "turn/start":
			if cfg.RPC != 0 {
				return helperEmit(map[string]any{
					"id": id,
					"error": map[string]any{
						"code":    cfg.RPC,
						"message": errObj["message"],
						"data":    cfg.Error,
					},
				})
			}
			out["turn"] = map[string]any{"id": "turn"}
		}
		if err := helperEmit(map[string]any{"id": id, "result": out}); err != nil {
			return err
		}
		if method == "turn/start" {
			if err := helperEmit(map[string]any{
				"method": "error",
				"params": map[string]any{
					"threadId":  "unrelated",
					"turnId":    "turn",
					"error":     map[string]any{"codexErrorInfo": "private-unrelated"},
					"willRetry": false,
				},
			}); err != nil {
				return err
			}
			if err := helperEmit(map[string]any{
				"method": "error",
				"params": map[string]any{
					"threadId":  "thread",
					"turnId":    "turn",
					"error":     cfg.Error,
					"willRetry": cfg.Recovers,
				},
			}); err != nil {
				return err
			}
			turn := map[string]any{"id": "turn", "status": "failed"}
			if !cfg.Notification {
				turn["error"] = cfg.Error
			}
			if cfg.Recovers {
				turn = map[string]any{"id": "turn", "status": "completed"}
				if err := helperEmit(map[string]any{
					"method": "item/completed",
					"params": map[string]any{
						"threadId": "thread",
						"item":     map[string]any{"type": "agentMessage", "text": "success"},
					},
				}); err != nil {
					return err
				}
			}
			return helperEmit(map[string]any{
				"method": "turn/completed",
				"params": map[string]any{"threadId": "thread", "turn": turn},
			})
		}
		return nil
	})
}

func runCodexProcessWrapperHelper() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "-test.run=^TestCodexHelperProcess$")
	cmd.Env = replaceEnv(os.Environ(), codexHelperModeEnv, "process-server")
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func runCodexProcessServerHelper() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	home := os.Getenv("CODEX_HOME")
	leaf := exec.Command(exe, "-test.run=^TestCodexHelperProcess$")
	leaf.Env = replaceEnv(os.Environ(), codexHelperModeEnv, "process-leaf")
	if err := leaf.Start(); err != nil {
		return err
	}
	pids := fmt.Sprintf("%d %d %d", os.Getppid(), os.Getpid(), leaf.Process.Pid)
	if err := os.WriteFile(filepath.Join(home, "pids"), []byte(pids), 0600); err != nil {
		return err
	}
	return helperScanRPC(func(id json.RawMessage, method string, params json.RawMessage) error {
		out := map[string]any{}
		switch method {
		case "account/read":
			out["account"] = map[string]any{"type": "chatgpt"}
		case "thread/start":
			out["thread"] = map[string]any{"id": "thread"}
		case "turn/start":
			out["turn"] = map[string]any{"id": "turn"}
		}
		if err := helperEmit(map[string]any{"id": id, "result": out}); err != nil {
			return err
		}
		if method == "turn/start" {
			var p struct {
				Input []struct {
					Text string `json:"text"`
				} `json:"input"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return err
			}
			if len(p.Input) > 0 && p.Input[0].Text == "hang" {
				return os.WriteFile(filepath.Join(home, "started"), []byte("yes"), 0600)
			}
			if err := helperEmit(map[string]any{
				"method": "item/completed",
				"params": map[string]any{"threadId": "thread", "item": map[string]any{"type": "agentMessage", "text": "ready"}},
			}); err != nil {
				return err
			}
			return helperEmit(map[string]any{
				"method": "turn/completed",
				"params": map[string]any{"threadId": "thread", "turn": map[string]any{"status": "completed"}},
			})
		}
		return nil
	})
}

func replaceEnv(env []string, key, val string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, prefix) {
			out = append(out, kv)
		}
	}
	return append(out, prefix+val)
}

func jsonObjectKeyOrder(raw json.RawMessage) ([]string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, fmt.Errorf("expected JSON object")
	}
	var keys []string
	for dec.More() {
		kTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := kTok.(string)
		if !ok {
			return nil, fmt.Errorf("expected string key")
		}
		keys = append(keys, key)
		var discard json.RawMessage
		if err := dec.Decode(&discard); err != nil {
			return nil, err
		}
	}
	return keys, nil
}

func runCodexGenerationModeHelper() error {
	web := false
	return helperScanRPC(func(id json.RawMessage, method string, params json.RawMessage) error {
		out := map[string]any{}
		switch method {
		case "account/read":
			out["account"] = map[string]any{"type": "chatgpt"}
		case "thread/start":
			var p struct {
				Model  string            `json:"model"`
				Config map[string]string `json:"config"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return err
			}
			if p.Model != "selected-model" {
				return fmt.Errorf("unexpected model %q", p.Model)
			}
			var rawMap map[string]json.RawMessage
			_ = json.Unmarshal(params, &rawMap)
			_, hasConfig := rawMap["config"]
			web = len(p.Config) == 1 && p.Config["web_search"] == "live"
			if !web && hasConfig {
				return fmt.Errorf("unexpected config %v", p.Config)
			}
			out["thread"] = map[string]any{"id": "thread"}
		case "turn/start":
			var p struct {
				Input        []struct{ Text string } `json:"input"`
				OutputSchema json.RawMessage         `json:"outputSchema"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return err
			}
			name := p.Input[0].Text
			if web != (name == "search") {
				return fmt.Errorf("web=%v for prompt=%q", web, name)
			}
			if name != "ordinary" {
				var schema struct {
					Properties json.RawMessage `json:"properties"`
					Required   []string        `json:"required"`
				}
				if err := json.Unmarshal(p.OutputSchema, &schema); err != nil {
					return err
				}
				keys, err := jsonObjectKeyOrder(schema.Properties)
				if err != nil {
					return err
				}
				if !reflect.DeepEqual(keys, []string{"z", "a"}) || !reflect.DeepEqual(schema.Required, []string{"z", "a"}) {
					return fmt.Errorf("schema order lost: keys=%v required=%v", keys, schema.Required)
				}
			} else if len(p.OutputSchema) != 0 {
				return fmt.Errorf("unexpected outputSchema on ordinary turn")
			}
			out["turn"] = map[string]any{"id": "turn"}
		}
		if err := helperEmit(map[string]any{"id": id, "result": out}); err != nil {
			return err
		}
		if method == "turn/start" {
			if web {
				if err := helperEmit(map[string]any{
					"method": "item/completed",
					"params": map[string]any{"threadId": "thread", "item": map[string]any{"type": "webSearch", "id": "search", "query": "Fictitious public query."}},
				}); err != nil {
					return err
				}
			}
			if err := helperEmit(map[string]any{
				"method": "item/completed",
				"params": map[string]any{"threadId": "thread", "item": map[string]any{"type": "agentMessage", "text": "Fictitious reply."}},
			}); err != nil {
				return err
			}
			return helperEmit(map[string]any{
				"method": "turn/completed",
				"params": map[string]any{"threadId": "thread", "turn": map[string]any{"status": "completed"}},
			})
		}
		return nil
	})
}

func runCodexManagedProtocolHelper() error {
	if _, exists := os.LookupEnv("PCAS_TEST_SECRET"); exists {
		return fmt.Errorf("PCAS_TEST_SECRET leaked into codex environment")
	}
	web := false
	return helperScanRPC(func(id json.RawMessage, method string, params json.RawMessage) error {
		out := map[string]any{}
		switch method {
		case "account/read":
			out["account"] = map[string]any{"type": "chatgpt", "email": "test@example.invalid", "planType": "plus"}
		case "account/login/start":
			var p struct {
				Type string `json:"type"`
			}
			if err := json.Unmarshal(params, &p); err != nil || p.Type != "chatgptDeviceCode" {
				return fmt.Errorf("unexpected login start params: %s", string(params))
			}
			out = map[string]any{
				"type":            "chatgptDeviceCode",
				"loginId":         "login",
				"verificationUrl": "https://auth.openai.com/codex/device",
				"userCode":        "TEST-123",
			}
		case "thread/start":
			var p struct {
				Ephemeral             bool              `json:"ephemeral"`
				Sandbox               string            `json:"sandbox"`
				ApprovalPolicy        string            `json:"approvalPolicy"`
				BaseInstructions      string            `json:"baseInstructions"`
				DeveloperInstructions string            `json:"developerInstructions"`
				Config                map[string]string `json:"config"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return err
			}
			if !p.Ephemeral || p.Sandbox != "read-only" || p.ApprovalPolicy != "never" || p.BaseInstructions != "system" {
				return fmt.Errorf("invalid thread/start isolation: %+v", p)
			}
			if !strings.Contains(p.DeveloperInstructions, "Follow the output format specified in the base instructions.") ||
				strings.Contains(strings.ToLower(p.DeveloperInstructions), "answer with text") ||
				!strings.Contains(p.DeveloperInstructions, "Do not use") ||
				!strings.Contains(p.DeveloperInstructions, "inspect local files") {
				return fmt.Errorf("invalid developerInstructions: %q", p.DeveloperInstructions)
			}
			var rawMap map[string]json.RawMessage
			_ = json.Unmarshal(params, &rawMap)
			_, hasConfig := rawMap["config"]
			web = len(p.Config) == 1 && p.Config["web_search"] == "live"
			if !web && hasConfig {
				return fmt.Errorf("unexpected thread config")
			}
			if web && !strings.Contains(p.DeveloperInstructions, "never put names, numbers or other private details") {
				return fmt.Errorf("missing web privacy instruction")
			}
			out["thread"] = map[string]any{"id": "thread-1"}
		case "turn/start":
			var p struct {
				Input        []struct{ Text string } `json:"input"`
				OutputSchema map[string]any          `json:"outputSchema"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return err
			}
			var rawMap map[string]json.RawMessage
			_ = json.Unmarshal(params, &rawMap)
			_, hasSchema := rawMap["outputSchema"]
			if p.Input[0].Text == "structured" {
				want := map[string]any{
					"type":                 "object",
					"properties":           map[string]any{"reply": map[string]any{"type": "string"}},
					"required":             []any{"reply"},
					"additionalProperties": false,
				}
				if !reflect.DeepEqual(p.OutputSchema, want) {
					return fmt.Errorf("unexpected outputSchema: %#v", p.OutputSchema)
				}
			} else if hasSchema {
				return fmt.Errorf("unexpected outputSchema on non-structured turn")
			}
			out["turn"] = map[string]any{"id": "turn-1"}
		}
		if err := helperEmit(map[string]any{"id": id, "result": out}); err != nil {
			return err
		}
		if method == "turn/start" {
			if err := helperEmit(map[string]any{
				"method": "item/completed",
				"params": map[string]any{"threadId": "unrelated", "item": map[string]any{"type": "agentMessage", "text": "SHOULD_NOT_LEAK"}},
			}); err != nil {
				return err
			}
			if web {
				if err := helperEmit(map[string]any{
					"method": "item/completed",
					"params": map[string]any{"threadId": "thread-1", "item": map[string]any{"type": "webSearch", "id": "s1", "query": "上海 天气"}},
				}); err != nil {
					return err
				}
			}
			if err := helperEmit(map[string]any{
				"method": "item/completed",
				"params": map[string]any{"threadId": "thread-1", "item": map[string]any{"type": "agentMessage", "text": "订阅结果"}},
			}); err != nil {
				return err
			}
			return helperEmit(map[string]any{
				"method": "turn/completed",
				"params": map[string]any{"threadId": "thread-1", "turn": map[string]any{"status": "completed"}},
			})
		}
		return nil
	})
}

func runCodexQuotaGuardHelper() error {
	qfile := filepath.Join(os.Getenv("CODEX_HOME"), "quota.json")
	return helperScanRPC(func(id json.RawMessage, method string, _ json.RawMessage) error {
		var out any = map[string]any{}
		switch method {
		case "account/read":
			out = map[string]any{"account": map[string]any{"type": "chatgpt"}}
		case "account/rateLimits/read":
			raw, err := os.ReadFile(qfile)
			if err != nil {
				return err
			}
			out = json.RawMessage(raw)
		}
		return helperEmit(map[string]any{"id": id, "result": out})
	})
}

func runCodexPIDReuseHelper() error {
	pid := strconv.Itoa(os.Getpid())
	return helperScanRPC(func(id json.RawMessage, method string, _ json.RawMessage) error {
		out := map[string]any{}
		switch method {
		case "account/read":
			out["account"] = map[string]any{"type": "chatgpt"}
		case "thread/start":
			out["thread"] = map[string]any{"id": "t1"}
		case "turn/start":
			out["turn"] = map[string]any{"id": "turn1"}
		}
		if err := helperEmit(map[string]any{"id": id, "result": out}); err != nil {
			return err
		}
		if method == "turn/start" {
			if err := helperEmit(map[string]any{
				"method": "item/completed",
				"params": map[string]any{"threadId": "t1", "item": map[string]any{"type": "agentMessage", "text": "pid:" + pid}},
			}); err != nil {
				return err
			}
			return helperEmit(map[string]any{
				"method": "turn/completed",
				"params": map[string]any{"threadId": "t1", "turn": map[string]any{"id": "turn1", "status": "completed"}},
			})
		}
		return nil
	})
}

func runCodexVisionRPCHelper() error {
	return helperScanRPC(func(id json.RawMessage, method string, params json.RawMessage) error {
		out := map[string]any{}
		switch method {
		case "account/read":
			out["account"] = map[string]any{"type": "chatgpt"}
		case "thread/start":
			var p struct {
				Ephemeral      bool   `json:"ephemeral"`
				Sandbox        string `json:"sandbox"`
				ApprovalPolicy string `json:"approvalPolicy"`
			}
			if err := json.Unmarshal(params, &p); err != nil || !p.Ephemeral || p.Sandbox != "read-only" || p.ApprovalPolicy != "never" {
				return fmt.Errorf("invalid vision thread/start: %s", string(params))
			}
			out["thread"] = map[string]any{"id": "thread"}
		case "turn/start":
			var p struct {
				Input []map[string]string `json:"input"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return err
			}
			want := []map[string]string{
				{"type": "text", "text": "read this"},
				{"type": "image", "url": "data:image/png;base64,c3ludGhldGljIGltYWdl"},
			}
			if !reflect.DeepEqual(p.Input, want) {
				return fmt.Errorf("unexpected vision input: %#v", p.Input)
			}
			out["turn"] = map[string]any{"id": "turn"}
		}
		if err := helperEmit(map[string]any{"id": id, "result": out}); err != nil {
			return err
		}
		if method == "turn/start" {
			if err := helperEmit(map[string]any{
				"method": "item/completed",
				"params": map[string]any{"threadId": "thread", "item": map[string]any{"type": "agentMessage", "text": "notice"}},
			}); err != nil {
				return err
			}
			return helperEmit(map[string]any{
				"method": "turn/completed",
				"params": map[string]any{"threadId": "thread", "turn": map[string]any{"status": "completed"}},
			})
		}
		return nil
	})
}

var _ = io.EOF
