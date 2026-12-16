package orders

import (
	"strings"
	"testing"
)

func TestOrderShowsFailedAnswerAndIgnoresReplacedAttempts(t *testing.T) {
	raw := RawData{Turns: []RawTurn{{ID: "turn"}}, Calls: []RawCall{{ExecutionID: "turn", Stage: "reader:jev", Outcome: "failed", RecoveryState: "replaced", ErrorCode: "soft_timeout_fallback"}}}
	if got := BuildOrders(raw, Filter{}); got.Summary.FailedOrders != 0 || got.Orders[0].Status != "delivered" {
		t.Fatal(got)
	}
	raw.Turns[0].CaptureErrorCode = "output_truncated_length"
	raw.Turns[0].CaptureErrorReason = "模型思考触达上限"
	raw.Calls = append(raw.Calls, RawCall{ExecutionID: "turn", Stage: "answer", Function: "secretary", Model: "fixture", Outcome: "failed", ErrorCode: "model_call_failed", ErrorDetail: "finish_reason=length"})
	got := BuildOrders(raw, Filter{}).Orders[0]
	if got.Status != "failed" || got.ErrorCode != "output_truncated_length" || got.Summary != got.ErrorDetail || !strings.Contains(got.Summary, "finish_reason=length") || !strings.Contains(got.Summary, "模型思考触达上限") || strings.Contains(got.Summary, "soft_timeout") {
		t.Fatal(got)
	}
}

func TestFailedRunAndCaptureAlwaysHaveSummaries(t *testing.T) {
	raw := RawData{Runs: []RawRun{{ID: "run", Status: "failed"}}, Turns: []RawTurn{{ID: "turn", CaptureErrorCode: "timeout", CaptureReceiptText: "已记下原话"}}}
	got := BuildOrders(raw, Filter{})
	if got.Summary.FailedOrders != 2 {
		t.Fatal(got)
	}
	for _, order := range got.Orders {
		if order.ErrorCode == "" || order.Summary == "" || order.ErrorDetail == "" {
			t.Fatal(order)
		}
	}
}
