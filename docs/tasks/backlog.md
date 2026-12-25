# PCAS Open Issues

Recorded findings, reviewed and synced on 2026-12-09 (Phase 5.5+, UI/UX launchpad overhaul, 429 hardening, and unified model/multi-search hub with live `web_search` tool execution live at `5ded532b`).

This list does not claim a fresh reproduction of each defect.
An assigned task, passing CI, or implemented hook is not a closure record.
Examine the current code path and recorded result before assigning or closing an item.
[Resolved Issue History](../history/resolved-issues.md) keeps the recorded completed rows.
[Project Status](../status.md) gives targets, implemented functions, and delivery evidence with different status labels.

## Recorded Open Findings

| ID | Finding | Required evidence or decision | Source |
|---|---|---|---|
| 1 | Physical-device notifications lack complete acceptance. | Examine phone display and actual Telegram delivery. | Phase 1 acceptance. |
| 2 | Deputy failures use overly general messages. | Examine stable error categories and recovery guidance. | Phase 1 acceptance. |
| 3 | Undo of adoption does not reverse memory reinforcement. | Record the intended activity effect of undo. Test that effect. | Phase 1 review. |
| 4 | Adoption records stay after undo. | Examine cleanup and any protection effect. | Phase 1 review. |
| 8 | The one-sentence card reply relies on the prompt. | Observe real replies before adding a program limit. | Secretary acceptance. |
| 9, 31 | Internal controls stay in library and settings. | Background jobs, memory-activity controls, and agent memory-scope editing moved to `/observe` and verified live on 2026-12-06; keep open only if further library/settings items require migration. | [Phase 4 rollout](../evaluations/2026-12-06-phase4-rollout.md). |
| 10 | Action receipt sources enter indexing and summaries. | Examine retrieval interference and actual processing use. | Postlaunch review. |
| 14 | Previous content from connected inputs can lack historical classification. | Examine the connector-to-extraction path before enabling a new native input. | Archive-import review. |
| 15 | Imported relative plans can lose their source statement time. | Do a separate check of statement time and event time. | Archive-import review. |
| 17 | Historical stabilization live checks are incomplete in the record. | Confirm remaining scope. The previous one-day trial is not a new development prerequisite. | [Stabilization entry](stabilization/README.md). |
| 20 | Source titles can expose generated internal labels. | Examine titles through the actual source-view path. | Phase 2 source-view acceptance. |
| 25 | A cancellation test has an intermittent timeout. | Distinguish a timing-sensitive test from a product race. | Phase 2 CI record. |
| 26 | The activity selector lists only recent memories. | Server-side search and pagination verified on the live 4,711-memory dataset in `/observe?tab=memory` on 2026-12-06; ready for closure review. | [Phase 4 rollout](../evaluations/2026-12-06-phase4-rollout.md). |
| 27 | Bulk extraction concurrency limits throughput. | Measure call capacity, rate limits, and secretary interference before changing concurrency. | Import review. |
| 28 | The previous task requested conversation-level extraction. | Phase 2 batch 4b reports delivery. Test the disposition before closing this stale row. | [Batch 4b acceptance](../evaluations/2026-10-03-phase2-batch4b-acceptance.md). |
| 32, 62 | Previous migration fixtures impose compatibility branches on current production writes. | Examine isolated migration coverage and remove unsupported fixture dependencies. | [Migration tests](../../internal/postgres/phase2_b1_migration_test.go). |
| 33 | The real-model recall evaluation and baseline stay unrecorded. | Run the defined comparison on the actual channel. | Phase 2 evaluation task. |
| 34 | The direct account lacks full lifecycle acceptance. | Test generation, refresh, generation after refresh, and revocation. | [Deployment](../deployment.md#4-chatgpt-direct-channel). |
| 35 | The home schedule lacks the complete date-block presentation. | Examine the current layout against the interface specification. | Product review. |
| 36 | Imported conversation media is not fully parsed. | Record the scope of selective attachment parsing. Test that scope. | Archive input decision. |
| 37 | Deferred bulk imports can slow job selection. | Measure queue selection with many deferred records. | Import queue review. |
| 38 | Document removal uses undo while the general deletion policy calls for confirmation. | Resolve the scope of the recorded document-removal exception. | [Phase 3 decision](phase3/README.md). |
| 39 | Recall scoring can scan large record sets. | Measure current retrieval at representative scale before changing its ranking. | [Retrieval path](../../internal/postgres/intakestore/retrieval.go). |
| 40 | Web search is channel-dependent. | Resolved for all HTTP protocols (`openai`, `responses`, `anthropic`) via multi-search provider pool + bounded native `web_search` tool execution (`5ded532b`, top-2 parallel fan-out, URL dedup, sequential fallback across Tavily/Parallel/Exa/Bocha/Brave/Serper/Jina/SearXNG/custom); only `siwc` (direct ChatGPT) lacks custom tool calling. Ready for closure review after sustained live monitoring. | Search task. |
| 41, 48 | Evaluation coverage and human review are insufficient in some categories. | Review current datasets and discriminatory value. Do not reuse early experiment claims as a baseline. | [Memory evaluation](../evaluations/2026-10-04-phase2_5-v2-doing.md). |
| 43 | Public and team retrieval use different lexical/vector ranking paths. | Examine rank fusion and fallback behavior before making a unified ranking claim. | [Service reference](../memory-service.md). |
| 44 | A historical import still had unprocessed messages. | Examine current progress by import/source identity. The previous count is not a current count. | Import progress record. |
| 45 | Common conversation-branch content can be extracted more than once. | Test shared-message identity and duplicate evidence handling. | Import evaluation. |
| 47 | Bulk extraction can delay memory organization. | Test progress for new input and existing background work under sustained import. | Organization review. |
| 49 | Concurrent secretary and background model use had failures. | 5-layer HTTP 429 protection (`internal/ai/ratelimit.go`), proactive Codex 5h (85%) / 7d (92%) quota headroom guard preserving interactive turns, queue-wide LLM deferral, and zero-usage 429 settlement shipped in `0b444fd1` (0 HTTP 429s across consecutive post-deploy calls); continue monitoring under heavy archive imports before final closure. | [Q5 task](improvements/Q5-secretary-model-error-under-background-load.md). |
| 51 | A first request timed out during startup. | Reproduce and inspect the provider process if this recurs. | Startup rollout record. |
| 52 | Snapshot organization statistics were slow. | Measure the current query and dataset. | Turn-speed review. |
| 56 | The classification distribution was dominated by opinions. | Review labeled samples with the current rule version. | Memory audit. |
| 57 | Activity-based ranking has limited data from actual use. | Compare ranking after sufficient observed use. | Memory audit. |
| 58 | Group filters use multiple page reads. | Do a check of server-side search and combined filters. | Phase 2.6 interface review. |
| 59 | Background deferral appears as scheduling failure. | Separate deferral and error in observation data. | Phase 2.6 acceptance. |
| 63 | Reusable methods and completion judging are deferred targets. | Discuss scope after workspace behavior is reliable. | Phase 3 scope. |
| 64 | Outside changes can prevent check-group cleanup. | Give safe handling without overwriting user work. | [Phase 3.5 rollout](../evaluations/2026-10-08-phase3_5-rollout.md). |
| 65 | Previous candidates have no recorded reason. | Keep the missing reason. Do not invent a historical justification. | Phase 3.5 rollout. |
| 66 | Wave 1–2 changes (including `b8c6add0`) need a systematic post-rollout review at production scale. | Audit Wave 1–2 SQL queries, background schedulers, self-memory/graph/voice pipelines, and model-routing changes for partial-index bypasses, N+1 scans, and `BackgroundWriteError` misclassifying `statement_timeout` (`57014`) as lock busy (`55P03`); add index/plan regression checks for `memory_jobs` hot queries. | 2026-12-24 live scheduler audit. |
| 67 | Reasoning effort / thinking depth is not configurable across model channels (all providers currently use server defaults; SIWC `gpt-6.3-astra` runs at `medium`). | Low priority. Verify live SIWC `/v1/models` reasoning-level metadata and `/v1/responses` `reasoning.effort` acceptance before exposing per-model / per-scene reasoning effort (`default` / `off` / `low` / `medium` / `high`) mapped across OpenAI Chat, Responses, Anthropic, Codex, OpenRouter, and SIWC. | 2026-12-25 model-hub review. |

## Latest Recorded Follow-up

The [Phase 3.6 rollout](../evaluations/2026-10-08-phase3_6-rollout.md) keeps these follow-ups:

- Examine completed background date-review decisions and user restorations.
- Review automatic topic projects for past events mistaken as current work.
- Correct the check-mode reply when the memory action is skipped.
- Do a check of the date-review activity row through the actual live interface.

The requests to change date times and review historic intentions remain additional work; Phase 4 (`/observe`), Phase 4.5 (Knowledge Graph & Memory Ontology Engine at `/library`), Phase 5 (multimodal inputs at `/inputs`, multi-account Sign in with Google Gmail/Calendar, Telegram Super-Bot), and Phase 5.5+ (Named Team Playbooks, Situational Anchor, Prompt Cache Accounting, UI/UX Launchpad Overhaul, Budget/429 Hardening, and Unified Model & Multi-Search Pool with Live `web_search` Tool Execution) are delivered and deployed (`5ded532b`).
