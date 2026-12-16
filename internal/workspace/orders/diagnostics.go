package orders

import (
	"strings"

	"github.com/soaringjerry/PCAS/internal/diagnostics"
)

func failedCall(outcome, recovery string) bool {
	return recovery != "replaced" && (outcome == "failed" || outcome == "unknown")
}

func (o *Order) diagnose(code, reason, receipt string) {
	if o.Status != "failed" {
		return
	}
	var primary *LogisticsHop
	for i := range o.Hops {
		h := &o.Hops[i]
		if failedCall(h.Outcome, h.RecoveryState) && (primary == nil || h.Stage == "answer" || primary.Stage != "answer") {
			primary = h
		}
	}
	parts := []string{}
	if primary != nil {
		for _, value := range []string{primary.Label, primary.Model, primary.ErrorCode, primary.ErrorDetail} {
			if value != "" && (len(parts) == 0 || parts[len(parts)-1] != value) {
				parts = append(parts, value)
			}
		}
		if code == "" {
			code = primary.ErrorCode
		}
	}
	if code == "" {
		code = "model_call_failed"
	}
	if reason == "" {
		reason = receipt
	}
	if reason != "" {
		parts = append(parts, reason)
	}
	if len(parts) == 0 {
		parts = append(parts, code)
	}
	o.ErrorCode = diagnostics.Sanitize(code, 80)
	o.ErrorDetail = diagnostics.Sanitize("处理失败 · "+strings.Join(parts, " · "), 400)
	if o.Summary == "" {
		o.Summary = o.ErrorDetail
	}
}
