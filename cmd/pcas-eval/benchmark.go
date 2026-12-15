package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/soaringjerry/PCAS/cmd/pcas-eval/bench"
	"github.com/soaringjerry/PCAS/cmd/pcas-eval/evalfile"
	"github.com/soaringjerry/PCAS/internal/ai"
)

func distinctList(value string, allowed []string) ([]string, error) {
	names := strings.Split(value, ",")
	for i, v := range names {
		names[i] = strings.TrimSpace(v)
		if names[i] == "" || slices.Contains(names[:i], names[i]) || allowed != nil && !slices.Contains(allowed, names[i]) {
			return nil, fmt.Errorf("empty, duplicate or unsupported selection %q", v)
		}
	}
	return names, nil
}

const benchmarkDecision = "bench-decision"

func benchmarkDecisionProvider(model string, prices bench.Prices) (ai.Provider, bool) {
	switch model {
	case ai.DefaultDecisionModel, "typesafe/jev-1.13", "perplexity/pplx-decider-v1.3:free",
		"perplexity/pplx-decider-v1.2", "google/gemini-decision-1", "openai/gpt-6-luna-decisions",
		"liquid/d1-ultra", "liquid/d1.3-ultra", "liquid/d1.2", "microsoft/microsoft-decision-1.1":
	default:
		return ai.Provider{}, false
	}
	price, ok := prices[model]
	if !ok {
		price.Input = ai.DefaultDecisionInputPrice
	}
	p := ai.Provider{ID: benchmarkDecision, Name: model, Model: model, Protocol: ai.DecisionProtocol,
		BaseURL: ai.DefaultOpenRouterBaseURL, KeyEnv: "OPENROUTER_API_KEY", InputPerMillion: price.Input}
	if strings.HasSuffix(model, ":free") {
		p.InputPerMillion, p.CostMode = 0, "free"
	}
	return p, true
}

func runBenchmark(args []string) error {
	f := flag.NewFlagSet("pcas-eval benchmark", flag.ContinueOnError)
	data := f.String("dataset", "", "LongMemEval_S/M or LoCoMo JSON path")
	n := f.Int("sample", 0, "balanced question count, 0 selects all")
	seed := f.Int64("seed", 42, "sampling seed")
	k := f.Int("top-k", 6, "number of raw excerpts")
	workers := f.Int("concurrency", 2, "concurrent contexts or model calls")
	modelList := f.String("models", "gpt-4o-mini", "comma-separated answer models")
	armList := f.String("arms", strings.Join(bench.Arms, ","), "comma-separated memory arms")
	judge := f.String("judge", "gpt-4o-mini", "scoring model")
	reader := f.String("reader", "gpt-4o-mini", "preparation and JEV model, or an OpenRouter decision model for JEV only")
	preparationReader := f.String("preparation-reader", "gpt-4o-mini", "template text model when --reader selects OpenRouter Decisions")
	vector := f.String("embedding", "text-embedding-3-small", "index and query embedding model")
	rates := f.String("prices", "{}", "JSON map of model to {input,output} USD per million tokens")
	dsn := f.String("template-dsn", "", "local disposable pcas_eval_* PostgreSQL URI")
	prepare := f.Bool("prepare-template", false, "ingest and seal an empty database, then exit")
	timeout := f.Duration("prepare-timeout", 48*time.Hour, "deadline including product deferrals")
	export := f.String("batch-export", "", "write answers or, with --batch-import, judge requests")
	input := f.String("batch-import", "", "answer or judge responses JSONL")
	out := f.String("out", "/tmp/pcas-benchmark", "private report and batch state prefix")
	holdout := f.String("holdout-from", "", "benchmark JSON report for the tuning sample")
	tuned := f.String("tune-ids", "", "file or comma-separated question IDs used for tuning")
	record := f.Bool("record-jev", false, "export reviewed evidence from public benchmark data for judge-filtered harvest")
	validate := f.Bool("validate", false, "parse and sample only")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || *workers < 1 || *k < 1 || *timeout <= 0 || *out == "" || *prepare && (*input != "" || *export != "") {
		return fmt.Errorf("invalid benchmark options")
	}
	if !*validate && !*prepare {
		target := *out + ".json"
		if *export != "" {
			target = *out + "_answers.state.json"
			if *input != "" {
				target = *out + "_judge.state.json"
			}
		}
		if err := evalfile.CheckNew(target); err != nil {
			return err
		}
	}
	if *export != "" {
		if err := evalfile.CheckNew(*export); err != nil {
			return err
		}
	}
	ids, err := bench.TuningIDs(*holdout, *tuned)
	if err != nil {
		return err
	}
	if *input != "" {
		return bench.Resume(*out, *input, *export, ids)
	}
	arms, err := distinctList(*armList, bench.Arms)
	if err != nil {
		return err
	}
	names, err := distinctList(*modelList, nil)
	if err != nil {
		return err
	}
	file, err := os.Open(*data)
	if err != nil {
		return err
	}
	defer file.Close()
	all, err := bench.Read(file)
	if err != nil {
		return err
	}
	qs, err := bench.Sample(all, *n, *seed)
	if err != nil {
		return err
	}
	if len(ids) > 0 {
		selected := map[string]bool{}
		for _, q := range qs {
			selected[q.ID] = true
		}
		if err := bench.ValidateTuning(ids, selected); err != nil {
			return err
		}
	}
	if *validate {
		counts := map[string]int{}
		for _, q := range qs {
			counts[q.Category]++
		}
		fmt.Printf("questions=%d selected=%d categories=%v\n", len(all), len(qs), counts)
		return nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	run := bench.Run{TuneIDs: ids, RecordJEV: *record, Reader: *reader, Embedding: *vector, TopK: *k, Judge: *judge, Batch: *export != "", Seed: *seed}
	if err = json.Unmarshal([]byte(*rates), &run.Prices); err != nil {
		return err
	}
	needDB := *prepare || len(arms) > 1 || arms[0] != bench.Raw
	if needDB {
		if _, _, err = benchmarkAdmin(*dsn); err != nil {
			return err
		}
	}
	online := !run.Batch || needDB
	if online && (os.Getenv("PCAS_EVAL_BASE_URL") == "" || os.Getenv("PCAS_EVAL_API_KEY") == "") {
		return fmt.Errorf("set PCAS_EVAL_BASE_URL and PCAS_EVAL_API_KEY for online calls")
	}
	registry := func() *ai.Registry {
		return &ai.Registry{HTTP: &http.Client{Timeout: 3 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	}
	provider := func(id, name string, embedding bool) ai.Provider {
		price := run.Prices[name]
		return ai.Provider{ID: id, Name: name, Model: name, BaseURL: strings.TrimRight(os.Getenv("PCAS_EVAL_BASE_URL"), "/"), KeyEnv: "PCAS_EVAL_API_KEY", Protocol: "openai", MaxOutput: 4096, Embedding: embedding, InputPerMillion: price.Input, OutputPerMillion: price.Output}
	}
	textReader := *reader
	decision, isDecision := benchmarkDecisionProvider(*reader, run.Prices)
	useDecision := isDecision && !*prepare && slices.Contains(arms, bench.Sieve)
	if isDecision {
		textReader = *preparationReader
		if _, invalid := benchmarkDecisionProvider(textReader, nil); invalid {
			return fmt.Errorf("--preparation-reader requires a text model")
		}
	}
	if useDecision && (os.Getenv(decision.KeyEnv) == "" || decision.InputPerMillion < 0) {
		return fmt.Errorf("OpenRouter Decisions requires OPENROUTER_API_KEY and a nonnegative input price")
	}
	required := []string{}
	if !*prepare {
		required = append(required, names...)
		required = append(required, *judge)
	}
	if needDB {
		required = append(required, *vector, textReader)
	}
	for _, name := range required {
		p, ok := run.Prices[name]
		if !ok || p.Input < 0 || p.Output < 0 || name == "" {
			return fmt.Errorf("supply nonnegative --prices for %q (explicit zeros for free models)", name)
		}
	}
	var snap snapshot
	var copies chan *tierDatabase
	if needDB {
		models := registry()
		models.Config = ai.Configuration{Extraction: benchmarkAgent, Embedding: benchmarkVector, Providers: []ai.Provider{provider(benchmarkAgent, textReader, false), provider(benchmarkVector, *vector, true)}}
		if useDecision {
			models.Config.Providers = append(models.Config.Providers, decision)
		}
		if *prepare {
			work, cancel := context.WithTimeout(ctx, *timeout)
			defer cancel()
			return prepareBenchmark(work, *dsn, qs, models)
		}
		var cleanup func()
		snap, copies, cleanup, err = openBenchmark(ctx, *dsn, qs, min(*workers, len(qs)), models)
		if err != nil {
			return err
		}
		defer cleanup()
	}
	if err = run.Build(ctx, qs, arms, names, *workers, benchmarkRecall(snap, copies, *k)); err != nil {
		return err
	}
	if run.Batch {
		if err = run.Export(*export, false); err != nil {
			return err
		}
		return evalfile.JSON(*out+"_answers.state.json", run)
	}
	models := registry()
	for _, name := range append(slices.Clone(names), *judge) {
		if _, ok := models.Get(name); !ok {
			models.Config.Providers = append(models.Config.Providers, provider(name, name, false))
		}
	}
	if err = run.Live(ctx, models, *workers); err != nil {
		return err
	}
	return run.Report(*out)
}
