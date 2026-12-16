package settings

import (
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/soaringjerry/PCAS/internal/interpretation/aliasscan"
	"github.com/soaringjerry/PCAS/internal/interpretation/comparison"
	"github.com/soaringjerry/PCAS/internal/interpretation/organize"
	"github.com/soaringjerry/PCAS/internal/workspace/butler"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
	"github.com/soaringjerry/PCAS/internal/workspace/persona"
	"github.com/soaringjerry/PCAS/internal/workspace/projecthandover"
)

// BackgroundLimit applies the optional dollar ceiling, which covers all jobs. Routine maintenance also
// yields the last fifth of the daily allowance to interactive work.
func BackgroundLimit(stage string, daily float64) float64 {
	limit, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv("PCAS_DAILY_BACKGROUND_BUDGET_USD")), 64)
	if err != nil || limit <= 0 || math.IsNaN(limit) || math.IsInf(limit, 0) {
		limit = math.Inf(1)
	}
	switch stage {
	case butler.Stage, comparison.Stage, organize.Stage, aliasscan.Stage, projecthandover.Stage, graphintel.WeaveStage, graphintel.DetectiveStage, persona.Stage:
		if daily > 0 {
			limit = min(limit, daily*0.8)
		}
	}
	return limit
}
