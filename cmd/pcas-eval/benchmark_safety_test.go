package main

import (
	"os"
	"testing"
)

func TestBenchmarkAcceptsOnlyLocalDedicatedTemplateURIs(t *testing.T) {
	for _, bad := range []string{"postgres://localhost/pcas", "postgres://online.example/pcas_eval_test", "postgres://127.0.0.1/pcas_eval_a?host=remote", "postgres://localhost/pcas_eval_x?dbname=production", "postgres://localhost/pcas_eval_a?search_path=public", "postgres://localhost,remote/pcas_eval_x", "postgres://localhost/postgres", "dbname=pcas_eval_test", "postgres://localhost/pcas_eval_x?options=x"} {
		if _, _, err := benchmarkAdmin(bad); err == nil {
			t.Errorf("unsafe DSN %s accepted", bad)
		}
	}
	for _, local := range []string{"postgresql://user@127.0.0.1:1234/pcas_eval_t?sslmode=disable", "postgres://localhost/pcas_eval_test", "postgres://[::1]/pcas_eval_test"} {
		cfg, name, err := benchmarkAdmin(local)
		if err != nil || cfg.Database != "postgres" || name == "postgres" {
			t.Fatal(local, err)
		}
	}
}

func TestValidationReadsOnlyDataset(t *testing.T) {
	file := t.TempDir() + "/questions.json"
	if err := os.WriteFile(file, []byte(`[{"question_id":"1","question_type":"multi-session","question":"who","answer":"a","question_date":"2023-05-03","haystack_dates":["2023-05-01"],"haystack_sessions":[[{"role":"user","content":"hi"}]]}]`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runBenchmark([]string{"--dataset", file, "--validate", "--sample", "1"}); err != nil {
		t.Fatal(err)
	}
}
