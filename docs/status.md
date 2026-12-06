# PCAS Project Status

Capability snapshot base: repository commit `c9ac3fd`, recorded 2026-10-08.
Foundation delivery records updated for Phase 3.9 wrap-up (base `4473ba7`, PR #398–#404 and final wrap-up).

This page gives product targets, implemented functions, and recorded deployment evidence with different status labels.
Each delivery record identifies its checks. Historical results apply to their stated data, channel, and date.
The [Whitepaper](whitepaper.md) gives product requirements.
The [Roadmap](whitepaper.md#10-roadmap) gives the phase sequence, delivery scopes, and acceptance targets. [Open Issues](tasks/backlog.md) records unresolved findings.

## Capability Status

| Capability | Repository status | Evidence and limits |
|---|---|---|
| Source storage, structured records, vectors, and versioned evidence | Implemented paths. | [Memory service](memory-service.md). A real-model recall baseline stays outstanding. |
| Memory groups, comparison, aliases, and current-state views | Implemented paths. | [Phase 2.6 rollout](evaluations/2026-10-07-phase2_6-rollout.md). Per-group status cards were removed. |
| Secretary actions and deputy work | Implemented paths. | [Secretary domain](../internal/workspace/secretary), [deputy domain](../internal/workspace/deputy), [desk storage](../internal/postgres/deskstore/desk_turn.go), and [deputy storage](../internal/postgres/deputystore/runs.go). Model quality must have scenario checks. |
| Undo, reminders, and Telegram input | Implemented paths. | [Service reference](memory-service.md). Physical-device notification acceptance stays incomplete in the recorded backlog. |
| Project handovers, file area, document versions, effort, and start dates | Implemented paths. | [Phase 3 rollout](evaluations/2026-10-08-phase3-rollout.md). Calendar conflict detection is a future function. |
| Automatic tasks, ideas, and projects | Implemented paths. | [Phase 3.5 rollout](evaluations/2026-10-08-phase3_5-rollout.md). The quality of automatic topic projects is under review. |
| Date closure and background date review | Implemented paths. | [Phase 3.6 rollout](evaluations/2026-10-08-phase3_6-rollout.md). Continue to observe background judgment and undo quality. |
| Generic input and AI archives | Implemented paths. | [Input reference](connectors.md). Generic input paths do not include native email, calendar, Yufolo, or other IM adapters. |
| Model providers and manual selection | Implemented paths. | [Deployment](deployment.md). Automatic model selection is a target. |
| Observation panel | Delivered and verified live (Phase 4 complete). | The web panel at `/observe` ([ObservePage](../web/src/pages/ObservePage.tsx)) provides five views: [day activity](memory-service.md#day-activity) with drill-down and keyboard date stepping, cost/call inspection (with folded long references, direct call ID lookup, and reverse `runId` lookup from deputy results), cross-day automatic tidy and auto-created item review with undo, background stage health with batch retry and input/import coverage gaps, and debounced memory-activity tuning with agent access controls. Live checks recorded in [Phase 4 rollout](evaluations/2026-12-06-phase4-rollout.md). |
| Habit statistics, household finance, and external correspondence | Product targets. | Some input and learning hooks exist. These functions are targets. |
| Training and personal models | Sample selection and export exist. | Training and model feedback into the active pool stay targets. |
| Native phone application and screen capture | Product targets. | Web/PWA and Telegram do not include background GPS or microphone collection. |

## Recorded Delivery

| Phase | Recorded state | Record |
|---|---|---|
| Phase 1 | Secretary release on 2026-10-01. | [Acceptance](evaluations/2026-09-30-phase1-acceptance.md). |
| Stabilization | Fixes recorded. Some live and device checks stay open. | [Acceptance](evaluations/2026-10-01-stabilization-acceptance.md). |
| Phase 2 | Batches released on 2026-10-02 and 2026-10-03. | [Historical phase entry](tasks/phase2/README.md). |
| Phase 2.5 | Memory organization released on 2026-10-05. | [Acceptance](evaluations/2026-10-05-phase2_5-batch234-acceptance.md). |
| Phase 2.6 | Current-state revision released on 2026-10-07. | [Rollout](evaluations/2026-10-07-phase2_6-rollout.md). |
| Phase 3 | Workspace release on 2026-10-08. | [Rollout](evaluations/2026-10-08-phase3-rollout.md). |
| Phase 3.5 | Automatic-item release on 2026-10-08. | [Rollout](evaluations/2026-10-08-phase3_5-rollout.md). |
| Phase 3.6 | Date-review release on 2026-10-08. | [Rollout](evaluations/2026-10-08-phase3_6-rollout.md). |
| Phase 3.9 shared skeleton | First background scope released at `935ad5b`. Phase 3.9 remains incomplete. | [Acceptance and live check](evaluations/2026-10-08-foundation-shared-skeleton.md). |
| Phase 3.9 recorded replay | Diagnostics and approved business-clock extension released at `b39a9ea` on 2026-10-09. Complete state equivalence remains incomplete. | [Replay and release evidence](evaluations/2026-10-08-foundation-recorded-replay.md#release-verification). |
| Phase 3.9 interactive gateway | Secretary, readers, and self-checks released at `022a912` on 2026-10-09. Phase 3.9 remains incomplete. | [Complete CI, replay, real Codex, and live checks](tasks/foundation-interactive-gateway.md#final-acceptance). |
| Phase 3.9 deputy gateway | Main deputy generation and revision released at `f0ee817` on 2026-10-09. Phase 3.9 remains incomplete. | [Replay, real Codex, CI, backup, and live checks](tasks/foundation-deputy-gateway.md#release-verification). |
| Phase 3.9 unused generation cleanup | Unused card instructions and generation removed and released at `6411b4e` on 2026-10-09. | [CI, backup, release, and live checks](tasks/foundation-unused-generation.md#release-verification). |
| Phase 3.9 review corrections | Mode fallback regression fix, embeddings through the gateway, journal deferral fix, and legacy interface removal released at `a5c1483` on 2026-10-11. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md). |
| Phase 3.9 gateway coverage, activity query, and first domain paths | Recorded entries for transcription and images, the day activity query, stage limit deferrals in one step, and the effort and topic project services released at `6dc2363` on 2026-10-11. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#second-release-on-the-same-day). |
| Phase 3.9 date review and project handover paths | Both services released at `a893628` on 2026-10-11. Four background paths are outside the storage package. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#third-release-on-the-same-day). |
| Phase 3.9 global handover path, response table, and typed call policy | Released at `218ea5b` on 2026-10-11. Five background paths are outside the storage package. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#fourth-release-on-the-same-day). |
| Phase 3.9 alias scan path and comparison rules | Released at `3695c59` on 2026-10-11. Six background paths and the comparison rules are outside the storage package. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#fifth-release-on-the-same-day). |
| Phase 3.9 comparison job flows | Released at `2036c14` on 2026-10-11. Eight background paths are outside the storage package. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#sixth-release-on-the-same-day). |
| Phase 3.9 organize, attachment parsing, and extraction | Released at `43f3df8` on 2026-10-11. Eleven background paths are outside the storage package. The moved paths have no live job yet. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#seventh-release-on-the-same-day). |
| Phase 3.9 secretary and deputy rules | Released at `a729396` on 2026-10-11. The rules of the secretary's actions and the workspace part of its model input are outside the storage package. The memory part of the model input, the turn, and the deputy run remain in storage. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#eighth-release-on-the-same-day). |
| Phase 3.9 item command rules | Released at `81f4c9e` on 2026-10-11. The storage package has 25,574 lines without tests; it had 28,355 lines at the review. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#ninth-release-on-the-same-day). |
| Phase 3.9 secretary input assembly | Released at `8196ddc` on 2026-10-11. The secretary's model input is assembled outside the storage package, with the shared context builder. The turn itself, the deputy run, the other workspace commands, and memory reads and writes remain in storage. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#tenth-release-on-the-same-day). |
| Phase 3.9 deputy input assembly | Released at `5fa573f` on 2026-10-11. The deputy's model input is assembled outside the storage package, and the live check makes one deputy run. The secretary turn, the deputy run, the other workspace commands, and memory reads and writes remain in storage. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#eleventh-release-on-the-same-day). |
| Phase 3.9 command and answer rules | Released at `a0ef58e` on 2026-10-11. The rules of creation, candidate review, bulk commands, and of applying a secretary answer are outside the storage package. The order of the secretary turn and of the deputy run, the call journals, and memory reads and writes remain in storage. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#twelfth-release-on-the-same-day). |
| Phase 3.9 deputy run, context instruction, and statement rules | Released at `68c80ea` on 2026-10-11. The instruction sentences of the context builder are registered prompts. The order of the secretary turn and of the deputy run, the call journals, and the memory write itself remain in storage. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#thirteenth-release-on-the-same-day). |
| Phase 3.9 settings rules | Released at `7b43012` on 2026-10-11. The order of the secretary turn and of the deputy run, the call journals, and the memory write itself remain in storage. Two decisions wait for the owner: the event table and the nightly real-model evaluation. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#fourteenth-release-on-the-same-day). |
| Phase 3.9 memory write rules | Released at `85e7d26` on 2026-10-11. The order of the secretary turn and of the deputy run, the call journals, and the write of a memory with its evidence remain in storage. Two decisions wait for the owner: the event table and the nightly real-model evaluation. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#fifteenth-release-on-the-same-day). |
| Phase 3.9 secretary turn and adoption rules | Released at `9f19097` on 2026-10-11. The first live check had one provider timeout on its delegation turn; the second passed. The order of the secretary turn and of the deputy run, the call journals, and the write of a memory with its evidence remain in storage. Two decisions wait for the owner. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#sixteenth-release-on-the-same-day). |
| Phase 3.9 run command and retrieval rules | Released at `afac27e` on 2026-10-12. A stopped archive import is no longer recorded as a storage failure. The order of the secretary turn and of the deputy run, the call journals, the recall, and the write of a memory with its evidence remain in storage. Two decisions wait for the owner. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#seventeenth-release). |
| Phase 3.9 recorded events | Released at `f5a5fd6` on 2026-10-12 with migration `063_recorded_events.sql`. Queued work has a root, a cause, and a depth, and is a recorded event. No chain limit is set. The applying of a secretary answer is orchestrated outside the storage package. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#eighteenth-release). |
| Phase 3.9 secretary turn | Released at `d0af154` on 2026-10-12. A secretary turn is conducted outside the storage package; `DeskTurn` in storage is transport. The deputy run, the call journals, and the write of a memory with its evidence remain in storage. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#nineteenth-release). |
| Phase 3.9 delivery path and deputy rules | Released at `1050c24` on 2026-10-12. A change now goes by one pull request into `main` with one CI run. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#twentieth-release). |
| Phase 3.9 model calls outside storage | Released at `ec9bd65` on 2026-10-12. The storage package makes no model call and holds no gateway; an architecture test enforces it. The order of the deputy's run, the call journals, and the write of a memory remain in storage. The storage package is not split by domain yet. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#twenty-first-release). |
| Phase 3.9 storage split, first steps | Released at `8ca42ae` on 2026-10-12. A shared kernel and five storage packages are outside the main storage package. The storage of the workspace, the secretary, the deputy, the call records, and the write of a memory are not split yet. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#twenty-second-release). |
| Phase 3.9 storage split by domain | Released at `c9658b7` on 2026-10-12. The PostgreSQL adapter is 25 storage packages over a kernel; the main package keeps the composition, the migrations, the queue, and the schedulers. The items table has one owner. The order of a deputy run is still in its storage package. The nightly real-model evaluation and the limits of event chains are not done. Phase 3.9 remains incomplete. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#twenty-third-release). |
| Phase 3.9 deputy run in the domain | Released at `a39eacf` on 2026-10-12. The order of a deputy run is in `deputy.Conduct`. Not done: the nightly real-model evaluation (it waits for a dedicated signed-in Codex home), and the limits and the retention of event chains (no event is recorded on live yet). | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#twenty-fourth-release). |
| Phase 3.9 chain limit, event retention, nightly evaluation | Released at `f47e9f8` on 2026-10-12. A causal chain of jobs has a depth limit with its basis from the live job history; recorded events have a retention. The nightly real-model evaluation is scheduled and has had a rehearsal with the fake model; its first real night ran on 2026-10-12: 60 tasks, 180 calls, an estimated cost of 0.54 USD, must rate 86.8%, usable rate 65% ([results](tasks/foundation-nightly-evaluation.md#first-real-night)). Since this release, live ran one handover job and eight topic project calls without a failure, and recorded its first event at depth 0. The owner's first three turns after the release (2026-10-13) ran extraction, embedding, summary, index, organize, and compare jobs; each finished at its first attempt, and the deepest event chain has depth 3 against a limit of 200. Not yet observed: an attachment job. | [Release and live check](evaluations/2026-10-11-foundation-review-release.md#twenty-fifth-release). [First real background jobs](evaluations/2026-10-11-foundation-review-release.md#first-real-background-jobs-after-this-release). |
| Phase 3.9 domain completion and boundary hardening (PR #398–#404) | Merged to `main` through `4473ba7`. Kernel imports only `memory` and `worker`; storage holds no prompt instructions; deputy run request and adoption, secretary context assembly, workspace commands and undo, conversation extraction, reminders, notifications, connectors, schedule view, erasure, run access, statement deduplication, and background schedules decide outside storage; handover and deadline test fixtures anchor to relative UTC dates. | PR #398–#404 on `main`, [pilot record](tasks/foundation-domain-pilot.md). |
| Phase 3.9 wrap-up | Unified `callstore.Journal` for background and interactive calls; cleaned `deputystore` recovery and `budgetstore.SpentSinceTx` boundaries; removed temporary migration parts (`enqueueEffortTx` moved to `workspacestore.EnqueueEffortTx` with `effort.Due`, `workspace.ContentHash` removed from storage via `deputy.CheckPromptCurrent`, dead `prompts.FromText` and unused card types removed); tightened dynamic architecture boundary tests; added `recorded_events` pairing, nested `model_calls` refs, and runtime-versus-business field classification in replay diagnostics; aligned Phase 3.9 documentation for closure review. | [Pilot record](tasks/foundation-domain-pilot.md), [handoff record](tasks/foundation-sol-handoff.md). |
| Phase 4 Observation panel | Delivered across PR #406, #408, #409, #410, and Phase 4 closure on 2026-12-06. Includes daily activity with drill-down, interactive usage/cost charts, folded call evidence, cross-day tidy review (`/v1/workspace/tidy-decisions`), input coverage gaps (`/v1/workspace/input-coverage`), reverse deputy-run call tracing (`?runId=`), background health with batch retry, and migrated memory-activity and agent-access controls. Verified with Go boundary/PostgreSQL tests, Playwright suites, and live Codex smoke checks. | [Phase 4 rollout](evaluations/2026-12-06-phase4-rollout.md). |

Phase 2.0 was rolled back on 2026-10-01.
Its design is stored under the recorded `archive/phase2-0/*` tags.
The earlier implementation is on the `legacy` branch. These histories are not current development specifications.

## Known Boundaries

- The Chengdu example in the former whitepaper was an illustration, not a measured recall result.
- A fixed scenario report measures recall quality for its recorded data and requests only.
- Phase 3.5 scheduling failed with more eligible topics than the acceptance fixture supplied.
- Phase 3.6 check mode skips memory date changes. The recorded reply could still claim that the change succeeded.
- Automatic topic projects can treat a past topic as current work. The rollout records a questionable travel project.
- Document removal uses immediate undo. The wider deletion policy calls for confirmation; issue 38 records this discrepancy.
- The latest home layout is a design direction. This document has no deployment evidence for that layout.
- The direct ChatGPT channel has a recorded login and generation check, but no complete real-account lifecycle acceptance.

## Current Architecture Direction

[Phase 3.9 Foundation](whitepaper.md#phase-39-foundation) built the domain boundaries, model gateway, prompt registry, unified call journal, day activity query, central event-response table, causal-chain limit, and five-layer verification harness before Phase 4 and post-foundation business repairs.
The [System Architecture](architecture.md) defines its scope and completion criteria.
Phase 3.9 implementation is complete in the repository and ready for coordinator closure review; formal closure requires coordinator sign-off against [Foundation Acceptance](architecture.md#10-foundation-acceptance).

The user reports incorrect projects, timelines, and tasks, with increasing model use, cost, and duration.
These reports need attributed cases and measurements. They do not establish a measured trend or a single cause.
Keep the cases for diagnosis and post-foundation repair through the new boundaries.

The architecture's code findings use revision `6b62f27` as their historical baseline, with resolution records updated through Phase 3.9.
The [foundation inventory](evaluations/2026-10-08-foundation-inventory.md) records the pre-foundation baseline at revision `4af34cd`.

### Foundation Delivery Milestones

These milestones expand the [roadmap](whitepaper.md#phase-39-foundation) into delivery order.
They have different workloads. Their count does not establish a completion percentage.
The [architecture acceptance](architecture.md#10-foundation-acceptance) governs phase closure.

| Order | Delivery | Current state |
|---|---|---|
| First | Architecture documents, responsibilities, and existing-path inventory. | Complete. Architecture, inventory, and domain ownership records are aligned with the repository. |
| Second | Shared gateway, registered prompts, unified call journal, and architecture checks. | Complete. All production generation, embedding, vision, and transcription calls enter `internal/modelcall`; all production prompts and schemas live in `internal/prompts` (`FromText` removed); `callstore.Journal` unifies background and interactive journals; dynamic boundary tests enforce every rule on each commit. |
| Third | Recorded production-copy replay. | Complete as a diagnostic layer. Transport replay works without live calls; exact comparison, declared identity mapping (including `recorded_events` and nested `model_calls` refs), and runtime-versus-business field classification are tested in CI. Fresh production-copy replays remain an operational check for behavior changes. |
| Fourth | Owner pilot, complete business paths, and storage split. | Complete for Phase 3.9. All production business workflows and schedulers decide in domain packages outside storage; `internal/postgres` is split into 25 focused packages over `kernel`; all temporary pilot parts are removed; `itemstore` owns `work_items` and `callstore` owns `model_calls` and paid results. |
| Fifth | Unified activity queries, declared event responses, and causal-chain limits. | Delivered for Phase 3.9 scope. The owner-scoped day activity query, central `app.Responses` table, `recorded_events` causal tracking (`work.queued`), 200-depth chain limit, and 90-day retention are implemented and live. Committed-change events beyond `work.queued` and per-event response limits stay deferred to follow-up work. |
| Sixth | Five-layer verification and phase closure review. | Ready for coordinator closure review. Architecture tests, owner contracts, replay diagnostics, concurrency/undo suites, and scheduled nightly real-model evaluation on Codex are active. Multi-night score trends, live attachment-job observation, and post-foundation business-quality repairs continue after Phase 3.9 closure. |

### Completed in Phase 3.9 vs Deferred to Phase 4 / Follow-up

| Scope | Items |
|---|---|
| Completed in Phase 3.9 | Single model gateway (`internal/modelcall`) with zero direct provider exceptions; embedded prompt and schema registry (`internal/prompts`) with zero prompts in storage; unified `callstore.Journal` and clean `deputystore`/`budgetstore` boundaries; 25-package storage split over vocabulary-only `kernel`; all production workflows, commands, undo, erasure, access, and schedulers decided in domain packages; removal of legacy routing/answer, unused card generation, and temporary migration parts; owner day-activity query; single `app.Responses` table; `recorded_events` with 200-depth chain limit and retention; tightened five-layer test suites and nightly Codex evaluation. |
| Deferred to Phase 4 | Visual observation panel, interactive explanations, cost dashboards, and user-facing recovery controls over the day-activity read model; moving remaining internal controls out of library and settings. |
| Deferred to post-foundation repairs and follow-up | Business-quality defects kept separate from migration (automatic topic projects, check-mode date-skip wording, recall quality baseline, backlog items); committed-change events beyond `work.queued` and per-event response limits; splitting broad storage packages such as `intakestore` or moving storage tests into subpackages when those packages change; observing a live attachment job and tracking multi-night evaluation trends. |

Historical delivery details for the earlier Phase 3.9 batches stay recorded in [Shared Skeleton](evaluations/2026-10-08-foundation-shared-skeleton.md), [Recorded Replay](evaluations/2026-10-08-foundation-recorded-replay.md), [Interactive Gateway](tasks/foundation-interactive-gateway.md), [Deputy Gateway](tasks/foundation-deputy-gateway.md), [Unused Generation Cleanup](tasks/foundation-unused-generation.md), [Query Embedding](tasks/foundation-query-embedding.md), [Background Embedding](tasks/foundation-background-embedding.md), and the [Review Release Record](evaluations/2026-10-11-foundation-review-release.md).

## Documentation Changes

Product requirements are merged into the whitepaper.
ChatGPT account setup is merged into deployment instructions.
Lasting development rules are consolidated in the workflow.
Previous stage instructions and research are marked as historical material.
Their bodies stay available for evidence and contract history.

Completed backlog rows are in [Resolved Issue History](history/resolved-issues.md).
The [Writing Guide](writing-guide.md) gives English terms and STE100 review rules.
