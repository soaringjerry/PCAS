package modelcall

import "github.com/soaringjerry/PCAS/internal/diagnostics"

func SanitizeErrorDetail(raw string) string {
	return diagnostics.Sanitize(raw, 240)
}
