# PCAS Service Reference

Current implementation reference. Updated 2026-12-17.

The latest migration is [`085_multimodal_halfvec_embeddings.sql`](../internal/postgres/migrations/085_multimodal_halfvec_embeddings.sql).

The Go service stores memory, knowledge ontology, signals, calendar, and workspace state in PostgreSQL + pgvector.
The browser stores drafts and interface preferences, not the authoritative fact database.
The [Memory Architecture](memory-architecture.md) gives behavior requirements.
[Project Status](status.md) records delivery and validation limits.

## 1 Code Boundaries

| Concern | Code |
|---|---|
| Memory interfaces and record types | [Memory package](../internal/memory/contracts.go). |
| Workspace types, commands, and ontology rules | [Workspace model](../internal/workspace/model.go), [Ontology Curator](../internal/workspace/ontology.go), and [AI Ontology Audit](../internal/workspace/ontology_ai.go). |
| Application wiring, gateway composition, and boundary tests | [Application](../internal/app/application.go), [Responses](../internal/app/responses.go), and [Boundaries](../internal/app/boundaries_test.go). |
| HTTP authentication, workspace, roles, orders, dossier, memory policy, knowledge, and Phase 5 routes | [HTTP server](../internal/httpapi/server.go), [Roles & Situation](../internal/httpapi/roles.go), [Orders & Dossier](../internal/httpapi/orders_dossier.go), [Memory Policy](../internal/httpapi/memory_policy.go), [Library & Ontology](../internal/httpapi/library.go), [Phase 5](../internal/httpapi/phase5.go), [Google OAuth](../internal/httpapi/google_oauth.go), and [Model Pool](../internal/httpapi/model_settings.go). |
| Phase 6 HTTP handlers | [Owner Persona Mirror](../internal/httpapi/persona.go), [Butler actions](../internal/httpapi/butler.go) and [X sync](../internal/httpapi/x_oauth.go). |
| PostgreSQL persistence and migrations (`001`–`082`) | [Database](../internal/postgres/database.go), [migrations](../internal/postgres/migrations/), [role routing](../internal/postgres/callstore/role_routing.go), [handover input](../internal/postgres/statestore/status_handover.go) and [persona storage](../internal/postgres/statestore/persona_store.go). |
| Named roles, playbooks, orders, shops, 6-element dossiers, and rule-level memory policy | [Roles & Situation](../internal/workspace/roles/), [Orders & Shops](../internal/workspace/orders/), [Task Dossier](../internal/workspace/dossier/), and [Memory Policy](../internal/workspace/memorypolicy/). |
| Retrieval and vector indexing | [Retrieval domain](../internal/retrieval/) and [query hints](../internal/memory/query_plan.go). |
| Secretary, deputy and team tools | The [Secretary](../internal/workspace/secretary/) and [Deputy](../internal/workspace/deputy/) use [team tools](../internal/workspace/teamtools/) with [access checks](../internal/postgres/team_tools_store.go). The [schema](../internal/workspace/teamtools/schema.go) requires a `reason` for each tool. Graph access, web access and specialist consultation determine which tools a session offers. |
| Commands and reversible undo | [Item commands](../internal/workspace/itemcommand/) and [Workspace commands](../internal/workspace/command/). |
| Background queue coordination | [Worker](../internal/worker/worker.go). |
| Unified model gateway, prompt registry, rate-limit governor, OpenRouter/ASR adapters, dynamic multi-turn tool loop, multi-search pool, and auto-router | [Gateway](../internal/modelcall/gateway.go), [Prompt registry](../internal/prompts/registry.go), [Call store](../internal/postgres/callstore/), [Multi-turn tool loop](../internal/ai/tools.go) (`tools_openai.go`, `tools_responses.go`, `tools_anthropic.go`), [Multi-model router](../internal/ai/router.go), [OpenRouter Hub](../internal/ai/openrouter.go), [Audio transcription](../internal/ai/transcription.go), [Rate-limit governor](../internal/ai/ratelimit.go), [Multi-search pool](../internal/ai/search_provider.go), and [External search gateway](../internal/modelcall/search.go). |
| Date closure, date review, effort, and topic projects | [Date review](../internal/currentstate/datereview/), [Effort](../internal/workspace/effort/), and [Topic projects](../internal/workspace/topicproject/). |
| Multimodal connectors and Telegram Super-Bot | [Connectors](../internal/connectors/), [Google OAuth/Gmail](../internal/connectors/google_gmail.go), [Telegram Super-Bot](../internal/telegram/commands.go), and [Telegram HTML/Markdown Formatter](../internal/telegram/tghtml/tghtml.go). |

All production business workflows decide in domain packages outside `internal/postgres`, and all production model calls route through `internal/modelcall` with zero direct provider exceptions (`internal/modelcall/provider_boundary_test.go`).
`internal/postgres/callstore` owns `model_calls` and paid results; `internal/postgres/itemstore` owns `work_items`; `internal/prompts` holds all embedded production prompts and JSON output schemas.
The public retrieval path and team retrieval path keep explicit inputs and ranking options.
Query hints use deterministic text rules alongside semantic vector recall.

The unified gateway (`internal/modelcall`) records every interactive, background, embedding, vision, transcription, and ontology-audit call in `model_calls` via `callstore.Journal` with explicit provider, schema, search, and context-version declarations.
Callers that validate their own output declare `ModeFallback`; when a provider lacks output schema or web search, the gateway submits ordinary generation and records the gap in `actual_mode.unsupportedFallback`.
Interrupted started calls retain unknown outcomes and budget reservations (`held`) until `callstore` accounting continuation settles them without repeating paid model generation.
No production code outside `internal/modelcall` invokes a model provider directly.

The gateway distinguishes two intentional replacements from interrupted generation.
A follow-up message can supersede an uncommitted turn (`turn_superseded`).
Interactive query embedding has 3.5 seconds before lexical fallback. Evidence review can fall back to the full evidence.
These soft deadlines record `soft_timeout_fallback`. An earlier caller deadline keeps its usual handling.
Both replacement paths settle reported usage, release the unused reservation and exclude the replaced call from failure counts.

### Day Activity

`GET /v1/workspace/activity/day?date=YYYY-MM-DD[&hour=N]` answers what the system did for the owner on one local day (or one DST-safe elapsed hour offset `hour` from local midnight), what it cost, per-hour `hourly` function/kind rollups, and the recorded reasons.
Call events, order steps and traces include `errorDetail` and `recoveryReason` when available.
The gateway removes credentials and email addresses from error details and limits each detail to 240 characters.
Failed orders combine the primary failure with the capture receipt. The timeline and trace header show the cause.
Only the owner can read it. Without `date` it reads the current local day. `limit` and `offset` page the events.
One SQL statement, `activityDaySQL` in [the activity storage package](../internal/postgres/activitystore/activity_day.go), reads the authoritative records in newest-first (`DESC`) order. It writes nothing.

| Kind | Source | Content |
|---|---|---|
| `call` | `model_calls` with its usage | Function, stage, outcome, error code, provider, prompt name, usage ID, retry and recovery state, cost, and the cause of a nested call. |
| `usage` | `model_usage` without a call record | Usage that was written before the call journal. Its reason is `no_call_record`. |
| `action` | `action_log` | An applied change, its affected item IDs, and expiration state. The outcome is `undone` when it was reversed. |
| `undo` | `action_log.undone_at` | A reversal on the day when it happened, linked to its action. |
| `run` | `agent_runs` | Deputy work that was created on the day, with its status and error. |
| `stage` | `background_stage_events` | A background outcome: success, deferred, failure, or overflow, with its reason and count. |
| `decision` | `date_tidy_checks` | A date review decision and its reason, changed or unchanged. |

Cost is summed once for each invocation and is never joined to actions.
A call that reserved nothing costs zero. Another call without recorded usage has an unknown cost, and its held reservation is shown separately.
The response reports the events that a page leaves out, and its `summary` and cost totals always cover the whole day.
`summary.failures` counts unresolved failures, unknown call outcomes, and terminal recovery pauses, excluding normal `overflow` clippings and `replaced` retries.
The response also lists the links that the records do not contain. The query does not derive a link from similar times.
The web observation panel at `/observe` (3 plain-language views: `今天`, `花费与后台`, `记忆规则`) and full-screen Trace Workbench (`/observe/trace`) render this read model alongside `/v1/workspace/usage`, `/v1/workspace/usage/calls`, `/v1/workspace/usage/calls/{id}`, `/v1/workspace/model-calls/{id}/payload`, `/v1/workspace/background`, and `/v1/workspace/memory-policy`.
`GET /v1/workspace/usage` also returns whole-range `purposes` and `timings` medians alongside `days`.
`GET /v1/workspace/usage/calls/{id}` returns one owner-scoped call and its resolved reference previews by ID.
`GET /v1/workspace/usage/calls/{id}/trace` adds the execution chain and related actions.
Inline attachment `vision` and `transcription` calls executed during a secretary turn inherit the turn's `root_execution_id`, so they appear directly in the execution chain and Trace Workbench waterfall.
Check-only `smokeId` calls and deputy runs stay visible with `evidence.smoke: true` in day activity and `invocation.smoke: true` in call traces; `/observe` marks them with a `测试` tag and `测试 · ` title prefix.
`GET /v1/memory/sources/{id}` returns `privacy_drawer`, `privacy_manual`, and `sensitivity_score`, and failed `vault_cloud_blocked` jobs in `/v1/workspace` carry `recordId` and `errorCode` so `SourceSheet` and `/observe` can release a source out of `vault` and requeue it cleanly.
Both views show current previews for active claims, sources, chunks, episodes, summaries, and entities. They keep the logged reference versions.
Chunks link to their parent source version. Episodes link to one member source version and use its title if the episode title is blank.
The Trace Workbench groups identity and role information with stable rules. It shows live location and focus with the request.
The workspace section includes recent items. The history section shows previous questions, answers and receipts.
The trace uses the recorded byte offset to mark the cache boundary. Provider usage reports actual cache hits.
Cache X-Ray reports `payload_unavailable` if either call lacks both instructions and model input. It skips the prefix comparison.
The `组装` tab explains privacy blocks and links to `依据`. If the payload request fails, the tab offers a retry.
The Trace Workbench includes linked episodes in the `原文` filter. Select `看原文` to open the linked version.
`GET /v1/workspace/background` scopes `lastFailure` to the same one-hour window as stage counts.
The [first live readings](evaluations/2026-10-11-activity-baseline.md) give measured counts for two days.

### Embedding backfill

Migration 082 requires pgvector 0.7 or later. Schedule time for the initial HNSW index build.
Keep the existing embedding provider as the default during a shadow backfill.
Configure a separate provider with `protocol` set to `gemini`, `embedding` set to `true`, a model, a key environment variable and pricing.
Starting a backfill sends current indexed text to this provider through the worker.
The worker submits at most 96 revisions per batch to bound inline response size.
The gateway estimates batch costs at half the configured input rate.
Use a provider that accepts `taskType` on text requests.
Google documents that the stable [Gemini Embedding 2 model](https://ai.google.dev/gemini-api/docs/embeddings#task-types-embeddings-2) does not support this field.

The owner can start another pass for new or failed revisions after pending jobs finish.
Check unresolved submissions with the provider before starting another pass.
Cutover requires complete coverage of current legacy revisions for the selected model.
Rollback retains both stores. Use the rebuild route for revisions created while the other store was active.

### Background Call Evidence

Migration `062_model_calls.sql` adds call metadata without replacing existing cost or result records.
`model_calls` links each invocation to its execution, registered instructions, input references, reservation, usage, and result receipt.
The input manifest records missing source coverage and upstream causal information explicitly.
The current adapter uses the job as its local root. It does not reconstruct the upstream event chain.

`model_usage` remains authoritative for recorded tokens, estimated costs, and duration (including `purpose = 'specialist'` for synchronous specialist sub-agent consultations via migration `072_specialist_usage_purpose.sql`).
The gateway uses `callstore.DirectCalls` for owner connectivity tests (`probe`) and external tool searches (`web_search`).
Each provider attempt has a call record, a usage record and a duration, even when the provider reports no tokens.
Search providers have no configured query price. The gateway marks the zero cost as an estimate and blocks searches when the daily budget is exhausted.
`background_usage` remains the budget reservation and settlement record.
Do not add its totals to usage spending.
Join usage by owner and usage identity. A missing usage row does not mean zero cost.

The reservation and invocation link commit in one transaction.
The output and returned, failed, or unknown status also commit together.
Accounting failures retain the paid response for recovery.
Application failure does not repeat generation.
Legacy saved responses can lack invocation metadata. Recovery does not invent it.

The observation panel names the Butler, persona and graph stages and offers direct retry for blocked jobs with invalid output.
For `*_output_invalid` and `topic_project_uncertain`, the queue discards the rejected response from the retry cache.
The owner command `retryJob` also clears these responses for previously blocked or failed jobs.
The next attempt can call the model again. The call journal and usage records retain each invocation.

The gateway pins the selected provider and rates before reservation.
Managed text connections and pool providers accept `max_output_tokens` from 1 through 65,536.
The default of 16,384 leaves room for reasoning before visible output. The reservation estimate still uses at most 1,024 output tokens.
When a token limit prevents visible text, a tool loop retries once without tools.
Single requests with a positive limit below 16,384 also retry once.
Both paths double the limit within 16,384 to 32,768 and add both attempts to the same usage record.
The secretary can retry a length failure once within its existing answer deadline.
Lost responses and interrupted calls return `provider_outcome_unknown` and use the existing queue's bounded recovery.
Each replacement has a new invocation ID, `retry_of_id`, attempt number, limit, and recovery reason.

The initial ceiling is five attempts per recovery chain, including the first call.
This applies to persistent background stages as well as ordinary extraction.
The queue uses its existing backoff. Repeating a call within the same active lease cannot bypass it.

Unknown calls retain their estimated budget reservations with accounting state `held`.
Partial usage is recorded separately. It does not establish complete actual spending.
When a provider rejects a generation job with HTTP 429 and zero token usage (`provider_rate_limited`), the gateway settles the reservation to `0` without fabricating a `model_usage` row, triggers per-provider cooldown (`ratelimit.go`), and allows the worker to defer queued LLM jobs cleanly without exhausting attempts.

After the attempt limit, the job returns `provider_recovery_exhausted` and pauses.
If a budget cannot cover recovery, it returns `provider_recovery_budget_exhausted` and pauses.
Records show the underlying limit reason. Neither state silently starts a new recovery chain.
Already completed segments and accepted data remain available.

The existing owner command `retryJob` can authorize a new bounded recovery allowance.
The new chain links to the paused call and retains the owner's retry request ID.
An automatic lease change cannot clear a terminal pause.
This batch does not add a new manual recovery interface.

## 2 HTTP Interfaces

Authentication uses an owner session or an applicable Bearer token.
The service binds the owner scope. External principals use explicit grants.
Connector tokens can write only to their connector.

| Interface | Purpose |
|---|---|
| `POST /v1/session`, `DELETE /v1/session` | Start or end an owner session. |
| `GET /v1/workspace` | Read workspace state, revisions, processing status, daily budget total, and `budgetBreakdown` (`total`, `settled`, `held`, `apiSettled`, `subscriptionEst`, `cacheSavings`). |
| `POST /v1/workspace/commands` | Execute a command with `requestId` and applicable revision checks. |
| `POST /v1/desk/turn`, `GET /v1/desk/turns`, `GET /v1/desk/progress/{requestId}` | Execute a multi-turn secretary turn (`150s` model budget across up to 6 dynamic tool rounds / 8 hard cap, `170s` HTTP handler timeout, `4m` turn budget, cache-preserving self-check with tool findings; returns optional `bubbles`, `teamSummary`, `teamSteps` with per-step `reason` notes, and bounded failure diagnostics), read conversation history, or poll live owner-scoped first-round/multi-round tool progress while waiting. |
| `DELETE /v1/desk/smoke/{id}` | Clean an identified check-only group. |
| `GET /v1/workspace/schedule`, `/in-progress` | Read timed work or untimed task progress. |
| `GET /v1/workspace/activity/day` | Read one local day (or one DST-safe elapsed hour `?hour=N`) of owner activity, per-hour `hourly` rollups, cost, reasons, and explicit gaps. |
| `GET/POST /v1/workspace/self/memories` | Search or create [assistant memories](#assistant-memory). |
| `GET/PUT /v1/workspace/self/state` | Read or replace the mood and concerns card. |
| `GET/PUT /v1/workspace/self/settings` | Read or replace assistant memory settings. |
| `GET /v1/workspace/self/dream/status` | Read the latest review and all open questions. |
| `POST /v1/workspace/self/dream/run` | Queue a review for the current local date. |
| `POST /v1/workspace/self/dream/clarifications/{id}` | Set `state` to `resolved` or `dismissed`. |
| `GET /v1/workspace/self/curiosity/status` | Read the latest run status, daily usage and unanswered suggestions. |
| `POST /v1/workspace/self/curiosity/run` | Queue public reading with an optional `topic`. |
| `POST /v1/workspace/self/curiosity/nudges/{id}` | Set `state` to `shown`, `liked` or `dismissed`. |
| `POST /v1/workspace/self/reset` | Withdraw assistant memories and reset the card. |
| `GET/PUT /v1/workspace/memory-policy` | Read or update rule-level memory governance (`owner_memory_policy`, `071`): 3-layer forgetting curves, group decay overrides, global trust gates, and sensitivity/privacy firewall rules with live heat preview. |
| `GET`, `PUT /v1/models/decision` | Read or replace the owner's [JEV settings](#openrouter-decisions). Responses omit credentials. |
| `POST /v1/models/transcription/test` | Test the selected transcription provider with 0.5 seconds of synthetic silence. Only the owner can run this test. |
| `POST /v1/models/decision/test` | Test the saved decision model with a synthetic invoice. Return latency, resolved model, choice and probabilities. Only the owner can run this test. |
| `GET /v1/workspace/usage`, `/usage/calls`, `/usage/calls/{id}` | Read usage trends, paginated calls (with optional `runId` filter), or one call by ID (including prompt-cache tokens and savings). |
| `GET /v1/workspace/model-calls/{id}/payload` | Inspect full captured system prompt, user context/input, output schema, raw response, `toolTraces` (including sanitized `reason` notes and `errorDetail`), and error details (`068_model_call_payloads.sql`). |
| `GET /v1/workspace/roles`, `GET/PUT /v1/workspace/roles/{key}` | Read worldlines and silent background roles with embedded prompts and 7-day cache statistics. Update names, badges, provider settings and standing rules. |
| `GET /v1/workspace/skins` | List [skin packs](#companion-skins) in `skins` and read the active `skinId` and `worldlineSkins`. |
| `PUT /v1/workspace/skins/active` | Replace the owner's skin selection and project mapping. |
| `GET /v1/workspace/skins/{id}/assets/{file}` | Read a validated PNG, JPEG or WebP image. The response permits public caching for one hour. |
| `GET/PUT /v1/workspace/situation` | Read or pin the owner's Who/Where/What situational anchor and 3-layer (`L1`/`L2`/`L3`) prompt-cache layout (`069`). |
| `GET /v1/workspace/orders`, `GET /v1/workspace/shops`, `GET /v1/workspace/items/{id}/dossier` | Read courier-style delivery orders with cache receipts and routing decisions, 0-LLM area/shop directory, and 6-element (`when`/`where`/`who`/`origin`/`journey`/`outcome`) task dossiers. |
| `GET /v1/workspace/tidy-decisions` | Read paginated background date-review decisions across days with counts and undo eligibility. |
| `GET /v1/workspace/background`, `/input-coverage` | Read constrained stage health and active source/import coverage gaps. |
| `GET /v1/workspace/handover`, `/deadlines`, `/assistant-requirements` | Read current-state information. |
| `GET /v1/workspace/memory-groups`, `/memory-groups/{key}/memories` | Read memory groups and paginated members. |
| `GET /v1/workspace/memories`, `/memories/{id}`, `/memory-facets` | Search memory, read one memory, or read filter values. |
| `GET /v1/workspace/projects/{id}/handover`, `/timeline` | Read project status or plan. |
| `GET /v1/workspace/versions/{kind}/{id}` | List [object versions](#object-history) with attribution and change counts, newest first. |
| `GET /v1/workspace/versions/{kind}/{id}/diff?from=A&to=B` | Compare any two version numbers in the specified order. |
| `POST /v1/workspace/versions/{kind}/{id}/restore` | Apply `version` with an optional `reason` and append a new version. |
| `GET /v1/workspace/conflicts` | Filter by `kind`, `id` and `state`. The default state is `open`. |
| `POST /v1/workspace/conflicts/{id}/resolve` | Select `current`, `incoming` or `custom` in `choice`. Send `customText` for a manual merge. |
| `GET /v1/workspace/documents/{id}/versions`, `/versions/{version}`, `/diff` | Read document history and differences. |
| `GET`, `POST /v1/workspace/items/{id}/files` | Read or add workspace files. |
| `DELETE /v1/workspace/items/{id}/files/{sourceId}` | Remove a workspace file. |
| `GET /v1/workspace/export` | Export records or selected training samples. |
| `POST /v1/memory/sources` | Store a versioned text source. |
| `GET /v1/memory/sources/{id}` | Read source content and processing state. |
| `GET /v1/memory/sources/{id}/conversation` | Read neighboring messages on the same branch. |
| `POST /v1/memory/attachments` | Store an attachment. |
| `GET /v1/memory/sources/{id}/attachment` | Download the authenticated source original. |
| `POST /v1/memory/commit`, `/correct`, `/delete`, `/use` | Write structured data, correct data, delete data, or record use. |
| `POST /v1/memory/recall`, `/expand` | Retrieve references or expand their data and evidence. |
| `POST /v1/memory/summary`, `/activity` | Request a dependent summary or set activity parameters. |
| `GET /v1/memory/capabilities` | Read available capabilities and configuration gaps. |
| `GET`, `POST /v1/connectors`, `DELETE /v1/connectors/{id}`, `POST /v1/connectors/test`, `GET .../items`, `POST .../sync` | Read, configure, live-test, manually sync, inspect synced items, or delete native & generic input channels (`email_imap`, `calendar_ics`, `yufolo`, `im`, `phone`, `webhook`, `poll`, `folder`). |
| `GET /v1/connectors/x/status`, `PUT .../config`, `POST .../auth-url`, `GET .../callback`, `POST .../test`, `DELETE .../connection` | Configure, authorize, verify, or disconnect a [read-only X account](connectors.md#10-read-only-x-twitter-connector). |
| `POST /v1/connectors/x/sync`, `GET .../sync-progress`, `GET .../items` | Import enabled X streams, check progress, or list stored records. The `scout_check_x` tool can refresh streams before a search or overview. |
| `GET /v1/connectors/google/status`, `PUT .../config`, `POST .../auth-url`, `GET .../callback`, `POST .../sync`, `GET .../sync-progress`, `GET .../messages`, `GET .../calendars`, `DELETE .../connection` | Manage multi-account Sign in with Google OAuth 2.0 + PKCE direct Gmail & multi-calendar sync, live progress, and synced inbox inspection. |
| `POST /v1/connectors/email/import`, `POST /v1/connectors/calendar/import` | Directly import `.eml`/text emails (with assignment Studio detection) or `.ics` calendars into Conflict Radar. |
| `GET`, `POST /v1/signals`, `GET`, `POST /v1/places/geofences` | Record/query 0-LLM multimodal companion signals and manage Haversine geofences. |
| `GET /v1/workspace/suggestions`, `POST .../suggestions/{id}/{accept\|dismiss}`, `GET /v1/workspace/calendar` | Manage proactive arrival/assignment suggestions and view external calendar events + schedule conflicts. |
| `GET /v1/workspace/knowledge/tree`, `.../node`, `.../graph`, `.../subgraph`, `.../path`, `.../search`, `POST .../edge-evidence`, `POST .../relations/{id}`, `GET .../export.zip` | Read virtual Markdown knowledge repository (including `organizations/`), node dossiers (with typed relations & selectors), versioned-cached ego-debiased PMI constellation graph (`includeSelf`, `until=YYYY-MM`), full-DB 1–2 hop investigation subgraph, weighted Dijkstra shortest path + pgvector semantic bridge, full-DB entity search, grounded edge evidence snippets, one-click relation correction (`confirm`/`reverse`/`update`/`delete` with permanent suppression), or Obsidian/GitHub `.zip` archive. |
| `GET /v1/workspace/persona` | Only the owner can read the current mirror, evidence previews, and statistics. This read makes no model call. |
| `POST /v1/workspace/persona/refresh` | Only the owner can request synthesis. Errors include 409 for concurrent refresh, 429 for rate limits, and 503 for an unavailable provider. |
| `GET /v1/workspace/knowledge/insights`, `POST .../insights/{id}/feedback`, `POST .../insights/{id}/act`, `POST .../weave`, `POST .../detective/run` | Inspect criminological/behavioral detective insights (`active`/`confirmed`/`resolved`/`dismissed`), confirm/dismiss/resolve/reopen insights, promote an insight directly into a workspace task, and trigger guarded on-demand AI graph weaving or detective scans through `modelcall.Gateway` (returning `409` if in-flight, `429` if rate-limited, `503` if model unconfigured). |
| `GET /v1/workspace/knowledge/audit`, `POST .../audit/ai`, `POST .../curate`, `POST .../proposals/{id}/{apply\|dismiss\|undo}` | Run 0-LLM or single-call production AI semantic ontology audits and apply/undo reversible graph curations. |
| `POST /v1/workspace/knowledge/audit/unknowns` | Preview or apply [unknown entity cleanup](#unknown-entity-cleanup). Only the owner can run this operation. |
| `GET /v1/models/embeddings/shadow` | Read the active store, model, vector counts, current coverage and batch status. Only the owner can use these three routes. |
| `POST /v1/models/embeddings/shadow/start` | Queue missing current revisions for asynchronous embedding. Supply `{"providerId":"shadow"}` to select a configured Gemini embedding provider. |
| `POST /v1/models/embeddings/shadow/cutover` | Send `{"target":"halfvec3072"}` after coverage is complete. Send `{"target":"legacy"}` to restore the default provider and legacy vectors. |
| `GET /v1/models`, `GET/POST /v1/models/accounts`, `DELETE /v1/models/accounts/{id}`, `GET /v1/models/accounts/{id}/models`, `GET/POST /v1/models/openai`, `POST /v1/models/embeddings/rebuild`, `GET/POST /v1/models/pool`, `DELETE /v1/models/pool/{id}`, `POST /v1/models/pool/{id}/test`, `PUT /v1/models/routing`, `POST /v1/models/routing/preview`, `GET/PUT /v1/models/search`, `POST /v1/models/search/providers`, `DELETE /v1/models/search/providers/{id}`, `POST /v1/models/search/providers/{id}/test`, `POST /v1/models/search/test` | Manage Tier-3 provider accounts & subscriptions (with live remote model discovery across Codex, SIWC, OpenRouter, Gemini, Anthropic, OpenAI-compatible relays, and Ollama/local engines), Tier-2 multimodal models (`chat`, `embedding`, `transcription`, `decision`, cleaning up `workspace_agents` via `CleanupDeletedAgent` on delete), live model probes, Tier-1 multi-modality routing, embedding rebuilds, and external web search providers (managed under `/inputs`). |
| `/v1/chatgpt/account`, `/login`, `/logout`, `/limits`, `/models` | Manage the Codex channel. |
| `/v1/chatgpt/direct/account`, `/login`, `/callback`, `/select`, `/logout` | Manage the optional direct channel. |
| `/v1/notify/config`, `/push-subscriptions`, `/telegram`, `/test`, `/notices/{id}/dismiss` | Manage notification delivery. |

Full route methods and optional interfaces are in the [HTTP package](../internal/httpapi/).
Command types are in [Frontend Actions](../web/src/store/actions.ts).
`expectedRevision` is not a universal lock for each command. Examine the command's actual validation path.
Legacy `/v1/desk/answer`, `/v1/desk/route`, and `/v1/models/decision` were removed on 2026-10-10. The secretary uses `/v1/desk/turn`.

### Privacy drawers

Each memory has a `sensitivityScore` between 0 and 1, a `privacyDrawer`, and a `privacyManual` flag.
The default drawers are `public` below 0.20, `work` from 0.20, `private` from 0.55 and `vault` from 0.85.
The rules use local pattern matching. They can miss sensitive content.
Mentions of passwords, passphrases, payment cards, bank accounts and passports score 0.72 (`private` by default).
Discussion of a vault, API key or access token alone does not trigger vault protection.

The service assigns 0.96 and `vault` for these signals.

- Explicit markers such as `[vault]`, `#vault`, `strictly confidential` and recovery phrase labels.
- Private key headers, recognized token formats, and credential assignments with at least four characters in the value.
  The check excludes common placeholders and status messages such as "password is required".
- US Social Security numbers with hyphens and 18-character Chinese resident IDs with a date pattern.
- Account, card and government ID labels followed on the same line by a code with at least four digits.
- Unlabeled payment card numbers with 13 to 19 digits, a recognized issuer prefix and a valid Luhn checksum.
- Medical diagnosis phrases. General system diagnostics do not trigger vault protection.

The number checks ignore URLs and UUIDs.
The owner can set `sensitivity.drawerThresholds` with `workMin`, `privateMin` and `vaultMin` in increasing order.
Personal data and recognized secrets retain their minimum protection.
The memory policy response includes `drawerThresholds` and `drawerCounts` for active owner records, including sources.

Use the `drawer` query parameter to filter the memory list.
Send the `setMemoryPrivacyDrawer` command with `requestId`, the memory `id`, and `drawer` to move a record.
The move sets `privacyManual` and writes a `memory_privacy` entry to `object_versions`.
Later automatic scoring preserves the move. Linked evidence keeps its own restrictions.
A background job blocked by `vault_cloud_blocked` waits without automatic retries.
When the owner moves the record outside the vault, the service queues those jobs again and resets their attempt counts.

For cloud agents, the secretary and deputy omit earlier exchanges and evidence that depend on vault records.
Team source searches also exclude vault records. The owner can still read the saved exchanges.

The gateway checks record references before submitting a new call.
A vault reference requires a local or LAN HTTP model and disables search and tool callbacks.
The gateway records `vault_cloud_blocked` before any reservation if the provider is remote.
For a blocked call, the gateway saves only `request_meta.privacyBlocks` in the payload row.
The response can therefore set `hasPayload` to `true` even when the gateway sent no request and saved no prompt text.
Butler rejects outgoing vault material with `vault_outbound_blocked`.

### Local MCP access

Only the owner can manage keys under `/v1/workspace/mcp-keys`.
Use POST with `name`, a nonempty `allowedDrawers` array and optional `allowWrite` (default false).
Save the returned `token` immediately. GET lists key metadata. DELETE with `/{id}` revokes a key.
The database stores a SHA-256 digest and a short display prefix.

Send JSON-RPC 2.0 requests to `POST /mcp` with the MCP key as a Bearer token.
The endpoint accepts loopback peers by default. Set `PCAS_MCP_ALLOW_NON_LOOPBACK=1` only for an intended network deployment.
Keep reverse proxies from forwarding external requests to a loopback listener.
For stdio, run `pcas mcp` with `PCAS_MCP_KEY` or `--key` and the migrated database in `PCAS_DATABASE_URL`.
Set `PCAS_MCP_URL` to proxy the frames to a PCAS endpoint instead.
The server accepts protocol versions `2025-03-26` and `2024-11-05`.

- `recall_memories` and `search_memories` match owner and external memory text within the key's drawers.
- `list_projects`, `get_project_context` and `list_tasks` require the work drawer. The server omits handover sentences when it cannot verify their evidence.
- Write keys add `create_task`, `update_task_status`, `toggle_checklist_item`, `append_task_note` and `save_memory`.
  Task changes check the current version. A requested memory drawer cannot lower automatic protection.
  Each applied write returns an `actionId` for the owner's `undoAction` command.
  Undo of a saved memory withdraws its unchanged claim and source. Object history retains the MCP actor.

### Assistant memory

Only the owner can use the `/v1/workspace/self` routes.
Each record has an immutable `memory_origin`. Owner queries include `owner` and `external` records.
The assistant stores its own notes as `system_self` claims. An entity dossier lists matching notes in
`selfNotes`. These notes do not contribute to owner recall, handovers, persona analysis or graph paths.

To create a note, send `text` and a `kind` of `shared_experience`, `feedback_taste`, `independent_view`,
`dream_journal` or `curiosity_note`. Optional `entityIds` link active entities in this workspace.
Use `worldlineProjectId` to associate a note with a project.
Search returns `items` and accepts `q`, `kind`, `entityId`, `projectId`, an inclusive RFC 3339 `since`
and `limit` (default 50, maximum 500). Storage also accepts a query embedding for similarity search.

The state card contains `mood`, `concerns`, `activeOpinions` and `recentSpark`.
Each concern or opinion has a `text` field. The first write in each six-hour period freezes
`bucketSummary` until the next period. Periods start at 00, 06, 12 and 18 in the owner's local time.
Settings default to a disabled mood tail, dreams enabled at 03 local time, curiosity disabled,
a daily curiosity budget of $0.05, two runs per day and the `default-minimal` skin.

Both run routes return the number of jobs `queued`. The queue admits one pending job per owner and stage.
The daily review runs up to 45 minutes after the configured hour. A manual review uses the same local date.
The first review covers the previous local day up to the start of the review.
Later reviews cover activity since the previous completed or skipped review.
To bound model input, the review uses the latest 60 turns, 12 edit pairs and 100 active entity hints.
With no turns or edits, the worker records a skip without a model call.
The worker saves an owner summary and up to three assistant notes in one transaction.
A contradiction opens a question. Resolving it leaves existing statements unchanged.

Curiosity requires explicit enablement, including for manual runs.
The hourly check uses synced X posts and can use a public hashtag for search.
Manual topics and hashtags pass through the same privacy filter.
The search gateway permits public GET providers only. The page reader checks each redirect and destination.
The worker removes instructions from external text and rejects unsafe digest fields.
Each run requires at least $0.01 of remaining daily budget before discovery.
The gateway checks the selected model estimate against usage and outstanding reservations before submission.
Search providers have no configured per-query price. The gateway records these requests at zero estimated cost.
At most one suggestion per local day can accompany a note with relevance of 0.75 or higher.
A like or dismissal creates one private feedback note.

Send `{"mode":"all"}` to withdraw every active assistant record and clear the card.
With `{"mode":"since","since":"2026-01-01T00:00:00Z"}`, the service withdraws records created
at or after that instant and restores the last card version saved strictly before it.
The response gives the `withdrawn` count and `restoredVersion`. A zero version indicates a blank card.
Both modes preserve owner and external records and retain the card history.

### Companion skins

The [loader](../internal/workspace/skins/loader.go) reads `PCAS_SKINS_DIR/<id>/skin.json` at startup.
An empty setting selects only the built-in `default-minimal` pack.
The directory name must match the pack ID.
The loader skips invalid manifests and limits each manifest to 1 MiB to bound startup memory.
Place public images in the pack's `assets` directory.
The service rejects symbolic links, nested filenames, mismatched media types and files above 5 MiB.

The owner sends a `skinId` and an optional `worldlineSkins` object that maps project UUIDs to keys in the selected pack.
Omitting the object clears the mapping.
Without a settings store, reads use the default skin and valid writes return HTTP 501.
A missing pack also falls back to the default skin.

The roster includes `activeSkin` and reports `executionMode` for each role.
The hall and project roles use `worldline`. Background roles use `silent_subthread`.
A direct project entry in `worldlines` takes precedence over a selected key.
For a selected key, `worldlines` takes precedence over `worldlinePresets`.
The service applies saved role overrides last.
When provided, the worldline enters the static context prefix as quoted presentation data.

### Object history

Only the owner can read, compare, restore or resolve a version.
Use the item, entity or claim UUID for `work_item`, `entity` or `claim`.
Use the project UUID for `project_handover` and the owner UUID or `self` for `global_handover` or `self_state`.
The owner can open `历史版本` from an item, the handover, a statement or a graph entity.
Projects provide a separate handover history.

The version list defaults to 50 entries. The maximum `limit` is 500 to bound comparison work per request.
The latest version number gives the total. The slider and comparison routes also accept versions outside the list.
The first version records the live content at migration or creation.
Later entries identify the actor, reason and available source, turn and quotation.
A restore requires a live object and preserves all previous versions. Deletion and undo retain the history.

For a single item edit, send either `baseVersion` from history or `expectedItemVersion` from the item’s `recordVersion`.
The server applies a stale edit to its original content and merges independent fields, paragraphs and checklist entries.
When both writers change the same content, the server retains both candidates and leaves the current choice in place.
Statement edits can send `expectedClaimVersion` from the statement’s `recordVersion`. Entity type edits can send `expectedEntityType` from the graph node.
Both editors also accept a history `baseVersion`. When a concurrent type change prevents a retype, the server retains the competing candidate and returns HTTP 409.
A handover refresh compares against the version at call preparation when a saved call identifies that time.
The project handover keeps each sentence with its evidence.

Keeping the current candidate closes the conflict without changing the object.
Accepting the incoming candidate or editing a candidate creates a new version.
A subsequent change to the disputed field blocks an outdated replacement.
The server rejects a second resolution of a closed conflict.

### Gmail historical backfill

The Gmail settings drawer asks for confirmation before it enables, starts, restarts, or extends backfill for one account.
The confirmation estimates extraction costs at $0.015–$0.02 per new message. The service limits the number of imports.

- `backfillWindowDays` defaults to 365. Positive values stay within 30–3650 days. Only `-1` selects all years. Gmail excludes spam and trash.
- Re-enabling backfill, changing the effective window, or setting `resetBackfill` clears the cursor and counters.
- An interrupted batch counts successful imports and keeps its cursor for retry. Upgrades discard legacy all-time cursors but keep previous counts.
- `backfillMaxImports` defaults to 300 and cannot exceed 5000. Each history request lists at most the remaining allowance.
- When `backfillCapReached` is true, scheduled sync keeps the cursor and continues incremental sync (default 30 days). Raise the cap to resume.
- For messages older than 30 days, backfill keeps filenames and skips attachment downloads unless both `backfillAttachments` and `syncAttachments` are enabled.
  These messages do not create automatic tasks.

### Connector access

Google OAuth callbacks require the state cookie from the browser that requested authorization.
X refreshes OAuth tokens with five minutes or less remaining before sync.
Search providers reject redirects and check resolved addresses before connecting.
Local providers can use private networks. Metadata, link-local, multicast and shared address ranges remain blocked.

### Detective insights

Graph weaving, Detective runs and AI ontology audits allow 90 seconds for processing within a 95-second request deadline.
The Archivist checks each supporting statement and source against the agent and destination before returning a relationship or insight.
The turn or run tracks every returned evidence version, including versions without a preview.
Retired memory searches enforce the same grants, project boundaries, exclusions, memory kinds and sensitivity rules as current searches.

When other behavioral patterns qualify, the [Detective](memory-architecture.md#graph-detective) keeps at most one expiry candidate per scan.
A manual Detective scan returns only active insights. The drawer checks the state before it displays each card.
Each deadline selects at most one primary entity and an optional partner. The Detective excludes areas and the owner.
It selects evidence from the triggering claim first, then from the same source and related text.
The expiry key uses the primary entity and the claim, source, or normalized subject.

For insights of the same kind, the Detective compares claim and source IDs.
A match requires at least two references in each set and 60% overlap in the smaller set.
The highest scoring candidate wins within a scan. Confirmed and dismissed matches prevent new cards.

A confirmed or dismissed expiry also blocks the same triggering claim, the same entity pair, or 50% overlap for the same primary entity.
An active match receives the update in place. This also applies to expiries for the same entity within three days.
Lists hide duplicate cards and prefer a specific entity, then the most recent update. The database retains the original feedback.

### Butler actions

The [Butler service](../internal/workspace/butler/) uses [migration 075](../internal/postgres/migrations/075_butler_draft_actions.sql).
The following owner-only routes start at `/v1/workspace/butler/actions`.

| Method and suffix | Result |
|---|---|
| `GET` | List up to 200 actions. Drafts, approvals, pending sends, failures and uncertain deliveries precede closed history. Newest actions appear first within each group. |
| `POST /patrol` | Queue eligible work. HTTP 202 returns the new job count in `queued`. |
| `POST /{id}/edit` | Replace `draftBody`. Supply 1–1,200 characters so the complete body fits on a Telegram card. |
| `POST /{id}/approve` | Explicitly approve the displayed reply for one Gmail submission. |
| `POST /{id}/ignore` | Close the alert or draft without sending. |
| `POST /{id}/task`, `POST /{id}/handled` | Create a linked task or acknowledge a bill. Both record `approved` and `executedAt`. |

If a rewrite fails validation twice, the Butler returns the original draft for review and retains the edit instructions.
Each action POST requires the current `revision` and `callbackToken` in JSON. Stale approvals return HTTP 409.
An unconnected [sender](connectors.md#separate-gmail-sender-for-butler) leaves the draft in `awaiting_approval`.
Approval locks the version before `approved` and `sending`. Gmail acceptance records `sent` and the message ID.
A rejection records `failed`. Ambiguous submissions record `uncertain`. No worker retries an outbound email.

The worker checks every 30 minutes. A valid `PCAS_OWNER_ID` limits the Butler patrol to that owner.
Otherwise, the worker reads the current workspace owners before each patrol and checks each owner separately.
It considers the next 14 days of deadlines and the last 14 days of local mail.
Only the latest imported message per account and thread can qualify. An unsynced reply can be missing.
Butler treats payment failures and low balances as bill alerts even when the message asks a question.
For a relevant inquiry with billing or expiry signals, Butler accepts an empty draft with a valid rationale as an alert.
The same deadline window applies. Alerts have no reply address, thread headers or draft body.
The queue combines duplicate work by source version or deadline window. Stored actions also prevent repeat alerts.
Each call includes up to 3,000 text characters and the omitted count to bound context.
The `memory.butler` stage uses the Butler role, daily background budget and maintenance reserve.
The ten-call hourly limit bounds patrol and rewrite costs. Excess jobs wait for available capacity.

## 3 Execution and Evidence

Secretary requests use request identities and conversation ordering.
Actions resolve server-supplied aliases. A model must not invent database identifiers.
The action path validates the result and records actual changes for undo.
Home date closure and secretary date closure share `completeDeadlineTx`.

That function marks a memory version. It does not delete the memory.

Source context keeps speaker, branch, statement time, and version.
The neighboring-message interface defaults to seven messages and permits up to twenty.
Model evidence expansion reads up to four source windows in 10,000 characters.
Each message excerpt is limited to 900 characters.
Clipped or unavailable context supplies a coverage gap.

These values are implemented in [Evidence Context](../internal/postgres/evidencestore/evidence_context.go).
The model must not treat an excerpt as the complete conversation.

The secretary reads item snapshots, document versions, and access checks in batches during preparation.
For ordinary text turns, the secretary checks whether the selected provider can use tools to follow evidence pointers.
Without tool support, the secretary supplies bounded excerpts directly.
The secretary skips JEV and supplies full memory metadata and excerpts directly when fewer than three dynamic candidates total at most 1,400 characters.
The [JEV review](../internal/contextbuilder/jev.go) considers up to 32 dynamic candidates (alternating ranked claims and up to 12 source excerpts within a 7,200-rune pre-review excerpt budget) using permanent per-owner pointer IDs (`M<n>` claims, `S<n>` sources, and typed entity pointers `AR<n>`/`PJ<n>`/`TP<n>`/`PE<n>`/`OR<n>`/`PL<n>`/`E<n>` plus fixed `SF:*` self pointers from `memory_records.short_id`).
It keeps up to six summaries and opens up to two originals. Stable rules and deadlines remain available.
The secretary shares 1,400 characters across opened original excerpts and conversation windows to bound the initial answer context.
When JEV succeeds, L4a dynamic candidate groups (capped at 12) are purified strictly from JEV-kept memories without altering the BP2 L2b hierarchical directory tree (`Area` → active `Project` / up to 4 core `Topic` children + up to 3 cross-chapter `→` graph links). Both `memoryPlan.groups`, `archivist_browse_group`, and `archivist_investigate_graph` resolve typed permanent entity pointers cross-turn (while remaining backward compatible with `E<n>` and legacy `G<n>`).
If `reader:plan` selects a memory shortened by the 90-character summary limit, the secretary supplies its full text under the same alias.
The secretary requests `selfcheck` for new evidence after drafting, risky actions, or actions with missing key information.

Before a global identity lookup, PCAS checks the subject name against the original source.
Only a unique active typed match can replace a source-local identity. Local lookups follow active merges.
The [ontology curator](../internal/workspace/ontology_identity.go) proposes merges or type changes for `unknown` entities when evidence agrees. Ambiguous cases remain unresolved.

The source write and work event share a transaction.
Workers commit with a lease and fencing token.
Derived results keep dependencies. Reads and result application check the applicable current versions and access.

Attachment parsing releases database connections during file and model work.
Before saving a result, the worker checks the original version and reuses any result another worker saved.

Deletion removes source suggestions and clears the owner's stored mirror, statistics and persona call bodies.
Uncited observations can contribute to the statistics.
Deletion follows scope and clears affected copies. Blocking markers contain no source text.
Training exports keep the selected samples and versions.

### OpenRouter Decisions

When an OpenRouter shared key is available, the secretary uses `typesafe/jev-1.14` for `reader:jev` by default.
The gateway selects `openrouter-decision` only for the `jev-sieve` review. The chat pool excludes this provider.
A [local canary](memory-benchmark.md#compare-a-local-jev-adapter-and-roll-it-out) can take the review first.
A local shadow can compare its results with the decision model.
Disable the decision model to restore the usual reader routing, including any archivist preference.

In Settings → Models, open the JEV card to change the model or disable this route.
The private `model-api.json` file stores the optional `decision` object.
Set `enabled` to `false` to keep the route off across key changes.
The `model` field accepts a preset or a custom slug.
A blank `api_key` inherits the shared key. To retain an existing override for the same endpoint, send `keep_key: true` on update.
The retired desk router's key-only file entry cannot activate Decisions.

The default `base_url` is `https://openrouter.ai/api/v1`.
PCAS sends one request to `/api/alpha/decisions` on that origin. A URL ending in `/decisions` selects the exact endpoint.
Use only trusted endpoints. The endpoint receives the effective key, the masked query and the candidate summaries.
The reader keeps a non-drop choice or a candidate with a drop probability of at most 50%.
It ranks summaries by increasing drop probability and opens retained originals by decreasing open probability.
The evidence review has 2.5 seconds for preparation and generation, including a possible TLS reconnect.
The local canary still has 300 ms. On review timeout, the secretary keeps the full evidence.

The gateway uses positive OpenRouter `usage.cost` values and the reported token counts.
The fallback `input_usd_per_million` rate is 0.042 for paid models and zero for `:free` models. Output tokens have no additional charge.
The interactive billing receipt and JEV trace preserve the returned cost. The usage and budget columns store six decimal places.

### Unknown entity cleanup

The Star Map curator shows the number of active, unmerged `unknown` entities in `metrics.unknownEntities`.
The sweep skips hidden entities and prioritizes visible entities with more current statements.
It checks normalized names, aliases, type indicators, and mention roles before it calls a model.
The sweep uses the existing ontology audit prompt and gateway for unresolved identities.

- Set `dryRun` to `true` for counts and up to ten sample proposals. A preview never saves proposals or changes entities.
- Set `useAI` to `false` to use only rules. By default, both preview and cleanup can incur separate model charges.
- The default `maxBatches` is 12. The service caps each request at 24 batches to bound interactive work.
- The rule pass checks up to `max(44 × maxBatches, 480)` unknowns. This preserves coverage even with a small model call budget.
- Each call includes up to 22 unresolved entities to stay within the 25-proposal output limit. These entities and their typed candidates share 80 slots.
- If the model is unavailable or the batch limit leaves candidates out, `aiIncomplete` is true. The sweep retains accepted proposals.
- Set `autoApply` to `true` to apply matching type changes and merges with confidence of at least 90%. Preview takes precedence.
  If another pending merge or type change for the same source also reaches 90%, the sweep leaves both for review.
- The result includes token usage, cost, duration, the updated report, and `remainingUnknowns`. Run another sweep to review remaining entities.

Each applied proposal stores its undo data in `entity_curation_proposals.snapshot`.
The curator uses `appliedProposalIds` in reverse order to undo the latest cleanup.
If a later change blocks undo, undo that change first. The applied tab also supports individual undo.

## 4 Current Processing Values

The values below come from code. They are not a new performance or model-quality guarantee.

Connector imports use the record title when the episode title is blank.
Within a batch, the first nonblank title wins. An untitled batch preserves the previous episode title.
For an untitled episode, keyword and vector indexing use a source title from the linked member versions.
If no nonblank text remains, the embedding job finishes without a provider call.

The [signal policy](../internal/connectors/signal_policy.go) distinguishes owner statements, personal communications, passive material and sensor readings.
Owner statements and personal communications remain eligible for extraction, subject to the [connector exceptions](connectors.md#input-signal-policy).
For passive material and telemetry, the extraction service records an empty result. Tokenization and embedding run independently.

For direct owner input, [extraction](../internal/interpretation/extraction/service.go) can use `associative_context` to resolve pronouns and speech recognition errors.
The [read-only queries](../internal/postgres/intakestore/source_context.go) exclude archive imports, historical branches and messages from other speakers.
To limit model input, they select up to 24 active entities with four aliases each and ten adopted or confirmed statements.
Only notes without a conversation can also include three Secretary exchanges and two notes from the preceding 45 minutes.
Extraction checks the dependencies of each reply and withholds outdated answers.
Only the current source can supply a verbatim quotation. Empty context adds no field to the request.

Source search and inventory scans recognize an X channel name with a stream marker, unless another connector is specified.
Both ignore single ASCII characters. A nonempty query without usable terms returns no matches.
For multiple terms, a match on one term shorter than four bytes needs a second match.
This limits incidental substring matches while allowing alternative keywords.

Migration `076` stores one [Owner Persona Mirror](memory-architecture.md#owner-persona-mirror) per owner.
To limit processing time, the dossier samples up to 3,200 current statements and sources.
It alternates between connectors and record kinds so large imports cannot displace small channels.
The query excludes assistant replies and prioritizes direct semantic statements across the six [biographical categories](memory-architecture.md#7-current-state-and-dates).
Within each group, newer records come first. Statistics report sampling exclusions in `omittedRows`.
The dossier selects up to five excerpts per life facet and reuses citations for matching excerpts.
To keep the encoded input within 26,000 characters, it reduces ranking depth, quote count and excerpt width together.
The dossier reports filtered observations and omitted ranking rows in `omittedRows`.
The background job waits at least six hours between builds and skips unchanged inputs for a current mirror.
Manual refresh admits six attempts per owner per rolling hour in each service process.

A withdrawn, superseded, retired, or restricted citation makes the mirror stale.
The service withholds stale prose and returns current statistics.
The Secretary and Deputy use only current briefs with permitted citations, including inline citations.
The service tracks brief and Detective evidence separately from the displayed cards.
A location block suppresses automatic location signals. A deputy also needs explicit access to the signal source and any linked place.
Latest decisions and verifiable facts take precedence over the mirror.
The [`archivist_read_persona` tool](../internal/workspace/teamtools/persona_tool.go) checks agent permissions and returns the mirror or computes statistics from visible evidence.
The tool registers statement and source aliases for citations. It makes no model call.

For an empty query, [`scout_check_x`](../internal/workspace/teamtools/x_scout.go) selects `overview` unless the caller requests `search`.
Overview filters the requested stream before selecting up to 1,000 recent visible sources to bound clustering time.
Counts, authors, and trends describe that sample. The response reports excluded records in `omittedRows` and links representative sources with `S` aliases.

The [deputy handoff](../internal/workspace/deputy/request.go) carries up to six request IDs with single-line topics, reference counts and stale evidence warnings.
Each topic uses at most 90 characters to fit all six pointers in the 4,000-byte history budget.
The recall query uses the topics without prior answers. The run retains current evidence dependencies.

[`consult_specialist`](../internal/workspace/teamtools/consult.go) accepts optional `refs` for memory, source and project aliases in the current session.
The tool shares 1,200 characters across the pointer digest to reserve space for the question. It counts omitted pointers.
Project checks read the permitted handover and up to six open task titles. The digest counts additional visible tasks.

[`archivist_deep_research`](../internal/workspace/teamtools/deep_research.go) returns a dossier without a specialist call by default.
It checks up to 24 memories, 12 sources, and 40 inventory headers.
The dossier includes channel counts, citation aliases, dated headers with promotional flags, up to 16 memories, and up to 10 excerpts.
The tool alternates between lists and omits entries that exceed the 7,000-byte JSON budget.
Compare the checked counts with the list lengths to identify omissions.

Channel counts can use one third of the budget. The tool reports excess channels in `channelsOmitted`.
With `synthesize=true` and evidence available, the tool requests one specialist report. It returns the dossier if synthesis is unavailable.

[Global handover selection](../internal/currentstate/handover/candidates.go) limits model input to 260 eligible memories by default.
It always retains pinned memories and evidence for requirements and deadlines, even when these alone exceed the limit.
The selector cycles through identity, goals, progress, opinions, tastes and other people before using remaining categories.
Within each category, it favors repeated statements, direct acquisition, durable facts, more distinct sources, more mentions and newer statements.
The nine sections can use 2,800 characters including headings. Longer results fail validation and the previous handover stays available.
Memory IDs break ties and determine reference order. The saved input records the number excluded in `omittedMemories` when selection removes candidates.

The Secretary and Deputy place identity, standing rules, persona, handovers, deadlines and the resident directory before live information.
The Secretary includes completed conversation turns in the prefix. It retains up to ten turns and drops four together when the next turn exceeds ten.
This keeps recent history available and limits how often earlier turns shift. The service records omitted turns under `history_context_limit`.
Automatic delegation sends up to six recent turns. The Deputy stores the byte boundary with its brief and recalculates it after memory refresh.
Live workspace information, handover staleness, overdue notices, recall and location follow the boundary.

When `CachePrefixBytes > 0`, the [gateway](../internal/modelcall/gateway.go) reuses the available answer provider from the same execution for `selfcheck`.
An explicit auditor provider takes precedence. The journal retains the auditor role.

The [router](../internal/ai/router.go) prefers low-cost `fast` models for routine background jobs.
The purposes are `organize`, `alias_scan`, `alias_confirm`, `extraction`, `date_tidy`, `topic_project`, and `compare`.
Role settings take precedence. Automatic routing ignores the general background pin for these jobs.
With automatic routing off, a fixed background provider takes precedence.
Otherwise the local preference selects an available local model before the fast tier.
The budget downgrade threshold still applies.

A positive `PCAS_DAILY_BACKGROUND_BUDGET_USD` sets a daily ceiling for background spending.
[Maintenance admission](../internal/workspace/settings/background_limit.go) also limits background spending to 80% of the daily allowance for selected jobs.
These jobs cover organization, comparison, alias scanning, project handovers, graph weaving, graph investigation, Butler patrols and persona synthesis.
This rule reserves capacity for interactive calls. A deferred job keeps its attempt count and waits until the next local budget day.

| Background stage | Calls per rolling hour |
|---|---:|
| Organization | 40 |
| Statement comparison | 40 |
| Entity comparison | 30 |
| Entity candidate scan | 6 |
| Global handover | 2 |
| Project handover | 10 |
| Effort estimation | 10 |
| Topic project judgment | 2 |
| Date review | 30 |
| Graph Weaver | 20 |
| Graph Detective | 4 |
| Butler patrols and rewrites | 10 |
| Owner Persona Mirror | 2 |

[Background Budgets](../internal/postgres/budgetstore/budget.go) and [Stage Limits](../internal/app/stagelimits/) give these limits.
Unused capacity is not transferred between stages. Excess work is deferred.
Do not copy a previous phase's total as the current total.
This reference does not establish the rationale or complete omission accounting for each limit.

Date review checks unresolved dates, recurring arrangements without a clock time, dates more than one day past, and future duplicate-title deadlines (`duplicate` class, migration `070`).
It records a decision per memory version and class.
It shows up to forty task titles and twenty idea titles to the model.
It clips source and memory text at 1,200 characters and counts clipping.

[Entity comparison rule 3](../internal/interpretation/comparison/service.go) rescans alias candidates for possible speech recognition errors.
A similar name alone cannot trigger a merge. The comparison must confirm the identity against current evidence.
This change does not advance the statement comparison rule.

Memory organization uses `organize.RuleVersion = 4` to classify `memory_layer` (`semantic`/`episodic`/`reference`) and screen unprotected legacy noise (`noise_third_party`, `noise_ephemeral`, `noise_machine`, `noise_promo`) into soft-retired `claims.retired = 'noise'` with `retired_reason` and undoable `action_log` entries, without blocking `memory.compare` on already-organized memories (`kernel.OrganizeComparisonReadySQL`).
Statement comparison strips `refs`/`fingerprint` from LLM payloads, uses linear adjacent + pgvector cosine k-NN (`< 0.28`) semantic blocking on broad `kind='area'` groups, supports `episode_fold` (`retired='folded'`), logs grouped multi-entry `action_log` batches for atomic undo with durable restore markers, and pauses repeatedly invalid batches via a monotonic 3-strike 24h+ circuit breaker (`compare_circuit_open`).

The prompt contains age-based guidance. Its decision quality is under review.
See [Date Review](../internal/postgres/statestore/date_tidy.go) and [Date Review Domain](../internal/currentstate/datereview/).

Automatic topic projects use a minimum of ten current memories, a goal, and a date.
The model checks existing project meaning before creation.
The daily creation limit is four. Excess work can continue on a subsequent day.
See [Topic Projects](../internal/postgres/workspacestore/topic_projects.go) and [Topic Project Domain](../internal/workspace/topicproject/).

Start-date calculation uses four work hours per day and excludes weekends.
The user estimate is kept. See [Effort](../internal/postgres/effort.go).
These implementation values can change through an approved behavior change.

### Privacy drawers and local MCP

[Migration 084](../internal/postgres/migrations/084_privacy_drawers_and_mcp_keys.sql) assigns every owner memory record a `sensitivity_score` (`0..1`), `privacy_drawer` (`public`, `work`, `private`, `vault`), and `privacy_manual` override flag.
Non-local cloud calls and outgoing Butler replies pre-filter `owner_vault_refs` and fail closed with `ErrVaultCloudBlocked` if a `vault` reference reaches the gateway; workers park blocked jobs without retry loops until the record moves out of `vault`.

Owner-managed MCP keys (`GET`/`POST` `/v1/workspace/mcp-keys`, `POST /v1/workspace/mcp-keys/{id}/revoke`) scope local stdio (`pcas mcp`) and loopback HTTP (`POST /mcp`) sessions to granted drawers (defaulting to `public` + `work`, never exposing `system_self`), and record all MCP writes in `object_versions` (`actor = 'mcp'`).

### Multimodal `halfvec(3072)` shadow embeddings

[Migration 085](../internal/postgres/migrations/085_multimodal_halfvec_embeddings.sql) stores 3072-dimensional `halfvec(3072)` vectors (`embeddings_half` with HNSW `halfvec_cosine_ops`) alongside legacy `embeddings` during shadow backfills (`GET /v1/models/embeddings/shadow`, `POST /v1/models/embeddings/shadow/start`, `POST /v1/models/embeddings/shadow/cutover`).
Gemini Embedding 2 separates modalities strictly: text requests send `RETRIEVAL_DOCUMENT` (with optional `title`) or `RETRIEVAL_QUERY`, while binary `image`/`audio`/`pdf` parts never carry text headers.

### Observe v4 Cache X-Ray and replay bundles

Owner-only endpoints `GET /v1/workspace/model-calls/{id}/cache-xray` (`pcas.cache-xray/v1`) and `GET /v1/workspace/usage/calls/{id}/replay` (`coyume.replay/v1`) compare prompt breakpoint segments (`BP1`, `BP2`, `BP3`, `Tail`) against scoped baselines and produce DB-agnostic slow-motion replay bundles with redacted `vault`/`private` previews, 1-hop terminal `system_self` leaf edges, and multi-round tool-loop transcripts.

The default replay shows the request, recalled items, recorded associations, JEV decisions, prompt placement and each tool round on one fixed plane. Background points correspond to visible nodes in the current workspace graph. These gray links show current relationships and may differ from the graph at the time of the call. Only recorded paths carry pulses. The unified map places entities at their current library overview coordinates for the same map size. An unambiguous citation sits on its evidence edge. Items outside the overview have call-local positions. A point stays in place as the cursor passes its activation time in either direction. The map computes routes once per layout using horizontal, vertical and 45-degree segments with rounded corners. Inputs share trunks toward the hub. Dispatch and return tracks share a separate corridor. A fork without a station is a routing choice and creates no memory dependency. Selecting a station highlights its own path. The map shows individual names and verdicts. Search previews appear on the matching point. Blue circles indicate vector matches. Teal diamonds follow recorded graph hops. Numbered orange stations show the round of a tool dispatch, with the outgoing pulse and the recorded return moving in opposite directions along the same track. Screening marks appear in place. An outer ring and solid arrows pointing toward the hub mark verified first-prompt inputs. Dark blue arrows in light mode and pale blue arrows in dark mode point along each input branch. They remain visible through the last round. Selecting the input count or the input legend highlights those routes. The blue and teal discovery filters show outward directions and count their own visible destinations. After assembly, each filter separates confirmed inputs, plan entities, dropped candidates and unconfirmed references. A hit or a review decision alone cannot verify prompt placement. A separate violet line ends at the diary read. A crossing without a station does not indicate a dependency. A red lock remains from a recorded vault block through the final round. Rewinding before the event removes the lock. Items first restricted at inspection time have a separate status and do not create a block in the historical replay. The timeline stretches each chapter for inspection. Only stages marked `timing=measured` report observed elapsed time. When the trace belongs to a matching secretary turn, the final response is shown only after completion and only if the replay exposes the same question. Offline imports never inherit the workspace turn.

The [working-memory gateway](../internal/memory/context_gateway.go) owns one versioned working set per secretary turn. Admissions and upgrades preserve distinct parent paths. Evictions release the selected copy, and a later tool can return a previously filtered item. A retained copy has `retained=true`. The gateway prevents further traversal from a self-memory leaf and rejects a vault admission unless the destination is local or on the LAN. The model gateway checks the selected provider again before releasing tool output.

The answer payload records `contextEvents` in `request_meta`. It snapshots the initial state before generation and the dispatch results on first settlement. The journal does not change provider input, cache breakpoints, or invocation hashes. Payload retention also governs this ledger. A replay maps each version to a local station and resolves authorized previews in an owner-scoped snapshot. On older calls the renderer uses only the available receipts. A missing event cannot establish why a memory was excluded.

The gateway records a versioned `plan_entity` for each proposed directory entry, including the claims that contributed to its rank. The directory budget can remove a suggestion without removing an independently retrieved claim. A `context_dependency` records provenance for composed context such as a workspace item, an attachment or earlier history. Neither observation reopens a rejected memory or proves that the original text reached the model. A delegated background run has its own execution scope. Preparing it cannot add hits to the secretary's ledger.

A dashed teal line from a memory to a directory entity marks a recorded `plan_entity` contribution. It identifies evidence used to locate an entity and does not count as a graph hop or confirm prompt placement. The map reveals additional recorded parents only after the event and both endpoints are visible. When no graph hop has appeared, the relationship filter reports directory evidence separately. The JEV filter compares visible decisions with verified first-input receipts and counts other input paths separately.

One map shows the full replay. Blue circles mark vector hits, green diamonds mark graph discoveries, teal squares mark static summaries and numbered orange stations represent tool calls. A purple decision icon identifies a JEV judgment. A coloured path keeps its origin visible when the input arrives. An outer ring and an arrow pointing to the hub confirm delivery. On dense maps, zooming out reduces the number of labels while retaining the stations and input receipts. Zooming in, searching or selecting a station reveals more detail. Station labels and the inspector expose arrival order, actor, target layer and probe round. A hollow diamond identifies an exclusion. The model can return short per-candidate codes `low_rel`, `outdated` and `dup`. A constrained short note is optional for a conflict. An older decision without a reason remains unclassified. A skipped or failed review retains its own status. The input receipt independently verifies which text entered the initial prompt. A later tool return belongs to its dispatch.

New secretary answer calls record first-discovery links for the main retrieval in the input manifest. Both reference versions must still be eligible for display. A `vector` link means the item met the vector condition and may also have matched lexical criteria. A recorded `hop` between two recalled items means graph traversal first discovered the second item from the first. A link from the request without a known channel records a reference only. The default one-hop retrieval budget is unchanged. Earlier calls and ambiguous or unavailable links cannot establish a multi-hop path. The replay does not reconstruct retrieval order from current graph topology. Diary lookups terminate without further expansion. Counts distinguish filters applied during execution from references hidden at replay time.

The owner can request `?graph=1` on the replay endpoint. Only current, eligible public or work references carry an optional `graphKey`. The browser joins entity and place keys against the visible graph, and claim and source keys against unambiguous edge evidence. Names are never used for activation. A hollow gray mark means the retrieval method is unknown. Without a graph only call records appear. The default response and redacted file export omit graph keys. Offline imports do not query the graph.

The authorized online response can also include `memoryDetails`. It supplies all eligible recorded references and review candidates beyond the compact replay's ten-reference limit. A local `nodeId` attaches a preview to an existing station. A supplementary station can carry its own validated `graphKey`. Unavailable versions and unresolved candidate aliases only get placeholders. New owner views can show private previews and require explicit reveal for a separate original read. Vault and diary text stays outside the replay. The browser interpolates missing event times within the corresponding stage, keeps unlinked candidates out of retrieval and marks logical times in the inspector. The portable inventory for a journaled turn includes station IDs, typed paths, decisions and receipt markers. It excludes previews, graph keys, record selectors and free-form notes. Offline imports cannot resolve originals. Search matches labels, previews, aliases and local IDs that have appeared by the current cursor.

The map counts distinct visible references, including entities from the retrieval plan, context dependencies, review candidates and later tool results. This count cannot be used as the JEV denominator. The secretary checks readability and deduplicates aliases, reserves stable rules and deadlines, and prepares dynamic claims and eligible excerpts (up to 12 segments / 7,200 runes when JEV runs). When review runs, those two ranked lists alternate up to 32 candidates; items trimmed earlier by `budget_trim` or blocked by `privacy_guard` are reported as pre-JEV exclusions rather than unconfirmed references. See [the review implementation](../internal/contextbuilder/jev.go) and [prompt preparation](../internal/workspace/secretary/compose.go).

The online owner view reports `memoryDetails[].reviewPath` when the recorded role of an unjudged reference is known. Roles can identify a plan entity, stable or direct context, handover, history, workspace or anchor context, original evidence, access proofs, supplementary reads, skipped or fallback review, and tool results. The `budget` value requires evidence that the item fell outside the interleaved candidate limit and survived independently as a dependency. The journal does not retain a new list of rejected raw search hits. A missing role stays unknown. Where the timeline allows, a candidate routing chapter shows those roles before the first decision. Its playback interval is illustrative. Roles do not authorize disclosure of text or prove delivery.

The JEV overlay links a candidate to an original reference only when the owner, turn, execution, root execution, reader input, and ordered candidate references agree. Conflicts leave the link unresolved. A decision alone cannot establish inclusion in the prompt. New calls can carry a receipt for a reference in the rendered first prompt. The owner view reports the matching segment in `memoryDetails[].inputSegmentId` and the verified form in `inputForm`. A source request may result in a summary if the original was unavailable. Fixed context and direct references may have receipts without a JEV decision. For older JEV traces, a unique matching alias line in the corresponding assembly segment can establish placement, but the verdict alone cannot establish what text was supplied. A missing receipt or match leaves delivery unconfirmed. The JEV count tracks reviewed candidates. The first-prompt count tracks confirmed distinct inputs. Later tool results are attributed to the appropriate rounds. A tool dispatch and its observed return are distinct events. Missing output or hit counts stay unknown.

Team tools can record the versioned claims and sources read by each dispatch. The authorized online replay maps these to local `rounds[].tools[].memoryIds` after checking scope, version and visibility. An empty array means no viewable source was bound. An absent field means the mapping is unknown. A new source first encountered in a tool uses `source=tool` and appears in that round. A subsequent read of an existing memory reuses its point. The orange outline marks tool access. Only a recorded append shows delivery to the next round. The binding does not prove that every item appeared in the final answer. Older evidence reads may resolve through an unambiguous verified reader alias. Text similarity and aggregate hit counts never establish this link.

For new archivist memory searches and deep research, the owner response may include `rounds[].tools[].memoryLinks`. Both ends of a graph hop must be visible, version-matched claims from that same dispatch. A vector hit starts at the tool. A dashed orange branch marks a recorded hop. Direct search results, including email, connect to their dispatch without implying an association with another memory. Graph investigation receipts include authorized evidence used by the graph even if only some sources were previewed. On return a continuous track remains visible beneath the pulse. The links and review paths stay outside model requests. A new portable replay includes only local structural links and verified placement fields.

Selecting a tool or round highlights its sources on the map. The inspector links the dispatch, eligible source previews and receiving round. Preview text is limited to 120 characters. Opening a memory in the authorized online inspector loads the versioned record independently of the preview. The previous selection and scroll position remain available when following a source. Replay downloads omit private and vault previews, event notes, storage identities, graph keys, selection keys and all text fetched by the inspector.

The following owner-only reads are scoped to `/v1/workspace/usage/calls/{id}/replay` and return non-cacheable responses.

- `POST /memory` accepts a `detailKey` from an eligible online memory detail. The server rechecks ownership, call membership, current permissions, drawer and version. It returns the stored text of that record with internal identifiers masked. An entity may have only a name. For claims, source excerpts are limited to 400 characters and to eligible public or work evidence from the matching revision.
- `GET /guard/{drawer}` lists the verified selections for `vault` or `private`. Each selection distinguishes an observed filter event from a reference hidden under its present classification. The list contains no body or title. Viewing a protected selection requires explicit `reveal: true` on the separate memory read. The inspector clears revealed text when hidden or closed. A filter count includes repeated hits. The internal settlement receipt deduplicates versioned references, which are excluded from model inputs and exports. Old aggregate counts cannot identify blocked items.
- `GET /diary/{round}` reads only verified self-memory versions associated with a diary tool dispatch in the given round. These records remain terminal. A present-day graph association alone cannot open this path.

The spectrum shows the active round’s cache reads alongside the invocation-wide UTF-8 mismatch offset and estimated extra cost. A missing baseline, a changed tool list, or unavailable pricing may prevent these measurements. Calls with privacy blocks suppress the comparison text. Downloaded replays omit the entire X-ray report. Offline imports cannot follow links into a live call or the library.

From a public or work entity, the graph searches by name and auto-selects only an unambiguous exact match. Its one- and two-hop highlights follow graph edges independently of the replay. The return link preserves the usage ID and reopens the replay tab.

## 5 Validation Limits

CI includes unit tests, PostgreSQL integration tests, and browser checks.
Without `PCAS_TEST_DATABASE_URL`, PostgreSQL tests can skip; see [Test Setup](../internal/postgres/integration_test.go).
A skipped suite is not database validation.
Account, device, performance, and recall checks have different conditions.
The reports in the [History Catalog](history/README.md) give their data and scope.

Passing mocked output checks does not prove prompt quality or correctness on large personal datasets.
