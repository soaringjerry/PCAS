package activity

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestObserveDiarySelectsOneProvenDispatch(t *testing.T) {
	a := memory.Ref{ID: memory.NewID(), Kind: memory.ClaimKind, Version: 2}
	b := memory.Ref{ID: memory.NewID(), Kind: memory.ClaimKind, Version: 5}
	one := `[{"tool":"self_read_diary","round":2,"count":1}]`
	for _, tc := range []struct {
		name, traces string
		reads        [][]memory.Ref
		want         []memory.Ref
	}{
		{"ordered", `[{"tool":"self_read_diary","round":1,"count":1},{"tool":"search","round":2},{"tool":"self_read_diary","round":2,"count":2}]`, [][]memory.Ref{{a}, nil, {b, a}}, []memory.Ref{b, a}},
		{"empty", `[{"tool":"self_read_diary","round":2}]`, [][]memory.Ref{{}}, []memory.Ref{}},
		{"missing", one, nil, nil},
		{"wrong length", one, [][]memory.Ref{{a}, nil}, nil},
		{"missing receipt", one, [][]memory.Ref{nil}, nil},
		{"wrong count", one, [][]memory.Ref{{a, b}}, nil},
		{"wrong kind", one, [][]memory.Ref{{{ID: a.ID, Kind: memory.SourceKind, Version: 2}}}, nil},
		{"unknown version", one, [][]memory.Ref{{{ID: a.ID, Kind: memory.ClaimKind}}}, nil},
		{"duplicate ID", `[{"tool":"self_read_diary","round":2,"count":2}]`, [][]memory.Ref{{a, a}}, nil},
		{"ambiguous", `[{"tool":"self_read_diary","round":2,"count":1},{"tool":"self_read_diary","round":2,"count":1}]`, [][]memory.Ref{{a}, {b}}, nil},
		{"wrong round", `[{"tool":"self_read_diary","round":1,"count":1}]`, [][]memory.Ref{{a}}, nil},
		{"failed", `[{"tool":"self_read_diary","round":2,"count":1,"error":"failed"}]`, [][]memory.Ref{{a}}, nil},
		{"unrelated", `[{"tool":"search","origin":"system_self","round":2,"count":1}]`, [][]memory.Ref{{a}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload, err := json.Marshal(tc.reads)
			if err != nil {
				t.Fatal(err)
			}
			got, err := ReplayDiaryRefs(2, []byte(tc.traces), payload)
			if tc.want == nil {
				if !errors.Is(err, memory.ErrNotFound) || got != nil {
					t.Fatalf("ambiguous read accepted: %v", err)
				}
			} else if err != nil || got == nil || !slices.Equal(tc.want, got) {
				t.Fatal("unexpected diary receipt", err)
			}
		})
	}
}
