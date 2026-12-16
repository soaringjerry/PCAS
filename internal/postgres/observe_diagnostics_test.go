package postgres

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/workspace/orders"
)

func TestFailureDiagnosticsReachCaptureOrdersActivityAndTrace(t *testing.T) {
	s, scope := testStore(t), owner()
	secret := "sk-proj-" + strings.Repeat("x", 28)
	secretaryModel(t, s, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		fmt.Fprintf(w, `{"error":{"code":"invalid_argument","message":"invalid parameter %s user@example.org"}}`, secret)
	})
	turn := mustTurn(t, s, scope, turnRequest("synthetic request"))
	if len(turn.Turn.Receipts) != 1 || turn.Turn.Receipts[0].ErrorCode != "http_400" {
		t.Fatal("missing HTTP receipt")
	}
	ctx := t.Context()
	raw, err := s.OrdersData(ctx, scope, 10)
	if err != nil || len(raw.Turns) != 1 || raw.Turns[0].CaptureErrorReason == "" || raw.Turns[0].CaptureReceiptText == "" {
		t.Fatal("missing stored receipt", err)
	}
	order := orders.BuildOrders(raw, orders.Filter{}).Orders[0]
	if order.Status != "failed" || order.Summary == "" || order.ErrorCode != "http_400" || !strings.Contains(order.ErrorDetail, "invalid parameter [REDACTED] [EMAIL]") {
		t.Fatal("missing order diagnostic", order.Status, order.ErrorCode)
	}
	hop := order.Hops[0]
	if hop.ErrorDetail == "" || hop.RecoveryState != "active" {
		t.Fatal("missing hop failure")
	}
	day, err := s.DayActivity(ctx, scope, "", 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	trace, err := s.UsageCallTrace(ctx, scope, hop.UsageID)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := s.ModelCallPayload(ctx, scope, hop.CallID)
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range [][]byte{day, trace, payload} {
		if strings.Contains(string(body), secret) || strings.Contains(string(body), "user@example.org") || !strings.Contains(string(body), "invalid parameter [REDACTED] [EMAIL]") {
			t.Fatal("missing or unsafe diagnostic")
		}
	}
	if strings.Count(string(trace), "invalid parameter") < 2 {
		t.Fatal("missing invocation or chain diagnostic")
	}
}
