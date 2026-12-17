package versioning

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSelfStateHistoryShowsMoodAndIgnoresFreezeTime(t *testing.T) {
	if !SelfState.Valid() {
		t.Fatal("self_state is missing from object history")
	}
	a := RenderSnapshot(SelfState, json.RawMessage(`{"mood":"calm","bucketFrozenAt":"2026-01-01T06:00:00Z"}`))
	b := RenderSnapshot(SelfState, json.RawMessage(`{"mood":"calm","bucketFrozenAt":"2026-01-01T12:00:00Z"}`))
	if !strings.Contains(a, "calm") || a != b {
		t.Fatalf("unexpected card diff %q / %q", a, b)
	}
}
