package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

type liveCheckConfig struct {
	opsConfig
	ExpectedRevision string
	DeputyPoll       time.Duration
	DeputyTimeout    time.Duration
}

func runLiveCheckCLI(ctx context.Context, args []string) error {
	cfg := liveCheckConfig{
		opsConfig:     defaultConfig(),
		DeputyPoll:    1 * time.Second,
		DeputyTimeout: 240 * time.Second,
	}
	cfg.HTTPClient = &http.Client{Timeout: 180 * time.Second}
	fs := flag.NewFlagSet("live-check", flag.ContinueOnError)
	addCommonFlags(fs, &cfg.opsConfig)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return errors.New("usage: pcas-ops live-check [flags] [expected-sha]")
	}
	if fs.NArg() == 1 {
		cfg.ExpectedRevision = fs.Arg(0)
	}
	return runLiveCheck(ctx, cfg)
}

func newUUIDv4() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

type liveCallRecord struct {
	Function   string `json:"function"`
	Stage      string `json:"stage"`
	Provider   string `json:"provider"`
	Outcome    string `json:"outcome"`
	Accounting string `json:"accounting"`
	Error      string `json:"error"`
	Recovery   string `json:"recovery"`
	Fallback   bool   `json:"fallback"`
	Schema     string `json:"schema"`
}

type liveReceipt struct {
	Op     string `json:"op"`
	Status string `json:"status"`
	Text   string `json:"text"`
}

type liveRunRow struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

func runLiveCheck(ctx context.Context, cfg liveCheckConfig) error {
	inspected, err := cfg.inspectContainers(ctx, "pcas-api-1")
	if err != nil {
		return err
	}
	if len(inspected) == 0 {
		return errors.New("pcas-api-1 not found")
	}
	env := parseEnvSlice(inspected[0].Config.Env)
	owner := env["PCAS_OWNER_ID"]
	token := env["PCAS_API_TOKEN"]
	if !isValidUUID(owner) || token == "" {
		return errors.New("live container missing valid PCAS_OWNER_ID or PCAS_API_TOKEN")
	}
	revision, err := parseReleaseRevision(inspected[0].Config.Image)
	if err != nil {
		return err
	}
	if cfg.ExpectedRevision != "" && revision != cfg.ExpectedRevision {
		return fmt.Errorf("live revision is %s, want %s", revision, cfg.ExpectedRevision)
	}

	countsQuery := fmt.Sprintf(
		"SELECT json_build_object('claims',(SELECT count(*) FROM claims WHERE owner_id='%s'),'sources',(SELECT count(*) FROM sources WHERE owner_id='%s'),'workItems',(SELECT count(*) FROM work_items WHERE owner_id='%s'))",
		owner, owner, owner,
	)
	fetchCounts := func() (map[string]int64, error) {
		var m map[string]int64
		if err := cfg.sqlJSON(ctx, countsQuery, &m); err != nil {
			return nil, fmt.Errorf("live database check failed: %w", err)
		}
		return m, nil
	}

	apiCall := func(method, path string, body any, dst any) error {
		var reqBody io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				return err
			}
			reqBody = bytes.NewReader(raw)
		}
		req, err := http.NewRequestWithContext(ctx, method, cfg.BaseURL+path, reqBody)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := cfg.HTTPClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("HTTP %d on %s: %s", resp.StatusCode, path, tailString(string(raw), 400))
		}
		if dst != nil && len(bytes.TrimSpace(raw)) > 0 {
			return json.Unmarshal(raw, dst)
		}
		return nil
	}

	smokeID, err := newUUIDv4()
	if err != nil {
		return err
	}
	beforeCounts, err := fetchCounts()
	if err != nil {
		return err
	}

	turnsReport := []map[string]any{}
	report := map[string]any{
		"revision": revision,
		"smokeId":  smokeID,
		"before":   beforeCounts,
		"turns":    turnsReport,
	}
	var failures []string

	var modelsResp struct {
		Providers []struct {
			ID        string `json:"id"`
			Protocol  string `json:"protocol"`
			Available bool   `json:"available"`
		} `json:"providers"`
	}
	if err := apiCall(http.MethodGet, "/v1/models", nil, &modelsResp); err != nil {
		return err
	}
	codexReady := false
	for _, p := range modelsResp.Providers {
		if p.ID == "chatgpt" && p.Protocol == "codex" && p.Available {
			codexReady = true
			break
		}
	}
	if !codexReady {
		failures = append(failures, "the default Codex channel is not available")
	}

	prompts := []struct {
		label string
		text  string
	}{
		{"answer", "这是一次部署检查。请只回复“运行正常”，不要修改任何记录。"},
		{"arrangement", "部署检查：帮我建一个待办，标题叫“部署检查待办甲”，截止明天下午三点。"},
		{"change", "部署检查：把“部署检查待办甲”改到后天下午三点。"},
		{"delegation", "部署检查：把“部署检查待办甲”交给副手，拆成三个步骤。"},
	}

	var conversationID string
	var turnErr error
	func() {
		defer func() {
			var cleanupResp any
			if err := apiCall(http.MethodDelete, "/v1/desk/smoke/"+smokeID, nil, &cleanupResp); err != nil {
				report["cleanupError"] = err.Error()
				failures = append(failures, "cleanup failed")
			} else {
				report["cleanup"] = cleanupResp
			}
			afterCounts, err := fetchCounts()
			if err != nil {
				failures = append(failures, "after count query failed")
				return
			}
			report["after"] = afterCounts
			if !equalCountMaps(beforeCounts, afterCounts) {
				failures = append(failures, "record counts differ after cleanup")
			}
		}()

		for _, tc := range prompts {
			reqID, err := newUUIDv4()
			if err != nil {
				turnErr = err
				return
			}
			reqBody := map[string]any{
				"smokeId":   smokeID,
				"requestId": reqID,
				"text":      tc.text,
				"agentId":   "",
			}
			if conversationID != "" {
				reqBody["conversationId"] = conversationID
			}
			started := time.Now()
			var resp struct {
				ConversationID string `json:"conversationId"`
				Notices        any    `json:"notices"`
				Turn           struct {
					Reply    string        `json:"reply"`
					Receipts []liveReceipt `json:"receipts"`
				} `json:"turn"`
			}
			if err := apiCall(http.MethodPost, "/v1/desk/turn", reqBody, &resp); err != nil {
				turnErr = err
				return
			}
			if resp.ConversationID != "" {
				conversationID = resp.ConversationID
			}
			callsQuery := fmt.Sprintf(
				"SELECT coalesce(json_agg(json_build_object('function',function_name,'stage',stage,'provider',provider_id,'outcome',outcome,'accounting',accounting_state,'error',coalesce(error_code,''),'recovery',coalesce(recovery_state,''),'fallback',coalesce((actual_mode->>'unsupportedFallback')::boolean,false),'schema',coalesce(schema_name,'')) ORDER BY created_at),'[]') FROM model_calls WHERE owner_id='%s' AND (execution_id='%s' OR root_execution_id='%s' OR causation_id='%s')",
				owner, reqID, reqID, reqID,
			)
			var calls []liveCallRecord
			if err := cfg.sqlJSON(ctx, callsQuery, &calls); err != nil {
				turnErr = err
				return
			}
			receipts := resp.Turn.Receipts
			if receipts == nil {
				receipts = []liveReceipt{}
			}
			entry := map[string]any{
				"label":    tc.label,
				"seconds":  roundTenth(time.Since(started).Seconds()),
				"reply":    resp.Turn.Reply,
				"receipts": receipts,
				"notices":  resp.Notices,
				"calls":    calls,
			}

			var answers []liveCallRecord
			for _, c := range calls {
				if c.Stage == "answer" {
					answers = append(answers, c)
				}
				if c.Outcome == "prepared" || c.Outcome == "started" || c.Accounting == "pending" || c.Accounting == "failed" {
					failures = append(failures, tc.label+": a call is unfinished")
				}
				if c.Recovery != "replaced" && (c.Outcome == "failed" || c.Outcome == "unknown") {
					errCode := c.Error
					if errCode == "" {
						errCode = "no_error_code"
					}
					failures = append(failures, fmt.Sprintf("%s: %s/%s call %s (%s)", tc.label, c.Function, c.Stage, c.Outcome, errCode))
				}
			}
			if len(answers) != 1 || answers[0].Provider != "chatgpt" || answers[0].Outcome != "returned" || answers[0].Accounting != "settled" || answers[0].Fallback {
				failures = append(failures, tc.label+": the answer call is not one settled Codex call without fallback")
			}
			for _, r := range receipts {
				if r.Status == "failed" {
					failures = append(failures, tc.label+": a receipt failed")
				}
			}
			switch tc.label {
			case "answer":
				trimmed := strings.Trim(strings.TrimSpace(resp.Turn.Reply), "。.!！")
				if trimmed != "运行正常" {
					failures = append(failures, "answer: unexpected reply")
				}
			case "arrangement":
				if !hasReceipt(receipts, func(r liveReceipt) bool { return r.Op == "create_task" }) {
					failures = append(failures, "arrangement: no task was created")
				}
			case "change":
				if !hasReceipt(receipts, func(r liveReceipt) bool {
					return r.Op == "update_task" || r.Op == "reschedule_task" || r.Op == "update" || strings.Contains(r.Op, "task")
				}) {
					failures = append(failures, "change: no task change receipt")
				}
			case "delegation":
				if !hasReceipt(receipts, func(r liveReceipt) bool { return r.Op == "delegate" && r.Status == "done" }) {
					failures = append(failures, "delegation: no run was requested")
				} else {
					runsQuery := fmt.Sprintf(
						"SELECT coalesce(json_agg(json_build_object('id',r.id::text,'status',r.status)),'[]') FROM agent_runs r JOIN desk_smoke_changes c ON (c.owner_id,c.record_id)=(r.owner_id,r.id) WHERE c.owner_id='%s' AND c.smoke_id='%s' AND c.table_name='agent_runs'",
						owner, smokeID,
					)
					poll := cfg.DeputyPoll
					if poll <= 0 {
						poll = time.Second
					}
					deadline := time.Now().Add(cfg.DeputyTimeout)
					var runs []liveRunRow
					for {
						if err := cfg.sqlJSON(ctx, runsQuery, &runs); err != nil {
							turnErr = err
							return
						}
						if len(runs) > 0 && !anyRunActive(runs) {
							break
						}
						if time.Now().After(deadline) {
							break
						}
						select {
						case <-ctx.Done():
							turnErr = ctx.Err()
							return
						case <-time.After(poll):
						}
					}
					statuses := make([]string, len(runs))
					for i, r := range runs {
						statuses[i] = r.Status
					}
					entry["runs"] = statuses
					entry["runSeconds"] = roundTenth(time.Since(started).Seconds())
					if len(runs) != 1 || runs[0].Status != "done" {
						failures = append(failures, "delegation: the run did not finish as done")
					} else {
						depQuery := fmt.Sprintf(
							"SELECT coalesce(json_agg(json_build_object('function',function_name,'stage',stage,'provider',provider_id,'outcome',outcome,'accounting',accounting_state,'error',coalesce(error_code,''),'recovery',coalesce(recovery_state,'')) ORDER BY created_at),'[]') FROM model_calls WHERE owner_id='%s' AND root_execution_id='%s'",
							owner, runs[0].ID,
						)
						var deputy []liveCallRecord
						if err := cfg.sqlJSON(ctx, depQuery, &deputy); err != nil {
							turnErr = err
							return
						}
						entry["deputyCalls"] = deputy
						var depAnswers []liveCallRecord
						for _, c := range deputy {
							if c.Function == "deputy" && c.Stage == "answer" {
								depAnswers = append(depAnswers, c)
							}
							if c.Outcome == "prepared" || c.Outcome == "started" || c.Accounting == "pending" || c.Accounting == "failed" {
								failures = append(failures, "delegation: a deputy call is unfinished")
							}
							if c.Recovery != "replaced" && (c.Outcome == "failed" || c.Outcome == "unknown") {
								errCode := c.Error
								if errCode == "" {
									errCode = "no_error_code"
								}
								failures = append(failures, fmt.Sprintf("delegation: %s/%s call %s (%s)", c.Function, c.Stage, c.Outcome, errCode))
							}
						}
						if len(depAnswers) == 0 {
							failures = append(failures, "delegation: the deputy call is not returned and settled")
						} else {
							for _, a := range depAnswers {
								if a.Outcome != "returned" || a.Accounting != "settled" {
									failures = append(failures, "delegation: the deputy call is not returned and settled")
									break
								}
							}
						}
					}
				}
			}
			turnsReport = append(turnsReport, entry)
			report["turns"] = turnsReport
		}
	}()

	if failures == nil {
		failures = []string{}
	}
	report["failures"] = failures
	_ = writeJSON(cfg.Stdout, report)
	if turnErr != nil {
		return turnErr
	}
	if len(failures) > 0 {
		return fmt.Errorf("live check reported %d failure(s)", len(failures))
	}
	return nil
}

func anyRunActive(runs []liveRunRow) bool {
	for _, r := range runs {
		if r.Status == "queued" || r.Status == "waiting" || r.Status == "running" {
			return true
		}
	}
	return false
}

func hasReceipt(receipts []liveReceipt, pred func(liveReceipt) bool) bool {
	for _, r := range receipts {
		if pred(r) {
			return true
		}
	}
	return false
}

func roundTenth(v float64) float64 {
	return math.Round(v*10) / 10
}
