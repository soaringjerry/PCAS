package organize

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
)

// applyStore is an in-memory ApplyUnit; log records each write.
type applyStore struct {
	stale     map[memory.ID]bool
	withdrawn int
	removed   int
	log       []string
}

func (s *applyStore) Current(_ context.Context, ref memory.Ref, _ int) (bool, error) {
	return !s.stale[ref.ID], nil
}
func (s *applyStore) Groups(_ context.Context, items map[int]Item, _ []Group, current map[int]bool) (map[int][]Group, error) {
	out := map[int][]Group{}
	for n := range current {
		out[n] = items[n].Groups
	}
	return out, nil
}
func (s *applyStore) Defer(_ context.Context, id memory.ID) error {
	s.log = append(s.log, "defer "+string(id))
	return nil
}
func (s *applyStore) Count(_ context.Context, outcome, reason string, n int) error {
	s.log = append(s.log, fmt.Sprintf("%s %s %d", outcome, reason, n))
	return nil
}
func (s *applyStore) Label(_ context.Context, ref memory.Ref, category string, _ *bool) error {
	s.log = append(s.log, "label "+string(ref.ID)+" "+category)
	return nil
}
func (s *applyStore) SetLayer(_ context.Context, ref memory.Ref, layer string) error {
	s.log = append(s.log, "layer "+string(ref.ID)+" "+layer)
	return nil
}
func (s *applyStore) RetireNoise(_ context.Context, ref memory.Ref, reason string, _ int) (bool, error) {
	s.log = append(s.log, "retire "+string(ref.ID)+" "+reason)
	return true, nil
}
func (s *applyStore) SetGroups(context.Context, memory.Ref, []Group) error { return nil }
func (s *applyStore) Dates(context.Context, Memory, []Deadline, string) (int, error) {
	return s.withdrawn, nil
}
func (s *applyStore) Requirement(_ context.Context, ref memory.Ref, rule, _ bool, _ string) (int, error) {
	if rule {
		s.log = append(s.log, "rule "+string(ref.ID))
	}
	return s.removed, nil
}
func (s *applyStore) Organized(_ context.Context, id memory.ID, _ int) error {
	s.log = append(s.log, "organized "+string(id))
	return nil
}
func (s *applyStore) Finish(context.Context) error { s.log = append(s.log, "finish"); return nil }

func TestABatchLabelsCurrentStatementsAndDefersTheOnesWithoutAnAnswer(t *testing.T) {
	s := &applyStore{stale: map[memory.ID]bool{"c": true}, removed: 1}
	result := Result{Version: 3, Memories: []Memory{{N: 1, Ref: memory.Ref{ID: "a"}}, {N: 2, Ref: memory.Ref{ID: "b"}}, {N: 3, Ref: memory.Ref{ID: "c"}}},
		Items: map[int]Item{1: {Category: "taste"}, 3: {Category: "rule"}}}
	applied, err := Apply(context.Background(), s, result)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"label a taste", "layer a semantic", "success reorganize_requirements_withdrawn 1", "organized a", "defer b", "failure organize_invalid_output 1", "finish"}
	if !reflect.DeepEqual(s.log, want) || len(applied.Deferred) != 1 || applied.Deferred[0] != "b" {
		t.Fatalf("%q %v", s.log, applied)
	}
}

func TestHygieneRetiresUnprotectedNoiseAndShieldsProtectedMemories(t *testing.T) {
	s := &applyStore{stale: map[memory.ID]bool{}}
	tr := true
	result := Result{
		Version: 4,
		Memories: []Memory{
			{N: 1, Ref: memory.Ref{ID: "noise"}, Protected: false},
			{N: 2, Ref: memory.Ref{ID: "shielded"}, Protected: true},
			{N: 3, Ref: memory.Ref{ID: "refnote"}, Protected: false},
		},
		Items: map[int]Item{
			1: {Category: "other_person", Durable: &tr, MemoryLayer: "episodic", Hygiene: "noise_third_party"},
			2: {Category: "other_person", Durable: &tr, MemoryLayer: "semantic", Hygiene: "noise_third_party"},
			3: {Category: "unknown", Durable: &tr, MemoryLayer: "reference", Hygiene: "keep"},
		},
	}
	if _, err := Apply(context.Background(), s, result); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"label noise other_person", "layer noise episodic", "retire noise noise_third_party", "success organize_hygiene_retired 1", "organized noise",
		"label shielded other_person", "layer shielded semantic", "organized shielded",
		"label refnote unknown", "layer refnote reference", "organized refnote",
		"finish",
	}
	if !reflect.DeepEqual(s.log, want) {
		t.Fatalf("got %q\nwant %q", s.log, want)
	}
}
