package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
)

const replayTestHelperModeEnv = "PCAS_REPLAY_TEST_HELPER_MODE"

func writeReplayHelperScript(t *testing.T, dir, name, mode string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nexport " + replayTestHelperModeEnv + "='" + mode + "'\nexec '" + strings.ReplaceAll(exe, "'", `'\''`) + "' -test.run='^TestReplayHelperProcess$' -- \"$@\"\n"
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReplayHelperProcess(t *testing.T) {
	mode := os.Getenv(replayTestHelperModeEnv)
	if mode == "" {
		return
	}
	// Strip test flags up to "--" so childArgs matches real binary invocation.
	var childArgs []string
	for i, arg := range os.Args {
		if arg == "--" {
			childArgs = os.Args[i+1:]
			break
		}
	}
	switch mode {
	case "codex-shim":
		if err := runCodexShimCLI(childArgs); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	case "fictional-provider":
		if err := runFictionalProviderHelper(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	case "compare-cli":
		code, err := runCompareCLI(childArgs)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(code)
	case "identity-cli":
		code, err := runIdentityCLI(childArgs)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(code)
	default:
		fmt.Fprintf(os.Stderr, "unknown helper mode %q\n", mode)
		os.Exit(1)
	}
}

func runFictionalProviderHelper() error {
	emit := func(v any) error {
		b, err := compactJSON(v)
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(append(b, '\n'))
		return err
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	for scanner.Scan() {
		var r struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params map[string]any  `json:"params"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &r); err != nil {
			return err
		}
		if len(r.ID) == 0 {
			continue
		}
		var result any = map[string]any{}
		switch r.Method {
		case "account/read":
			result = map[string]any{"account": map[string]any{"type": "chatgpt"}}
		case "thread/start":
			result = map[string]any{"thread": map[string]any{"id": "fictional-thread"}}
		case "turn/start":
			result = map[string]any{"turn": map[string]any{"id": "fictional-turn"}}
		}
		if err := emit(map[string]any{"id": r.ID, "result": result}); err != nil {
			return err
		}
		if r.Method == "turn/start" {
			tid, _ := r.Params["threadId"].(string)
			if err := emit(map[string]any{
				"method": "thread/tokenUsage/updated",
				"params": map[string]any{
					"threadId": tid, "turnId": "fictional-turn",
					"tokenUsage": map[string]any{"total": map[string]any{"inputTokens": 123, "outputTokens": 45}},
				},
			}); err != nil {
				return err
			}
			if err := emit(map[string]any{
				"method": "item/completed",
				"params": map[string]any{
					"threadId": tid, "turnId": "fictional-turn",
					"item": map[string]any{"type": "agentMessage", "text": `{"answer":"fictional"}`},
				},
			}); err != nil {
				return err
			}
			if err := emit(map[string]any{
				"method": "turn/completed",
				"params": map[string]any{
					"threadId": tid,
					"turn":     map[string]any{"id": "fictional-turn", "status": "completed"},
				},
			}); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

func TestCodexAdapterRecordsAndReplaysExactReplyAndUsage(t *testing.T) {
	root := t.TempDir()
	fake := writeReplayHelperScript(t, root, "fictional-provider", "fictional-provider")
	shim := writeReplayHelperScript(t, root, "codex-shim", "codex-shim")
	cassette := filepath.Join(root, "codex.jsonl")
	var results []ai.Result
	for _, mode := range []string{"record", "replay"} {
		home := filepath.Join(root, mode)
		if err := os.Mkdir(home, 0700); err != nil {
			t.Fatal(err)
		}
		cfg := map[string]any{"mode": mode, "case_id": "fictional", "record_file": cassette, "state_file": filepath.Join(home, "state.json"), "call_limit": 1}
		if mode == "record" {
			cfg["real_binary"] = fake
		} else {
			if err := os.Remove(fake); err != nil {
				t.Fatal(err)
			}
		}
		if err := writePrivate(filepath.Join(home, ".pcas-replay.json"), cfg); err != nil {
			t.Fatal(err)
		}
		c, err := ai.NewCodex(shim, home)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Close)
		registry := &ai.Registry{Codex: c, Config: ai.Configuration{Providers: []ai.Provider{{ID: "fictional", Name: "Fictional", Protocol: "codex", Model: "fictional", MaxOutput: 100, InputPerMillion: 1, OutputPerMillion: 2}}}}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		got, err := registry.GenerateSchema(ctx, "fictional", "Fictional instruction", "Fictional input", json.RawMessage(`{"type":"object","properties":{"answer":{"type":"string"}},"required":["answer"],"additionalProperties":false}`))
		cancel()
		c.Close()
		if err != nil {
			t.Fatal(mode, err)
		}
		results = append(results, got)
		var state captureState
		if err := readPrivate(filepath.Join(home, "state.json"), &state); err != nil {
			t.Fatal(err)
		}
		if state.Completed != 1 || len(state.Errors) != 0 || mode == "replay" && state.LiveProviderStarts != 0 {
			t.Fatal(mode, state)
		}
	}
	if results[0].Text != results[1].Text || results[1].InputTokens != 123 || results[1].OutputTokens != 45 || results[0].Cost != results[1].Cost {
		t.Fatal("adapter reply or usage differs", results)
	}
}
