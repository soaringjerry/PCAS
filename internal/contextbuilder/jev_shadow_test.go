package contextbuilder

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestJEVShadowAgreementUsesSetsAndKeepsPrivateTextOut(t *testing.T) {
	primary := JEVTrace{Keep: []string{"M1", "M2", "S1"}, Open: []string{"M2", "M1"}}
	other := JEVTrace{Query: "private question", Reason: "private output", Keep: []string{"M2", "M1", "S2"}, Open: []string{"M1", "M2"}, DurationMS: 17}
	primary.Shadow = primary.CompareShadow("local", "adapter", other)
	got := primary.Shadow
	if math.Abs(got.KeepOverlapPct-50) > 0.001 || !got.OpenMatch || got.DurationMS != 17 || got.Fallback != "" {
		t.Fatal(got)
	}
	b, err := json.Marshal(primary)
	if err != nil || strings.Contains(string(b), "private") || !strings.Contains(string(b), `"keepOverlapPct":50`) || strings.Contains(primary.Prompt(), "shadow") {
		t.Fatal(err, string(b))
	}
	empty := JEVTrace{}
	if c := empty.CompareShadow("local", "adapter", empty); c.KeepOverlapPct != 100 || !c.OpenMatch {
		t.Fatal(c)
	}
	other.Fallback = "timeout"
	if c := primary.CompareShadow("local", "adapter", other); c.KeepOverlapPct != 0 || c.OpenMatch || c.Fallback != "timeout" {
		t.Fatal(c)
	}
}

func TestLocalJEVRejectsInventedOrRepeatedLabels(t *testing.T) {
	for _, raw := range []string{`{"keep":["M1","M1"],"open":[],"reason":"why"}`, `{"keep":["S2"],"open":[],"reason":"why"}`, `{"keep":[],"open":["M1"],"reason":"why"}`} {
		trace := JEVTrace{Candidates: []JEVCandidate{{ID: "M1"}}}
		trace.DecideLocal(raw)
		if trace.Fallback != "invalid_output" || len(trace.Keep)+len(trace.Open)+len(trace.Dropped) != 0 {
			t.Fatal(trace)
		}
	}
}
