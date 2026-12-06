# Phase 4 Observation Panel Rollout and Acceptance (2026-12-06)

Records the live releases, performance measurements, and acceptance checks for the Phase 4 Observation Panel (`/observe`) and accompanying daily UI/UX improvements.

## 1 Delivery Scope

| Batch | PR / Revision | Scope |
|---|---|---|
| Batch 1 | PR #406, #408, #409 (`17ee41e1`) | Initial `/observe` panel (`activity`, `usage`, `background`, `memory` tabs), direct call lookup by ID, backend label contract alignment, query-embedding failure logging, and migration of background/memory-activity/agent-scope controls out of library and settings. |
| Batch 2 (UX Polish) | PR #410 (`6964261d`) | Folded long call references (`>3` refs) with batched expansion, purpose filter chips, fixed desktop/mobile date-nav alignment, KPI tile wrapping, 1-click drill-down from anomaly tile and function rows, paginated completed jobs, batch `retryJob`, active-first stage ordering, single-row mobile tabs, case-insensitive `CommandPalette` search with recent active items, and single-line 390px mobile secretary dock. |
| Batch 3 (Closure) | `feat/phase4-complete` | Cross-day background tidy and auto-created item review tab (`/observe?tab=tidy` via `GET /v1/workspace/tidy-decisions`), input/import coverage and gap inspection (`GET /v1/workspace/input-coverage`), reverse deputy-run tracing from `ThingPage` (`GET /v1/workspace/usage/calls?runId=`), interactive hover readout on `DailyCostChart`, and keyboard day navigation in `ObserveActivityTab`. |

## 2 Measured Live Impact

On the live production dataset (4,711 active memories, 27,481 active sources, 109 `date_tidy_checks` records):

| Metric (`/observe?tab=usage`) | Before PR #410 (`17ee41e1`) | After PR #410 (`6964261d`) |
|---|---|---|
| Rendered section text | 321,122 chars | 5,835 chars (-98.2%) |
| SVG nodes in call/evidence list | 5,060 | 35 (-99.3%) |
| Page interactive buttons | 484 | 50 (-89.7%) |

## 3 Recorded Verification

- **Live release `17ee41e1` (2026-12-06)**: backup validated (`databaseBytes=379632208`, `fileBytes=187601204`), pre/post migration counts matched, `live_check.py` passed (`failures: []`, 4 Codex turns + 1 deputy run + cleanup verified).
- **Live release `6964261d` (2026-12-06)**: backup validated (`databaseBytes=379813443`, `fileBytes=187055718`), pre/post migration counts matched, `live_check.py` passed (`failures: []`, `claims=5254`, `sources=27481`, `workItems=30` unchanged after cleanup).
- **Closure verification**:
  - Go boundary and HTTP checks: `make fmt-check`, `make lint`, `go test ./internal/app ./internal/httpapi`, `make build`.
  - Real PostgreSQL integration tests (`-race`): `TestPhase4ObserveClosureEndpoints`, `TestDayActivityAnswersWhatHappenedItsCostAndItsReasons`, `TestBackgroundHealthLastFailureRespectsOneHourWindow`, `TestDayActivitySummaryCoversWholeDayAndExcludesOverflowAndReplaced`, `TestUsageSummaryRangeMedianAndUsageCallByID`.
  - Frontend checks: `npm run lint`, `npm run type-check`, `npm run build`, and Playwright regression suites (`observation-panel`, `phase3_5-hall`, `settings-things-ux`, `timezone`) on desktop (1440x900) and mobile (390x844) with zero console or page errors.
