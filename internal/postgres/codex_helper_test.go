package postgres

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	pgCodexHelperModeEnv = "PCAS_PG_CODEX_HELPER_MODE"
	pgCodexHelperCfgEnv  = "PCAS_PG_CODEX_HELPER_CFG"
)

func writePostgresCodexHelper(t *testing.T, dir, name, mode string, cfg any) string {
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
	fmt.Fprintf(&b, "export %s=%s\n", pgCodexHelperModeEnv, pgShQuote(mode))
	if cfgPath != "" {
		fmt.Fprintf(&b, "export %s=%s\n", pgCodexHelperCfgEnv, pgShQuote(cfgPath))
	}
	fmt.Fprintf(&b, "exec %s -test.run='^TestCodexHelperProcess$' -- \"$@\"\n", pgShQuote(exe))
	if err := os.WriteFile(scriptPath, []byte(b.String()), 0700); err != nil {
		t.Fatal(err)
	}
	return scriptPath
}

func pgShQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func TestCodexHelperProcess(t *testing.T) {
	mode := os.Getenv(pgCodexHelperModeEnv)
	if mode == "" {
		return
	}
	var err error
	switch mode {
	case "secretary-formats":
		err = runPGSecretaryFormatsHelper(os.Getenv(pgCodexHelperCfgEnv))
	case "secretary-retry":
		err = runPGSecretaryRetryHelper(os.Getenv(pgCodexHelperCfgEnv))
	case "accounting-oracle":
		err = runPGAccountingOracleHelper(os.Getenv(pgCodexHelperCfgEnv))
	default:
		err = fmt.Errorf("unknown postgres codex helper mode %q", mode)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func pgHelperEmit(v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return err
	}
	_, err := os.Stdout.Write(buf.Bytes())
	return err
}

func pgHelperScanRPC(handle func(id json.RawMessage, method string, params json.RawMessage) error) error {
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

func runPGSecretaryFormatsHelper(cfgPath string) error {
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return err
	}
	var cfg struct {
		Due string `json:"due"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return err
	}
	var system string
	var web bool
	return pgHelperScanRPC(func(id json.RawMessage, method string, params json.RawMessage) error {
		out := map[string]any{}
		var replyText string
		switch method {
		case "account/read":
			out["account"] = map[string]any{"type": "chatgpt"}
		case "thread/start":
			var p struct {
				BaseInstructions      string            `json:"baseInstructions"`
				DeveloperInstructions string            `json:"developerInstructions"`
				Config                map[string]string `json:"config"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return err
			}
			system = p.BaseInstructions
			web = p.Config["web_search"] == "live"
			if !strings.Contains(p.DeveloperInstructions, "Follow the output format specified in the base instructions.") {
				return fmt.Errorf("missing developerInstructions contract")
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
			var rawMap map[string]json.RawMessage
			_ = json.Unmarshal(params, &rawMap)
			_, hasSchema := rawMap["outputSchema"]
			prompt := p.Input[0].Text

			switch {
			case strings.Contains(system, "唯一前台声音"):
				if !web || !strings.HasSuffix(prompt, "只输出 JSON 对象。\n") {
					return fmt.Errorf("secretary turn contract violated: web=%v", web)
				}
				var schema struct {
					Properties           map[string]json.RawMessage `json:"properties"`
					Required             []string                   `json:"required"`
					AdditionalProperties *bool                      `json:"additionalProperties"`
				}
				if err := json.Unmarshal(p.OutputSchema, &schema); err != nil {
					return err
				}
				wantProps := map[string]bool{
					"reply": true, "bubbles": true, "used": true, "links": true,
					"show": true, "remember": true, "missingKeyInfo": true,
					"actions": true, "ask": true, "memoryPlan": true,
				}
				if len(schema.Properties) != len(wantProps) || len(schema.Required) != len(wantProps) || schema.AdditionalProperties == nil || *schema.AdditionalProperties {
					return fmt.Errorf("secretary schema mismatch")
				}
				for k := range schema.Properties {
					if !wantProps[k] {
						return fmt.Errorf("unexpected schema prop %q", k)
					}
				}
				for _, r := range schema.Required {
					if !wantProps[r] {
						return fmt.Errorf("unexpected required prop %q", r)
					}
				}
				var actionsSchema struct {
					Items struct {
						AnyOf []struct {
							Properties struct {
								Op struct {
									Enum []string `json:"enum"`
								} `json:"op"`
							} `json:"properties"`
						} `json:"anyOf"`
					} `json:"items"`
				}
				if err := json.Unmarshal(schema.Properties["actions"], &actionsSchema); err != nil {
					return err
				}
				wantOps := map[string]bool{
					"create_task": true, "update": true, "create_idea": true,
					"create_project": true, "add_steps": true, "close_date": true, "delegate": true,
				}
				gotOps := map[string]bool{}
				for _, v := range actionsSchema.Items.AnyOf {
					if len(v.Properties.Op.Enum) > 0 {
						gotOps[v.Properties.Op.Enum[0]] = true
					}
				}
				if len(gotOps) != len(wantOps) {
					return fmt.Errorf("unexpected action ops: %v", gotOps)
				}
				for op := range gotOps {
					if !wantOps[op] {
						return fmt.Errorf("unexpected action op %q", op)
					}
				}
				val := map[string]any{
					"reply": "安排好了。", "bubbles": []any{}, "used": []any{}, "links": []any{}, "show": []any{},
					"remember": false, "missingKeyInfo": false,
					"actions": []any{map[string]any{
						"op": "create_task", "title": "给张三回邮件", "due": cfg.Due,
						"remind": nil, "project": nil, "notes": nil, "owedTo": nil, "waitingFor": nil, "urgent": nil,
					}},
					"ask": nil, "memoryPlan": nil,
				}
				b, _ := json.Marshal(val)
				replyText = string(b)
			case strings.Contains(system, "导办台"):
				if !web || hasSchema {
					return fmt.Errorf("guide turn contract violated")
				}
				b, _ := json.Marshal(map[string]any{"answer": "没有相关记录。", "used": []any{}, "links": []any{}})
				replyText = string(b)
			case strings.Contains(system, "后台深度交付子线程") || strings.Contains(system, "能联网就上网查"):
				if !web || hasSchema {
					return fmt.Errorf("agent turn contract violated")
				}
				if strings.Contains(prompt, "JSON") {
					b, _ := json.Marshal(map[string]any{"draft": "邮件草稿"})
					replyText = string(b)
				} else {
					replyText = "邮件草稿：您好。"
				}
			default:
				if web || hasSchema {
					return fmt.Errorf("offline turn contract violated")
				}
				if strings.Contains(prompt, "JSON") {
					b, _ := json.Marshal(map[string]any{"draft": "邮件草稿"})
					replyText = string(b)
				} else {
					replyText = "邮件草稿：您好。"
				}
			}
			out["turn"] = map[string]any{"id": "turn"}
		}
		if err := pgHelperEmit(map[string]any{"id": id, "result": out}); err != nil {
			return err
		}
		if method == "turn/start" {
			if err := pgHelperEmit(map[string]any{
				"method": "item/completed",
				"params": map[string]any{"threadId": "thread", "item": map[string]any{"type": "agentMessage", "text": replyText}},
			}); err != nil {
				return err
			}
			return pgHelperEmit(map[string]any{
				"method": "turn/completed",
				"params": map[string]any{"threadId": "thread", "turn": map[string]any{"status": "completed"}},
			})
		}
		return nil
	})
}

func runPGSecretaryRetryHelper(cfgPath string) error {
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return err
	}
	var cfg struct {
		Failures int    `json:"failures"`
		Gate     int    `json:"gate"`
		Category string `json:"category"`
		Dir      string `json:"dir"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return err
	}
	type recordedCall struct {
		Thread json.RawMessage `json:"thread"`
		Input  json.RawMessage `json:"input"`
		Schema json.RawMessage `json:"schema"`
	}
	var calls []recordedCall
	threads := map[string]json.RawMessage{}
	sequence := 0
	return pgHelperScanRPC(func(id json.RawMessage, method string, params json.RawMessage) error {
		out := map[string]any{}
		var threadID, turnID string
		switch method {
		case "account/read":
			out["account"] = map[string]any{"type": "chatgpt"}
		case "thread/start":
			sequence++
			threadID = fmt.Sprintf("thread-%d", sequence)
			threads[threadID] = append(json.RawMessage(nil), params...)
			out["thread"] = map[string]any{"id": threadID}
		case "turn/start":
			var p struct {
				ThreadID     string          `json:"threadId"`
				Input        json.RawMessage `json:"input"`
				OutputSchema json.RawMessage `json:"outputSchema"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return err
			}
			threadID = p.ThreadID
			turnID = fmt.Sprintf("turn-%d", len(calls)+1)
			calls = append(calls, recordedCall{
				Thread: threads[threadID],
				Input:  p.Input,
				Schema: p.OutputSchema,
			})
			b, err := json.Marshal(calls)
			if err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(cfg.Dir, "calls.json"), b, 0600); err != nil {
				return err
			}
			out["turn"] = map[string]any{"id": turnID}
		}
		if err := pgHelperEmit(map[string]any{"id": id, "result": out}); err != nil {
			return err
		}
		if method == "turn/start" {
			if cfg.Gate == len(calls) {
				_ = os.WriteFile(filepath.Join(cfg.Dir, "started"), []byte("yes"), 0600)
				for {
					if _, err := os.Stat(filepath.Join(cfg.Dir, "release")); err == nil {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			if cfg.Failures < 0 || len(calls) <= cfg.Failures {
				errObj := map[string]any{
					"codexErrorInfo":    cfg.Category,
					"message":           "model-private secret-token",
					"additionalDetails": "private-prompt",
				}
				return pgHelperEmit(map[string]any{
					"method": "turn/completed",
					"params": map[string]any{
						"threadId": threadID,
						"turn":     map[string]any{"id": turnID, "status": "failed", "error": errObj},
					},
				})
			}
			textBytes, _ := json.Marshal(map[string]any{
				"reply": "安排好了。", "used": []any{}, "links": []any{}, "show": []any{},
				"remember": false, "actions": []any{map[string]any{"op": "create_task", "title": "Q5虚构事项"}}, "ask": nil,
			})
			if err := pgHelperEmit(map[string]any{
				"method": "item/completed",
				"params": map[string]any{"threadId": threadID, "item": map[string]any{"type": "agentMessage", "text": string(textBytes)}},
			}); err != nil {
				return err
			}
			return pgHelperEmit(map[string]any{
				"method": "turn/completed",
				"params": map[string]any{"threadId": threadID, "turn": map[string]any{"id": turnID, "status": "completed"}},
			})
		}
		return nil
	})
}

func runPGAccountingOracleHelper(cfgPath string) error {
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return err
	}
	var cfg struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return err
	}
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	threads := map[string]string{}
	sequence := 0
	return pgHelperScanRPC(func(id json.RawMessage, method string, params json.RawMessage) error {
		out := map[string]any{}
		var threadID, turnID, prompt string
		switch method {
		case "account/read":
			out["account"] = map[string]any{"type": "chatgpt"}
		case "thread/start":
			var p struct {
				BaseInstructions string `json:"baseInstructions"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return err
			}
			sequence++
			threadID = fmt.Sprintf("fictitious-thread-%d", sequence)
			threads[threadID] = p.BaseInstructions
			out["thread"] = map[string]any{"id": threadID}
		case "turn/start":
			var p struct {
				ThreadID string                  `json:"threadId"`
				Input    []struct{ Text string } `json:"input"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return err
			}
			threadID = p.ThreadID
			turnID = fmt.Sprintf("fictitious-turn-%d", sequence)
			prompt = p.Input[0].Text
			out["turn"] = map[string]any{"id": turnID}
		}
		if err := pgHelperEmit(map[string]any{"id": id, "result": out}); err != nil {
			return err
		}
		if method == "turn/start" {
			reqBytes, err := json.Marshal(map[string]string{
				"system": threads[threadID],
				"prompt": prompt,
			})
			if err != nil {
				return err
			}
			resp, err := client.Post(cfg.URL, "application/json", bytes.NewReader(reqBytes))
			if err != nil {
				return err
			}
			var result struct {
				Text string `json:"text"`
			}
			decErr := json.NewDecoder(resp.Body).Decode(&result)
			_ = resp.Body.Close()
			if decErr != nil {
				return decErr
			}
			if err := pgHelperEmit(map[string]any{
				"method": "item/completed",
				"params": map[string]any{"threadId": threadID, "item": map[string]any{"type": "agentMessage", "text": result.Text}},
			}); err != nil {
				return err
			}
			return pgHelperEmit(map[string]any{
				"method": "turn/completed",
				"params": map[string]any{"threadId": threadID, "turn": map[string]any{"id": turnID, "status": "completed"}},
			})
		}
		return nil
	})
}
