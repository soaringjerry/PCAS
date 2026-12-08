package workspace

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"
	"time"
)

func TestBuildKnowledgeRepoZipExportsTopicsDeduplicatesFilenamesAndQuotesYAML(t *testing.T) {
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	bundle := KnowledgeExportBundle{
		ExportedAt: now.Format(time.RFC3339),
		Tree: KnowledgeTree{
			Stats: KnowledgeStats{TotalMemories: 3, TopicCount: 2},
			People: []KnowledgeTreeEntry{
				{Key: "entity:p1", Kind: "person", Name: "Alice:Lead", Count: 1},
				{Key: "entity:p2", Kind: "person", Name: "Alice/Lead", Count: 1},
			},
			Topics: []KnowledgeTreeEntry{
				{Key: "entity:t1", Kind: "topic", Name: "Distributed Systems", Count: 1},
			},
		},
		NodeMemories: map[string][]KnowledgeMemoryItem{
			"entity:p1": {{ID: "m1", Text: "Likes concise specs", MemoryLayer: "semantic", ExpressedAt: now.Format(time.RFC3339)}},
			"entity:p2": {{ID: "m2", Text: "Reviews PRs on Friday", MemoryLayer: "semantic", ExpressedAt: now.Format(time.RFC3339)}},
			"entity:t1": {{ID: "m3", Text: "Raft consensus notes", MemoryLayer: "reference", ExpressedAt: now.Format(time.RFC3339)}},
		},
	}

	raw, err := ExportKnowledgeZip(bundle)
	if err != nil {
		t.Fatalf("ExportKnowledgeZip failed: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("open zip failed: %v", err)
	}
	files := map[string]string{}
	for _, f := range zr.File {
		if _, dup := files[f.Name]; dup {
			t.Fatalf("duplicate zip entry %q", f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s: %v", f.Name, err)
		}
		data, _ := io.ReadAll(rc)
		_ = rc.Close()
		files[f.Name] = string(data)
	}

	if _, ok := files["pcas-knowledge-repo/topics/Distributed Systems.md"]; !ok {
		t.Fatalf("expected pcas-knowledge-repo/topics/Distributed Systems.md in zip, got keys: %v", keysOf(files))
	}
	if !strings.Contains(files["pcas-knowledge-repo/README.md"], "topics/") {
		t.Fatalf("expected README.md to document topics/, got:\n%s", files["pcas-knowledge-repo/README.md"])
	}
	peopleCount := 0
	for name, body := range files {
		if strings.HasPrefix(name, "pcas-knowledge-repo/people/") {
			peopleCount++
			if strings.Contains(body, "title: Alice:Lead\n") {
				t.Fatalf("expected colon-containing YAML title to be quoted in %s:\n%s", name, body)
			}
		}
	}
	if peopleCount != 2 {
		t.Fatalf("expected 2 deduplicated people markdown files, got %d", peopleCount)
	}
}

func TestComputeOntologyMetricsScoresConnectedGraphHigherThanOrphaned(t *testing.T) {
	clean := ComputeOntologyMetrics(
		map[string]OntologyMetricNode{
			"e1": {ID: "e1", Name: "COMP3121", LowName: "comp3121", Kind: "project", ClaimCount: 4, Degree: 2},
			"e2": {ID: "e2", Name: "Alice", LowName: "alice", Kind: "person", ClaimCount: 3, Degree: 2},
		},
		map[string]string{"e1": "e2"},
	)
	messy := ComputeOntologyMetrics(
		map[string]OntologyMetricNode{
			"e1": {ID: "e1", Name: "A1", LowName: "a1", Kind: "project", ClaimCount: 3, Degree: 0},
			"e2": {ID: "e2", Name: "Alice", LowName: "alice", Kind: "person", ClaimCount: 2, Degree: 0},
			"e3": {ID: "e3", Name: "Alice", LowName: "alice", Kind: "topic", ClaimCount: 2, Degree: 0},
		},
		map[string]string{},
	)
	if clean.Score <= messy.Score {
		t.Fatalf("expected clean score (%d) > messy score (%d)", clean.Score, messy.Score)
	}
	if messy.CrossTypeDuplicates != 1 || messy.GenericLabels != 1 {
		t.Fatalf("unexpected messy metrics: %+v", messy)
	}
}

func keysOf(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
