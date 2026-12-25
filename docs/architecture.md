# PCAS System Architecture

Current architecture specification. Updated 2026-12-16.

The [database migrations](../internal/postgres/migrations/) span `001`–`079`.
[`076_owner_persona_mirror.sql`](../internal/postgres/migrations/076_owner_persona_mirror.sql) adds storage for the Owner Persona Mirror and permits `persona` usage records.
[Migration 078](../internal/postgres/migrations/078_integrity_foreign_keys.sql) removes orphan role profiles and situation pins.
Foreign keys remove both types of records when the workspace owner is deleted.
[Migration 079](../internal/postgres/migrations/079_gateway_probe_and_search_purposes.sql) adds the `probe` and `web_search` usage purposes.

Phase 3.9 established domain boundaries, a unified model gateway (`internal/modelcall`) and an embedded prompt registry (`internal/prompts`).
The PostgreSQL adapter spans 25 packages, including `kernel`. Automated tests check the boundaries.
The following services use these boundaries.

- **Phase 4 Observation Panel v3 (`/observe` & `/observe/trace`)**: reads unified day activity (including DST-safe `hourly` rollups & `?hour=N`), cost/call evidence, full call payloads (`068_model_call_payloads.sql`), multi-turn `toolTraces` (with execution-kind distinction, always-on sanitized `reason` notes, and sanitized `errorDetail`), cross-day tidy decisions, stage health, input coverage, and rule-level memory policies (`071_owner_memory_policy.sql`) without writing business state through read paths.
- **Phase 4.5 Knowledge Graph & Memory Ontology Engine (`/library`)**: adds `entity_relations` and reversible `entity_curation_proposals` (`065` & `067`), 0-LLM ontology health auditing (`internal/workspace/ontology.go`), and single-call production AI semantic auditing (`internal/workspace/ontology_ai.go` + `internal/prompts/ontology-audit.txt`) routed strictly through `modelcall.Gateway`.
- **Phase 5 Multimodal Inputs, Companion & Auto-Router (`/inputs`, Telegram Super-Bot)**: adds Sign in with Google OAuth 2.0 + PKCE (`internal/connectors/google_gmail.go`, `internal/httpapi/google_oauth.go`), native IMAP/`.eml`/`.ics`/Yufolo/IM adapters, 0-LLM `/v1/signals` + geofence arrival suggestions (`066`), budget-aware multi-model routing (`internal/ai/router.go`), and the 0-Token Telegram Super-Bot command workbench (`internal/telegram/commands.go`).
- **Phase 5.5+ Named Subagent Playbooks, Situational Anchor, Prompt Cache Accounting, Budget/429 Hardening, Unified Provider Hub, Memory Harness/Hygiene/Compaction & Rule-Level Memory Policy (`069`–`072`)**: decouples subagent identity from compute providers (`internal/workspace/roles`), assembles a byte-stable Static-First/Dynamic-Last (`L1`–`L4`) context layout with Anthropic `cache_control` user-prefix breakpoints (`CachePrefixBytes`), cache-preserving `selfcheck` (`prompts.SharedPrefix`), two-level resident/candidate `G*` directories, entity-merged deadlines, compressed `范围提示`, and strict retrieval/excerpt denoising; tracks real OpenAI/Anthropic/Codex prompt-cache tokens and single-division cost savings; adds single-gateway role-tier and 24-hour per-role cache-sticky routing (`internal/modelcall/gateway.go` + `internal/postgres/callstore/role_routing.go`), 5-layer HTTP 429 protection (`internal/ai/ratelimit.go`), external web search adapters and bounded connectivity tests; enforces write-path Gmail CI matrix folding and social-noise filtering (`internal/connectors/gmail_hygiene.go`), `memory_layer` + `organize.RuleVersion = 4` reversible legacy hygiene with multi-layer protection shields (`070`), broad-`area` linear + pgvector semantic k-NN compaction blocking with `episode_fold`, atomic grouped batch undo, and a monotonic 3-strike circuit breaker (`internal/postgres/interpstore/comparison_batches.go`), owner-scoped rule-level decay/trust/sensitivity policies (`071_owner_memory_policy.sql`), and synchronous specialist sub-agent usage accounting (`072_specialist_usage_purpose.sql`).
- **Phase 6** includes [Butler approvals](memory-service.md#butler-actions), [read-only X sync](connectors.md#10-read-only-x-twitter-connector) and the [Owner Persona Mirror](memory-architecture.md#owner-persona-mirror).
  The [signal policy](connectors.md#input-signal-policy) separates individual statement extraction from text and vector indexing.

Execution scopes must follow [Executor Rules](../AGENTS.md) and the [Development Workflow](tasks/process.md).
The [Whitepaper](whitepaper.md#10-roadmap) gives the product roadmap, and [Project Status](status.md) tracks delivery and the remaining Phase 6 and 7 targets.

## 1 Foundation Scope

Examine all existing production paths, including HTTP, Telegram, connectors, imports, background work, and provider connection tests.
Include their configuration, dependencies, prompts, storage, tests, and current documents.
Move business workflows out of `internal/postgres` in complete paths.
Give each business rule and operation one responsible domain.

Stop feature expansion and separate symptom patches during the foundation.
Keep project, timeline, and task errors as cases with sources and observed results.
Complete the foundation before assigning further business repairs.
Keep known defects separate from migration regressions.
Existing defects do not become required behavior merely because the migration keeps them unchanged.

Keep Go, PostgreSQL, pgvector, and file storage.
Keep one application deployment with explicit internal interfaces.
Phase 3.9 keeps Phase 2.0 and its event-bus design archived.
Do not restore the earlier intelligent event bus or policy router.
The secretary and responsible domains make decisions. Events record occurrences and trigger declared processing.

The [Memory Architecture](memory-architecture.md) remains authoritative for memory behavior.

## 2 Code Findings

These findings started from repository revision `6b62f27`. They are code observations, not live quality measurements.

| Finding | Evidence and resolution | Required architecture result |
|---|---|---|
| Storage also owns business orchestration and providers. | Originally [Store](../internal/postgres/database.go) and [application setup](../cmd/pcas/main.go). Resolved in Phase 3.9: business domains sit outside storage, storage is split into 25 focused packages over `kernel`, and `internal/app` connects their interfaces. | Domains own workflows. Storage owns persistence. Application setup connects their interfaces. |
| Model calls use different accounting and recovery paths. | Moved outside storage: [gateway](../internal/modelcall/gateway.go), [background calls](../internal/modelcall/jobcall/generator.go), [stage calls](../internal/modelcall/stagecall/stagecall.go), [secretary answer and retries](../internal/workspace/secretary/asker.go). Unified in storage through `callstore.Journal` ([model_calls.go](../internal/postgres/callstore/model_calls.go)). | One gateway covers calls while keeping applicable recovery and retry policies. |
| Deputy generation, saved results, revision, and review share a large workflow. | Moved to [deputy domain](../internal/workspace/deputy/conduct.go) with storage adapters in [deputystore](../internal/postgres/deputystore/runs.go) and [revision storage](../internal/postgres/deputystore/document_revise.go), accessing call records through `callstore`. | A deputy execution links its stages, calls, results, and final writes. |
| Telegram transcription bypassed application accounting. | Corrected on 2026-10-11: the gateway entry `CallTranscription`, which `voice.Transcriber` uses. | Channel adapters use the gateway. Every attempted call has an outcome and accounting status. |
| Legacy routing and legacy answer handling stayed callable without a client. | Removed on 2026-10-10: the Jev adapter, `/v1/desk/route`, `/v1/desk/answer`, their settings form, and their prompt. | Retired. No current client called them. |
| Removed cards leave unused generation code. | Removed: `statusGenerate`, `cardInstructions`, and unused card-generation types in [status code](../internal/postgres/status_build.go). `ProcessCard` remains only to acknowledge pre-upgrade queue slots. | Remove unused generation. Keep necessary current-state scheduling and upgrade handling. |
| Non-Codex schema calls return to ordinary generation. | [Provider adapter](../internal/ai/provider.go) and [gateway fallback mode](../internal/modelcall/gateway.go): capability gaps fail before submission unless `ModeFallback` is declared and the actual mode is recorded. | Give capability information and record the selected output mode. Necessary capabilities cannot silently disappear. |
| Use records already contain memory identities and versions. | [Usage records](../internal/postgres/usagelog/usage_log.go), linked to `model_calls` and exposed by [day activity](../internal/postgres/activitystore/activity_day.go). | Complete coverage and link calls to inputs and actions. Do not replace existing evidence with assumptions. |
| Reference previews show current text beside recorded version identities. | [Usage query](../internal/postgres/usagelog/usage_log.go). | Distinguish current previews from the input supplied at call time. |

Refresh entry points and callers before each migration scope.
Do not select a domain from reference counts alone.
Reference counts need a revision, file classification, symbol resolution, and counting method.

## 3 Target Dependencies

```mermaid
flowchart TD
    Entry[HTTP, Telegram, connectors, and workers] --> App[Application coordination]
    App --> Memory[Memory domains]
    App --> Secretary[Secretary and deputy]
    App --> Workspace[Workspace and action services]
    Secretary --> Memory
    Secretary --> Workspace
    Workspace --> Memory
    Memory --> Gateway[Model gateway]
    Secretary --> Gateway
    Workspace --> Gateway
    Prompts[Prompt registry] --> Gateway
    Gateway --> Providers[Provider adapters]
    Memory --> Storage[Storage interfaces]
    Workspace --> Storage
    Secretary --> Storage
    Gateway --> Storage
    Storage --> Data[PostgreSQL and files]
    Observe[Observation queries] --> Data
```

The arrows show application dependencies, not database foreign keys or new runtime services.
Application setup constructs the components and supplies their interfaces.
Business packages must not import the concrete PostgreSQL adapter.
Storage implementations must not call business orchestration or model providers.
The gateway uses explicit accounting and result-storage interfaces. It must not import the concrete PostgreSQL adapter.

Keep shared identities and interface types separate from orchestration.
Examine existing package imports before selecting target package names.
Avoid cycles through the existing memory, workspace, and worker packages.

[Architecture tests](../internal/app/boundaries_test.go) limit each non-test Go file in `cmd/` and `internal/` to 900 lines.
The limit applies to every package without exceptions.

## 4 Domain Responsibilities

These are logical boundaries. One package per table or per existing file prefix is not necessary.

| Domain or service | Owns | Main interfaces and dependencies |
|---|---|---|
| Input | Source reception, identity, import progress, parsing, and attachment processing. | Writes through source storage. Submits work through the existing queue. Uses the gateway for interpretation. |
| [Google sync](../internal/connectors/googlesync/) | Manual and scheduled Gmail sync, backfill, attachment ingestion, assignment proposals and calendar imports. | The [HTTP handlers](../internal/httpapi/google_sync.go) supply the same service as the scheduler. The service uses connector clients, memory ingestion and workspace commands. |
| [Ontology curation](../internal/workspace/ontology/) | Graph metrics, identity matching, merge ranking, split plans, parent selection, isolated topics and audit digests. | [State storage](../internal/postgres/statestore/ontology_curator.go) loads active evidence, saves proposals and applies or reverses edits in transactions. |
| [Companion signals](../internal/workspace/signals/) | Signal validation, geofence defaults, arrival selection and calendar conflict inputs. | Uses [workspace rules](../internal/workspace/phase5.go) for distance and task ranking. [State storage](../internal/postgres/statestore/phase5_signals.go) records the signal and deduplicates suggestions in one transaction. |
| Memory interpretation | Extraction, classification, comparison, entity identity, evidence, and correction workflows. | Uses source and memory storage, the gateway, and versioned processing rules. |
| Memory retrieval | Structured, lexical, and vector retrieval; evidence expansion; scope and coverage information. | Reads versioned memory and source data. Uses the gateway for query embeddings. |
| Current state | Global handovers, memory dates, and scoped user requirements. | Uses memory interfaces and dependent storage. Does not own project commands or channel handling. |
| Secretary | Request preparation, recency-aware context & follow-up recall bridging, dynamic multi-turn teammate tool execution (bounded 6 rounds / 14 calls / 28KB cumulative tool output with zero-hit stagnation breaker), proposed-action validation, multi-bubble reply, and delegation. | Uses memory, `internal/workspace/teamtools`, workspace commands, the deputy service, the gateway, and execution storage. |
| Deputy | Work generation with read-only multi-turn investigation (up to 6 rounds), review, revision, result adoption, and recovery. | Uses memory, `internal/workspace/teamtools`, and workspace interfaces, the gateway, and saved-result storage. |
| [Butler](../internal/workspace/butler/) | Mail and expiry patrols, reply drafts, bill alerts and approval checks. | The owner must approve the current draft before the [Gmail sender](connectors.md#separate-gmail-sender-for-butler) can send it. |
| [Owner Persona Mirror](../internal/workspace/persona/service.go) | Evidence selection, behavioral statistics, and grounded persona synthesis. | Uses the gateway and versioned storage. The Secretary and Deputy receive a read-only brief only while all citations remain current and permitted. |
| Team Tools | Team tools retrieve evidence, archives, schedules, project details, Gmail messages and public web content. `archivist_read_persona` reads permitted evidence. `scout_check_x` supports search and overview modes. `archivist_deep_research` returns a dossier by default. Optional synthesis and `consult_specialist` use the model gateway. Tools report progress and mask UUIDs in diagnostics. | The [domain](../internal/workspace/teamtools/) checks access through [storage](../internal/postgres/team_tools_store.go) with `TeamSourceVisibleSQL` and `UseMemoriesTx`. The schema requires a `reason`. Duplicate detection ignores this field. The gateway records specialist calls with `purpose = 'specialist'` under migration `072`. |
| Workspace | Projects, tasks, ideas, files, document versions, effort, plans, and project handovers. | Uses shared memory for evidence. Owns workspace operations and their invariants. |
| Actions | Request identity, command application, receipts, dependency checks, and undo. | Coordinates affected domains within one transaction boundary. Does not make semantic decisions from text similarity. |
| Background coordination | Scheduling, leases, priorities, deferral, and handler dispatch. | Uses the existing queue and one declared event-response table. Calls domain services without private queues or semantic routing. |
| Observation | Activity (with DST-safe `hourly` rollups & `?hour=N`), call, full payload, Prompt Assembly layers, multi-turn `toolTraces` (with tool kind & `errorDetail`) & unified Call Tree/Timing Waterfall (`/observe/trace`), cost, delivery orders, shop directory, 6-element dossier, rule-level memory policy (`owner_memory_policy`), reason, and failure read models. | Reads authoritative records (`activitystore`, `workspace/orders`, `workspace/dossier`, `workspace/memorypolicy`). Recovery commands return through the responsible business service. |
| Roles & Situational Anchor | Named subagent playbooks, standing rules, 3-layer (`L1`/`L2`/`L3`) situational anchor, and per-role routing preferences. | Reads embedded `internal/prompts` and persists overrides via `statestore`. Supplies routing hints to `modelcall.Gateway` via `callstore/role_routing.go`. |

These services share source identities and versioned evidence in one memory core.
Workspace scope does not create another fact database.
The AI team has shared memory access by default.
Capability records and diagnostic labels do not create additional memory approval gates.

Application coordination handles work across domains, including automatic project and task creation.
It uses explicit commands instead of making the memory core depend on workspace orchestration.
Storage keeps SQL, persistence constraints, and transaction implementation.
Each consumer supplies the smallest interface for its necessary operation.
Do not create generic CRUD interfaces that split an atomic business operation.

### Data Ownership and Proposals

Give each authoritative business object one responsible domain.
Only that domain authorizes changes to the object. Other domains submit commands through its interface.
The PostgreSQL adapter executes the SQL through the responsible domain's storage interface.
Physical table location does not determine business ownership.

Model stages supply proposals and their evidence. They do not directly apply changes to another domain's business objects.
The responsible domain checks identity, access, versions, constraints, and duplicate requests before applying a proposal.
Return an executed, skipped, or failed receipt, with the applicable reason and resulting identities.
Link the receipt to its request, proposal, dependencies, and model invocation where applicable.
The application coordinator combines owner commands within the applicable unit of work.

| Data | Responsible domain | Other consumers |
|---|---|---|
| Projects, tasks, ideas, and their plans | Workspace. | Secretary, deputy, extraction, date review, and reminders submit commands. |
| Sources, statements, evidence, and versions | The applicable memory domain. | Workspace and team services request reads or changes through memory interfaces. |
| Extracted dates and requirements | Current-state interpretation, with memory version checks. | Schedule views read these records. Date completion uses the responsible memory command. |
| Command application and undo receipts | Actions, with the affected data owners. | Channels and observation read receipts or submit recovery commands. |
| Provider calls and usage | Gateway accounting and result-storage interfaces. | Domains supply call policy and consume outcomes. |

Table ownership must follow the complete business object, including constraints and dependent records.
Do not create independent writers for different columns of one object merely to match existing file groups.
Record physical write locations and shared transaction participants before assigning each migration.
Undo, deletion, and test cleanup must also use owner operations instead of becoming additional business writers.

Timeline and home presentation are read models. They do not own projects, tasks, or extracted dates.
Opening or refreshing a read interface must not create, reschedule, complete, or retire those objects.
User controls submit explicit commands to the responsible domain.
Persisted derived data needs a responsible processing service separate from the presentation query.

## 5 Model Gateway

All production application model calls enter one gateway.
This includes generation, readers, review, embeddings, vision, transcription, routing, and connection checks that invoke a model.
Provider adapters implement transport and provider-specific parameters below that boundary.
The [decision adapter](../internal/ai/decisions.go) sends prepared questions and returns answers and usage.
The [gateway](../internal/modelcall/decisions.go) builds the JEV questions and ranks the answers.
Provider packages cannot import the prompt registry.
Evaluation tools use isolated data and accounting. List their permitted entry points explicitly.

| Record group | Required information |
|---|---|
| Identity | Owner, execution, parent execution where applicable, invocation, attempt, function, and stage. |
| Prompt | Registry name, instruction hash, template hash, and output schema identity and hash. |
| Input | Versioned memory and source references, context builder version, scope, coverage gaps, and omitted counts. |
| Provider | Selected provider, model, required capabilities, and actual output and tool modes. |
| Resources | Input and output model tokens, context size, cost, currency, duration, and estimation flags. |
| Outcome | Started, returned, failed, or unknown; stable error category; saved-result identity where applicable. |
| Accounting | Reservation identity, settlement state, and usage-record state. |

Audio processing records duration and its billing basis when model tokens do not describe its cost.
Fields that do not apply stay explicitly absent. Embedding calls do not need fabricated instructions or output schemas.
An unavailable cost remains unknown or estimated. Do not replace it with an asserted zero.

Budget reservations and settled usage are different records. They must not become additive spending totals.
Use a stable invocation identity for accounting retries and duplicate control.
Calculate token costs with single-division arithmetic (`(tokens * rate) / 1e6`) so Go values agree with PostgreSQL `numeric(14,6)` settlement columns without split-division float64 drift.
Daily budget read models (`budgetstore.BreakdownSinceTx`, `activitystore/activity_day.go`) keep pay-per-use API spend (`apiSettled`), subscription estimates (`subscriptionEst`), active held reservations (`held`), and prompt-cache savings (`cacheSavings`) distinct and never double-count settled reservations.

### Rate-Limit Protection, Zero-Usage 429 Handling & Provider Probes

Each worker admits one background generation at a time in queue order.
Interactive calls bypass this queue. They do not interrupt a running generation.
The worker waits up to five seconds for active interactive calls before it defers the job for ten seconds without spending an attempt.

With `PCAS_MODEL_SETTINGS_FILE` set, the API and worker share [provider cooldowns and interactive leases](../internal/ai/shared_limits.go) in the same directory.
Writers lock and atomically replace `rate-limit-state.json`. Each lease lasts 30 seconds and renews every ten seconds.
Without shared storage, each process uses its own state.
The router prefers eligible providers outside cooldown, including when the previous provider has a warm cache.
The secretary can retry a rejected HTTP 429 once within the original deadline if no tokens were used.
It waits at least 500 milliseconds and skips the retry if the upstream delay exceeds three seconds.

Worker startup staggers the five periodic schedulers over 15–175 seconds.
Hourly handover refreshes add 30–180 seconds after the minimum interval.
Provider and stage limits keep the triggering job's exact deadline and spread affected queued jobs over the next two minutes.

[Rate-limit handling](../internal/ai/ratelimit.go) also applies the following controls.
- **Proactive Codex quota headroom guard**: tracks reported 5-hour and 7-day subscription windows and pauses background worker LLM jobs when utilization reaches 85% (5h) or 92% (7d), reserving remaining headroom for interactive secretary and deputy turns.
- **Per-provider cooldown & adaptive pacing**: records exponential HTTP 429 cooldowns honoring upstream `Retry-After` headers and paces background worker concurrency adaptively.
- For ordinary generation, a zero-token HTTP 429 response releases the reservation without a usage record. The worker can defer the job without consuming an attempt.
- The owner can run [connectivity probes](../internal/modelcall/probes.go) for text, embeddings, decisions, transcription and search. The gateway records each attempt and its latency, including failures with zero tokens.
- The [search gateway](../internal/modelcall/search.go) checks the daily budget before each external request. It queries two providers in parallel for up to eight seconds. After the first hit, the other provider has at most 3.5 seconds to respond. The gateway removes duplicate URLs and tries fallback providers in sequence if both initial providers return no hits.
- The [tool loop](../internal/ai/tools.go) and team tools use the same search gateway. The [provider adapter](../internal/ai/search_provider.go) applies network restrictions and normalizes results.
- **Secretary turn budget & safe failure diagnostics**: interactive secretary answer generation ([asker.go](../internal/workspace/secretary/asker.go)) allows up to `150s` (`ModelTimeout`) so thinking models running multi-round web search finish cleanly, while optional `selfcheck` remains capped at `30s` ([ask.go](../internal/workspace/secretary/ask.go)). When a turn falls back to keeping the owner's words, `CaptureDiagnostic` ([rules.go](../internal/workspace/secretary/rules.go)) emits a bounded machine-readable `errorCode` (e.g. `timeout`, `http_4xx`/`http_5xx`, `rate_limited`, `codex_*`, `provider_outcome_unknown`, `budget_exceeded`) and a safe Chinese explanation on `DeskReceipt` without leaking raw provider bodies, URLs, or credentials, rendered in the secretary thread alongside a direct `/observe?tab=usage` link.

The gateway owns provider invocation, call records, and the mechanics of reservation and settlement.
Business services supply their applicable budgets, deadlines, retry policy, and dependency checks.
Keep provider-specific capabilities and output schema structure explicit.
If a capability is necessary for a function, an unsupported provider returns a clear error before the call.
A function can permit a weaker mode only through an explicit contract that records the mode and validates the output.

Use the applicable mechanics of the background generator (`internal/modelcall/jobcall`) as a migration reference: reservation, saved input/output, idempotent usage, and settlement.
Do not copy its job-specific cache key and queue policy into every call type.
The gateway must also cover interactive calls, several stages in one execution, embeddings, images, and audio.

Keep retries within the original applicable deadline.
Record each attempted invocation separately from the business execution.
Failed or partial calls can incur cost.
Accounting must survive caller cancellation and business-write failure.
Do not retry generation merely because accounting or result storage failed.

Saved-result recovery must keep the original input identities and invocation identity.
It retries result application without another paid call.
An interruption during a call can leave an unknown outcome.
Do not claim exactly-once provider execution without provider support for that guarantee.

The coordinator selected bounded automatic recovery for unknown outcomes.
Use the existing queue for backoff. Do not repeat generation inside a result-storage or accounting retry.
Each replacement has a new invocation ID and identifies the interrupted invocation.
Keep the interrupted outcome unknown. Record the recovery reason, attempt number, limit, and final pause reason.

Retain its budget reservation when complete usage is unavailable. Do not classify missing usage as zero cost.

For the shared background skeleton, one recovery chain permits five invocation attempts, including the first attempt.
This limit uses the existing queue's five-attempt ceiling as its initial operational basis.
It is not a measured optimum. Review recovery frequency and cost before changing it.

Persistent background stages also obey this recovery limit.
Restarts, lease changes, and budget deferrals cannot reset the recorded chain counter.
Apply existing daily budgets and stage limits before each replacement.

If the attempt limit or recovery budget is exhausted, pause with a recorded reason.
Keep completed segments and accepted business data. Do not apply an unknown or partial response.

An explicit owner retry can authorize another bounded allowance.
Record the owner's request and link the new chain to the paused invocation. Keep historical counters and the original root.
Automatic scheduling cannot supply this authorization.

### Cache boundaries and vector retrieval

The secretary measures section boundaries in bytes after masking identifiers.
The static boundary precedes conversation history. The history boundary includes each retained turn and its visible receipts.
Anthropic can cache the system, static context, retained history and latest tool result (with opt-in `PCAS_ANTHROPIC_CACHE_TTL=1h` on interactive static BP1/BP2 layers while keeping BP3/BP4 at 5 minutes).
OpenRouter Gemini uses one static marker, direct Google Gemini OpenAI-compat splits static and per-turn parts without `cache_control`, and OpenRouter requests carry an opaque `x-session-id` header for provider sticky routing.
Official OpenAI requests use implicit caching, an owner-scoped `prompt_cache_key`, and `prompt_cache_retention: "24h"` on supported GPT-5/4.1 models with automatic 400 fallback.
Multi-round tool loops and passive `selfcheck` turns (both Secretary and Deputy) keep the identical tool catalog attached with `tool_choice` set to `"none"` (or `{"type":"none"}` on Anthropic, skipping throwaway user-block `cache_control` writes) so the token-0 prefix stays cacheable while `toolsOffered` still records `false`.
BP2 resident L2b directory entries omit live member counts and sort core topics and cross-chapter links deterministically so background extractions do not invalidate BP2/BP3.
Background batch jobs (`organize`, `compare`, `graph_weave`) place shared reference fields first and pass explicit static prefix breakpoints via `jobcall`.
The call journal stores effective tool hashes, section ranges, cache markers and per-round usage in request metadata version 2.
A marker records a request. Only provider usage confirms a cache hit.

The general worker prefers up to eight jobs from one stage family within a priority band.
Card rotation and higher priorities take precedence. The index lane runs independently.
Both handover parsers accept an outer Markdown JSON fence. Global handovers can contain up to 3,600 characters.
Interactive context reads use the stored stale flag and rule version. Status reads also verify time-dependent membership.

Migration 082 adds a half-precision expression index for 1,536 dimensions and a shadow store for 3,072 dimensions.
Recall shares up to 120 nearest vectors across record ranking, source matching and excerpt selection.
Other dimensions use exact distance. Owner, model and record access checks still apply.
The [service reference](memory-service.md#embedding-backfill) describes batch submission, cutover and rollback.

### Permanent Typed Pointers & Hierarchical L2b Directory

Migration `087_permanent_short_pointer_ids.sql` assigns an immutable, per-owner monotonic `short_id` on `memory_records` for `claim`, `source`, and `entity` records.
[`internal/memory/pointer.go`](../internal/memory/pointer.go) formats every record category with a distinct prefix so different knowledge-graph types never share one ambiguous letter:

| Prefix | Record / Entity Type | Notes |
|---|---|---|
| `M<n>` | Memory (`claim`) | Immutable claim pointer across prompts, Observe, and `archivist_read_evidence`. |
| `S<n>` | Source (`source`) | Immutable source/excerpt pointer across prompts, Observe, and `archivist_read_evidence`. |
| `AR<n>` | Area (`entity_type='area'`) | Top-level chapter in L2b. |
| `PJ<n>` | Graph Project (`entity_type='project'`) | Distinct from workspace `P<n>` items. |
| `TP<n>` | Topic / Tag (`entity_type='topic'`) | Replaces positional `G<n>` drift. |
| `PE<n>` | Person (`entity_type='person'`) | Graph person entity. |
| `OR<n>` | Organization (`entity_type='organization'`) | Graph organization entity. |
| `PL<n>` | Place (`entity_type='place'`) | Graph place entity. |
| `E<n>` | Thing / Unknown (`thing`/`unknown`) | Generic entity fallback. |
| `SF:identity` / `SF:taste` / `SF:goal` / `SF:rule` | Self dimensions (`self:*`) | Fixed non-drifting self-category keys. |

Because `short_id` is globally unique per `(owner_id, kind='entity')`, `ParsePointer` maps every entity prefix (`AR`/`PJ`/`TP`/`PE`/`OR`/`PL`/`E`) to `(EntityKind, short_id)`. Reclassifying an entity (for example from `E318` to `OR318`) preserves its numeric ID and never invalidates prior pointers. `PlannedGroups`, `archivist_browse_group`, `archivist_investigate_graph`, and the group reader accept typed permanent pointers, `SF:*`, and legacy `G<n>` aliases.

[`usestore.VisibleGroups`](../internal/postgres/usestore/memory_use.go) enriches visible non-vault directory entries with active workspace-project status and active `entity_relations` (`belongs_to`/`part_of` parents plus up to 3 cross-chapter neighbor pointers `→ TP<n>(Name)`).
[`contextbuilder.PartitionDirectory`](../internal/contextbuilder/use.go) and [`directory.go`](../internal/contextbuilder/directory.go) render BP2 L2b as a byte-stable 2-level tree (top-level `AR*` chapters with indented active `PJ*` projects, up to 4 core `TP*` child topics per area, cross-chapter `→` links, and one compact `SF:*` line), moving inactive one-off historical projects out of resident BP2.
When JEV runs, [`RefineDynamicDirectory`](../internal/contextbuilder/directory.go) purifies the L4a dynamic tag list strictly against JEV-kept memories (capped at 12 groups) without mutating the BP2 prefix, preventing tags from JEV-dropped noise memories from leaking into the prompt.

## 6 Prompt Registry and Input Evidence

Store production instructions and templates in `internal/prompts` using `go:embed`.
Give each registered prompt a stable name and content hash.
Keep one authoritative copy of each shared rule.
Hash the final composed instructions as well as their registered components.
Keep output schema identity, exact structure, and field order with the prompt contract.
Dynamic source content remains data supplied by the context builder.

During prompt migration, keep the actual instruction bytes, context order, output schema, and applicable field order unchanged.
Examine final requests, including whitespace and embedded-file newlines.
Move inline instruction fragments and conditional instruction templates into the registry.
Ordinary serialization of source data stays in the context builder.
Change shared instruction meaning only in a separately assigned scope with the required real-model evidence.

An input manifest identifies what the model received and how the application assembled it.
Memory identifiers and prompt hashes alone do not reproduce a complete request.
Keep historical input references distinct from current source previews.
Use private diagnostic snapshots when reconstruction cannot supply the required evidence.
Snapshot retention, access, deletion, and size rules must follow the memory and workflow specifications.
They must not create an independent fact store.

Record the trigger, supplied evidence, model-declared reason, and application decision separately.
A model-declared reason is not proof of its internal reasoning.
Historical missing information stays marked as missing.

Trace work that did not produce an action, including input that did not become a candidate.
For automatic projects, follow source processing, candidate selection, scheduling, budget checks, model decisions, validation, and application.
Keep each exclusion, deferral, unchanged decision, and failure distinct, with its rule version and applicable evidence.
An absent model call or action does not establish why the system did nothing.
Record completed scan coverage and processing progress to distinguish exclusion from work that has not run.

## 7 Activity and Cost Queries

Provide one documented SQL query over a stable read model for an owner's work during a specified local day.
It must answer what happened, what it cost, and the recorded reasons.
Keep the underlying records authoritative. A common view does not require one universal write table.

```mermaid
flowchart LR
    Trigger[Request or background trigger] --> Execution[Business execution]
    Execution --> Calls[Invocations and attempts]
    Calls --> Validation[Application validation]
    Validation --> Action[Executed, skipped, or failed action]
    Calls --> Usage[Settled usage or unknown cost]
    Execution --> View[Activity read model]
    Action --> View
    Usage --> View
```

| Existing record | Meaning and use |
|---|---|
| `action_log` | Actual recorded changes and undo metadata. Link to the execution and calls. |
| `agent_runs` | Deputy work state and results. A run can contain several calls. |
| `model_usage` | Recorded invocation usage. Complete missing coverage through the gateway. |
| `background_usage` | Reservation and settlement data used by budget policy. Keep it distinct from usage aggregation. |
| `background_stage_events` | Processing outcomes, failures, deferrals, and overflow. Link them without duplicating business work. |
| `date_tidy_checks` and other domain decisions | Recorded decisions and reasons. Include both changed and unchanged outcomes where applicable. |
| `activity` and `use_events` | Memory activity and reinforcement. These are not the general team activity stream. |
| `workspace_library_events` | Library version-change counts. They do not describe the work or its reason. |
| `desk_smoke_actions` | Test cleanup associations. They do not supply normal business activity. |

Read each table's migrations before mapping its fields.
The query includes execution identity, event identity, time, function, outcome, summary, reason, evidence, calls, and cost.
Use owner scope and explicit time-zone boundaries.
Keep reversals linked to their original actions.
Keep attempted work, completed work, and deferred work distinguishable.

Aggregate costs by unique invocation before joining actions.
One call used by several actions must not multiply its cost.
Keep retries, partial results, no-change decisions, and unknown outcomes visible.
The view cannot reconstruct reasons or input content that were never recorded.

Early read-only queries can expose existing evidence while the gateway is being migrated.
Mark gaps explicitly. Do not fabricate links from similar timestamps.
Phase 4 uses this read model for visual explanations, management, and recovery.

### Visible Skips and Fallbacks

A skip or fallback must not silently become success.
Record the selected mode, reason, affected stage, dependencies, and applicable coverage loss.
Return that state in the operation outcome and make it available to the relevant status interface.
Keep machine-readable states separate from detailed diagnostic text.

Retrieval without vectors, OCR after vision failure, and an unchanged draft after self-check failure are distinct outcomes.
Queue deferral must remain visible as waiting work. It is not completion.
Unsupported necessary capabilities fail before the call. An authorized weaker mode must remain visible in the returned outcome.

Use visual status and short explanations for users. Do not turn every fallback into a long conversation message.

### Event Records and Triggers

Events have two purposes: activity records and triggers for declared processing.
An event does not select business policy, interpret user intent, or decide whether to create a project.
The secretary, specialist stages, and responsible data owners keep those decisions.
Event dispatch uses explicit registrations. It does not make model calls to select a handler.

Give each recorded occurrence one stable event identity.
Record its owner, type, object identity and version, time, trigger source, root execution, and immediate cause.
Link applicable requests, jobs, proposals, invocation identities, and receipts.
Keep outcomes and reasons distinct from facts about committed data changes.

Repeated delivery keeps the same event identity. It does not create another business occurrence or duplicate activity entry.
One execution can contain several linked occurrences, such as a decision, a model invocation, and an applied action.

The data owner records a committed change and its event within the same transaction.
That transaction also makes the declared background work durable through the existing queue.
A rollback must leave neither a committed-change event nor runnable work for that change.
If delivery preparation is deferred, keep its pending state durable in the same transaction.
Use the existing queue's leases, fencing, duplicate control, and recovery. Do not introduce another queue or event broker.

```mermaid
flowchart LR
    Decision[Secretary or specialist proposal] --> Owner[Responsible data owner]
    subgraph Transaction[One database transaction]
        Owner --> Data[Business change]
        Owner --> Event[Event with trigger and causal IDs]
        Event --> Pending[Durable queue or pending delivery]
    end
    Responses[Central event-response table] --> Pending
    Pending --> Specialist[Named specialist]
    Specialist --> Proposal[Proposal to the responsible owner]
    Event --> Activity[Activity read model]
```

Record skipped and failed operations as outcomes. Do not emit a data-change event for an unchanged or rolled-back object.
Persist failure diagnostics outside an aborted transaction when necessary.
Recording an outcome must not itself trigger business work unless the response table explicitly declares that response.
Activity queries read these records. Events do not replace authoritative business data or require event replay to rebuild it.

### Central Event-Response Table

Keep one authoritative table of event types and their named specialist responses.
Use the same definition for runtime registration and its documented representation.
Each row identifies the producing owner, specialist, relevant input dependencies, job stage, duplicate key, and limit policy.
Do not scatter subscriptions or semantic routing rules through business workflows.
The producer supplies the fact. The specialist prepares a proposal, and the data owner applies the corresponding command.

The table below supplies target responsibilities. Event descriptions are not assigned wire names or implemented subscriptions.
Concrete registrations must follow the verified input dependencies of each existing path.

| Event or trigger | Producing owner | Named response | Existing queue path or activity use |
|---|---|---|---|
| Source version accepted | Input. | Attachment processor or text processor, as declared for the source representation. | `source.parse`, `source.chunk`. |
| Source text available | Input. | Memory extraction specialist. | `source.extract`. |
| Search input changed | Input or memory. | Search index processor. | `source.tokenize`, `memory.index`. |
| Embedding input changed | Input or memory. | Vector index processor. | `source.embed`, `memory.embed`. |
| Statement interpretation input changed | Memory. | Organization and statement comparison specialists. | `memory.organize`, `memory.compare`. |
| Entity comparison input changed | Memory. | Entity candidate and comparison specialists. | `memory.entity_candidates`, `memory.entity_compare`. |
| Handover or date-review input changed | The applicable memory or current-state owner. | Global handover and date-review specialists. | `memory.handover`, `memory.date_tidy`. |
| Project or effort input changed | The applicable memory or workspace owner. | Project handover, effort, and project candidate specialists. | `memory.project_handover`, `memory.effort`, `memory.topic_project`. |
| Scheduled freshness check | Background coordination. | The specialist named by the applicable registration. | Existing scheduling and backfill paths. |
| Operation executed, skipped, deferred, or failed | The responsible service. | Activity recording. No business response by default. | Receipts and recorded outcomes. |

#### Registered Responses

The table below is the registered table, `Responses` in [application setup](../internal/app/responses.go).
The worker's handler table comes from the same rows, and a test keeps this page equal to them.
A stage without a row has no handler. The limit column comes from the stage budgets in storage.

| Stage | Trigger | Producing owner | Named response | Calls in one hour | Duplicate key |
|---|---|---|---|---|---|
| `source.parse` | Source version accepted, with an attachment. | Input. | Attachment processor. | No stage limit | owner, record, record version, stage. |
| `source.chunk` | Source version accepted, with text. | Input. | Text processor. | No stage limit | owner, record, record version, stage. |
| `source.extract` | Source text available. | Input. | Memory extraction specialist. | No stage limit | owner, record, record version, stage. |
| `source.tokenize` | Search input changed for a source. | Input. | Search index processor. | No stage limit | owner, record, record version, stage. |
| `memory.index` | Search input changed for a memory. | Memory. | Search index processor. | No stage limit | owner, record, record version, stage. |
| `source.embed` | Embedding input changed for a source. | Input. | Vector index processor. | No stage limit | owner, record, record version, stage. |
| `memory.embed` | Embedding input changed for a memory. | Memory. | Vector index processor. | No stage limit | owner, record, record version, stage. |
| `memory.organize` | Statement interpretation input changed. | Memory. | Organization specialist. | 40 | owner, record, record version, stage. |
| `memory.compare` | Statement interpretation input changed. | Memory. | Statement comparison specialist. | 40 | owner, record, record version, stage; the stage names the comparison batch. |
| `memory.entity_candidates` | Entity comparison input changed. | Memory. | Entity candidate specialist. | 6 | owner, record, record version, stage. |
| `memory.entity_compare` | Entity comparison input changed. | Memory. | Entity comparison specialist. | 30 | owner, record, record version, stage. |
| `memory.summary` | Episode summary input changed. | Memory. | Summary specialist. | No stage limit | owner, record, record version, stage. |
| `memory.card` | Queued card work from before cards were removed. | Current state. | Queue acknowledgement only. | No stage limit | owner, record, record version, stage. |
| `memory.handover` | Scheduled freshness check: global handover input changed. | Current state. | Global handover specialist. | 2 | owner, record, record version, stage. |
| `memory.date_tidy` | Scheduled freshness check: a remembered date is not a time to show. | Current state. | Date review specialist. | 30 | owner, record, record version, stage; the stage names the class of the date. |
| `memory.project_handover` | Scheduled freshness check: project input changed. | Workspace. | Project handover specialist. | 10 | owner, record, record version, stage; the stage names the project. |
| `memory.effort` | Scheduled freshness check: a project has tasks without an estimate. | Workspace. | Effort specialist. | 10 | owner, record, record version, stage; the stage names the project. |
| `memory.topic_project` | Scheduled freshness check: a topic's evidence changed. | Workspace. | Project candidate specialist. | 2 | owner, record, record version, stage; the stage names the topic, its input hash, and the project page. |
| `memory.graph_weave` | Scheduled freshness check: unwoven knowledge graph entities exist. | Workspace. | Knowledge graph weaving specialist. | 20 | owner, record, record version, stage; the stage names the rule version and batch. |
| `memory.graph_detective` | Scheduled freshness check: periodic behavioral and link-analysis detective scan. | Workspace. | Knowledge graph detective specialist. | 4 | owner, record, record version, stage; the stage names the scan batch. |
| `memory.persona` | Scheduled freshness check for the owner persona. | Workspace. | Persona synthesis specialist. | 2 | owner, record, record version, stage; the stage names the synthesis batch. |
| `memory.butler` | Scheduled or manual email and expiry patrol. | Workspace. | Butler. | 10 | owner, record, record version, stage; the stage names the mail or deadline window. |
| `dream.review` | Scheduled or manual daily review. | Workspace. | Secretary. | 2 | owner, record, record version, stage; the stage names the local review date. |
| `curiosity.explore` | Scheduled or manual public reading. | Workspace. | Scout. | 4 | owner, record, record version, stage; the stage names the run. |

These rows name the responses that exist.
Each new piece of queued work is a recorded event in `recorded_events`, with its owner, stage, object identity and version, time, trigger source, root, immediate cause, and depth in its chain.
The queue sets these identities itself. A job that a handler queues under its lease keeps the root of the handler's job and is one step deeper. Work that a schedule or a request queues starts a chain.
A queue write that meets an existing job adds no event, and a rollback leaves neither the work nor its event.
The freshness checks still find their work by comparing stored hashes on a schedule, not from a recorded change event. A chain therefore ends where a schedule takes over.
Limits for a causal chain and for one event's responses are target work. Their values need the depths that the live instance records.

Multiple named responses are explicit registrations, not a broadcast to every specialist.
Changes to derived fields cannot trigger all responses merely because an object's version increased.
The responsible service checks the response's declared input dependencies before scheduling work.
Record unchanged-input suppression with its reason and coverage information.

### Event Limits and Chain Control

Every event type needs a documented limit policy before its trigger path is enabled.
The policy identifies its counting scope, time window, measured basis, numerical values, and overflow behavior.
Select the values from representative input volume and resource measurements. Do not invent one limit for all event types.
Keep event records durable when processing is deferred. An exhausted processing budget must not erase a committed change.

| Limit | Required control and evidence |
|---|---|
| Responses per event | Bound the number of named responses. Count scheduled, combined, suppressed, and deferred responses. |
| Causal chain | Bound follow-on depth and repeated stage responses within one root execution. Child events retain the original root and counters. |
| Duplicate and unchanged input | Use event identity, response identity, input identity/version or hash, and processing-rule version. Record duplicate delivery and unchanged-input suppression separately. |
| Model amplification | Bound invocation attempts, context, and cost across the causal chain, in addition to stage budgets. Include retries and failed paid calls. |
| Processing capacity | Bound rate, concurrent work, and pending work for the declared owner/type scope. Count excess work and show its waiting state. |

An organization result cannot restart organization indefinitely through a generic memory-change event.
A relevant input change can permit new work, but it cannot reset the current chain's resource limits.
No-change writes must not emit another change trigger.
Combine pending work only when its input contract permits this. Keep the combined-event count and source associations.
Preserve necessary intermediate versions when combining work would change required processing.

Overflow produces an explicit deferred, suppressed, or failed outcome with its reason, affected count, and recovery path.
Cycle or chain exhaustion remains visible for investigation and explicit recovery.
Retries and recovery keep the relevant causal identities. They cannot silently start a fresh chain to bypass limits.
The gateway enforces the applicable call budget supplied by the responsible service.
Index progress and interactive work keep their declared capacity while other event processing waits.

The existing [queue schema](../internal/postgres/migrations/001_memory.sql), [enqueue helper](../internal/postgres/sourcestore/sources.go), and [worker](../internal/worker/worker.go) supply the starting mechanism.
The [handler map](../cmd/pcas/main.go) already names stage responses.
Causal identities of queued work exist since migration `063_recorded_events.sql`.

The causal chain has a limit since 2026-10-12 (`internal/postgres/event_limits.go`, migration `064_event_limits.sql`).

| Item | Value | Basis | Overflow |
|---|---|---|---|
| Depth of a causal chain of queue jobs | 200 | The job history of the live instance on 2026-10-12: 166,049 jobs for 27,474 sources. The deepest real chain is the extraction of an imported conversation, where each segment queues the next. Of 1,447 conversations the longest had depth 36, and the 99th percentile was 10. The limit is about five times the deepest real chain. | A queued job above the limit is not run. It becomes `failed` with the code `chain_limit`, and it is counted as a failure of its stage in the background health. Its row, its root, and its depth stay. The owner's retry command queues it again after the cause is found. |
| Retention of a recorded event | 90 days after its chain has no job that waits or runs | An event is evidence for the investigation of a chain. At the rate of the history above, 90 days are about 1.2 million rows. The jobs themselves are kept. | Removal runs once an hour and writes the count to the log. |

Events for committed data changes, centralized producer mappings, and the other limits of the table above are target work, not existing guarantees.

## 8 State and Recovery Boundaries

Keep model calls outside database transactions.
Prepare versioned input, release the transaction, call the model, and validate affected dependencies before application.
Save paid results before retryable business writes where the existing workflow needs this.

The applicable mutation, action receipt, dependency update, and job acknowledgement complete within one fenced transaction.
Include the corresponding committed-change event and durable trigger delivery in that transaction.
Keep an explicit unit-of-work interface for operations that touch several domains.
The storage adapter implements its transaction. The business service supplies the operation and its checks.

Lease loss prevents commit. Unrelated changes must not invalidate an operation without an affected dependency.

Result recovery keeps owner scope, source access, versions, request identity, and undo rules.
Do not apply a saved result merely because it exists.
Failures keep accepted data. Failed and incomplete work cannot become completed work.
Keep interactive and background progress during scheduling and storage contention.

## 9 Migration and Evidence

Before assigning implementation, record current entry points, dependencies, model paths, writes, recovery paths, tests, and known defects.
Use the architecture to define domain boundaries before selecting a pilot.
A low incoming reference count is only one risk indicator.
The pilot must exercise input, generation, accounting, validation, application, and recovery.

Migrate complete business paths in bounded scopes.
Prompt registration and gateway integration proceed together for each model path.
Complete the pilot pattern, then apply it to the remaining production workflows.
Each migrated path removes its replaced entry points and wrappers.
Temporary adapters need named callers, a responsible maintainer, and a removal condition.

Remove confirmed unused code and duplicate implementations.
For old HTTP interfaces, examine supported clients before retirement.
Keep necessary upgrade migrations and handling for outstanding queue work.
Test upgrade paths in isolated fixtures instead of imposing unsupported old-schema behavior on current production writes.
Place shared functions by responsibility. Do not move unrelated helpers into a general utility package.

Use the same representative data, provider configuration, model, and operation sequences for migration comparisons.
Record the revision, processing-rule versions, input sizes, concurrency, and time zone.
Account for model output variation. Compare state, evidence, actions, and quality rather than requiring identical generated wording.

| Measure | Evidence needed |
|---|---|
| Calls | Invocation count by function and stage, retries, recovery reuse, and duplicate processing. |
| Context | Input size, included records, expanded sources, clipping, and omissions. |
| Cost | Settled invocation cost, estimated or unknown values, and budget reservation differences. |
| Duration | Preparation, retrieval, queue wait, model time, result writes, and total duration. |
| Progress | Interactive response and background completion under representative concurrent input. |
| Quality | Versioned input, raw output, validation result, executed action, and separate known-defect cases. |

Set numerical acceptance targets from measured baselines before each affected scope.
Do not invent reduction percentages or treat increasing cost as a proven structural cause without evidence.
Correct repeated work or avoidable calls in their responsible mechanism when the measurements establish them.
Semantic project, timeline, and task repairs follow foundation completion.

Select tests for changed behavior and invariants.
Separate unit checks from database, browser, and real-model acceptance.
Keep their scope, dependencies, and skipped coverage explicit.

Keep useful concurrency, cancellation, version, deletion, undo, and recovery coverage.
Remove obsolete or duplicate implementation assertions with recorded reasons.
Use architecture checks for forbidden dependencies and provider entry points, not spelling checks for a field name.
Do not copy obsolete implementations into permanent tests or add prompt-wording assertions.

Check resolved provider calls and imports, including channel interfaces and registered diagnostic paths.
Check that business mutations enter their owner's commands and declared storage interfaces.
Physical SQL writes stay in the mapped persistence adapters.
Include direct SQL, database functions, undo, deletion, and cleanup in the write-location inventory.
Text searches alone cannot prove ownership for dynamic SQL or indirect calls.
Use isolated database checks for affected read paths and cross-domain transactions.

Temporary migration exceptions need named callers, a responsible maintainer, and a removal condition.
Check that event responses have one authoritative registration and use the existing queue.
Verify rollback, duplicate delivery, unchanged input, recursive triggers, overflow, and recovery on isolated data.
Measure causal-chain model calls and cost as well as individual stage results.

### Five Test Layers

Complete all five layers within Phase 3.9. Passing one layer does not replace the others.
Build architecture checks first. Build recorded before-and-after replay second, before the next business-domain migration.

| Layer | Required checks and evidence |
|---|---|
| Architecture | Run on each commit. Resolve provider calls, registered instructions, and owner write boundaries. Include indirect writes and explicit temporary migration exceptions. |
| Owner contracts | Use fake models. Check state transitions, version conflicts, one execution per request, undo, and explicit executed, skipped, or failed receipts. |
| Recorded replay | Capture representative real requests, background tasks, and model replies on an isolated production-data copy. Replay before and after each refactor. Compare actions, receipts, and written data. |
| Concurrency and ordering | Keep existing checks. Maintain fixed scenarios from the workflow's operation sequences, including random undo sequences and recorded reproduction seeds. |
| Real-model evaluation | Run versioned recall and work-action datasets through the gateway nightly after gateway completion. Record score trends against the baseline. |

Recorded replay uses the existing saved-model-result mechanism where suitable.
Keep the same initial data, requests, task order, and recorded replies for both revisions.
Replay must not silently call a live provider when a recorded reply is missing.
Keep private data, credentials, actual prompts, and replies outside Git.
Synthetic checks do not substitute for the required production-copy replay.

Business time is an explicit dependency for date interpretation and model input.
Production uses actual time by default. A replay copy can use a fixed case time.
Recording and replay must use the same business time. Preserve the complete input match.

Business time also supplies retrieval activity decay.
Access and applicable-version checks retain their existing execution clocks.

Lease expiry, access checks, timeouts, retries, operational quotas, usage timestamps, and budget settlement use actual time.
Database `now()` remains an execution clock. Record business time and execution time separately.

When migrating a domain, replace its phase-coded tests with behavior-named owner contract tests.
Remove prompt-wording assertions and copied earlier implementations from that migrated domain.
Keep exact output-schema checks, including required field order.
Record each removed check and its replacement or removal reason.

Real-model evaluations require private credentials and an explicit resource budget.
Run them in a trusted scheduled environment. Do not expose credentials through CI triggered by fork pull requests.
Record dataset, revision, model, configuration, scores, resources, failures, and skipped cases for each run.
Evaluation failures remain visible. They cannot overwrite good baseline results.

## 10 Foundation Acceptance (Completed Baseline)

The Phase 3.9 foundation conditions below were completed and remain continuously enforced on every commit as Phases 4, 4.5, and 5 build on top of them.

| Condition | Required proof | Phase 3.9 delivery and remaining follow-up |
|---|---|---|
| Whole-system coverage | Every existing production workflow has a responsible domain, an entry point, and declared dependencies. Include calls outside `internal/postgres`. | Delivered. All production workflows decide in domain packages under `internal/` wired in `internal/app`; see [pilot record](tasks/foundation-domain-pilot.md). |
| Storage boundary | Production business orchestration and prompts have left `internal/postgres`. Storage implements persistence and transactions without provider calls. | Delivered and enforced on every commit by `internal/app/boundaries_test.go` (dynamic storage discovery, no model calls, no prompt imports, vocabulary-only `kernel`, no direct `workspace.ContentHash`). |
| Data ownership | Each business object has one owner. Cross-domain changes use owner commands and receipts. Home and timeline reads cannot mutate their underlying business data. | Delivered for Phase 3.9. `itemstore` owns `work_items` writes (`TestOnlyTheItemOwnerWritesTheItemsTable`), `callstore` owns `model_calls` and paid results (`TestOnlyCallStoreOwnsModelCallsAndResults`), `budgetstore.SpentSinceTx` owns daily reserved spend, and commands/undo/erasure/access decide in domain packages. |
| Gateway coverage | All production application model invocations use the gateway. Explicit checks cover adapters, connection tests, and permitted evaluation paths. | Delivered with zero migration exceptions in `internal/modelcall/provider_boundary_test.go`. Background and interactive call journals are unified in `callstore.Journal`. |
| Prompt identity | Calls resolve registered instructions and templates with hashes. Schema identity and context builder version are available. | Delivered. All production prompts and schemas live in `internal/prompts` via `go:embed`; temporary `prompts.FromText` is removed. |
| Traceable work | One owner-scoped SQL query answers yesterday's work, costs, and recorded reasons. It handles duplicates, reversals, retries, and missing history. | Delivered in `internal/postgres/activitystore/activity_day.go` ([Service Reference](memory-service.md#day-activity)), with the full `/observe` UI delivered in Phase 4 (`2026-12-06`). |
| Visible outcomes | Skips, deferrals, rejected proposals, and authorized fallbacks have recorded reasons and visible returned states. Capability loss cannot silently become success. | Delivered. Deferrals stay out of `model_calls`, unsupported capabilities fail unless `ModeFallback` records `unsupportedFallback`, and self-check fallbacks stay visible. |
| Event boundaries | Events record occurrences and trigger declared specialists. A central response table uses the existing queue. Event handling does not perform semantic routing. | Delivered. `internal/app/responses.go` drives worker handlers and is checked against this page by `TestArchitecturePageShowsTheRegisteredResponseTable`. |
| Atomic event delivery | Committed changes, their events, and durable delivery state share a transaction. Rollback leaves no runnable change event. Duplicate delivery reuses operation identities. Recovery keeps pending work. | Delivered for queue events (`063_recorded_events.sql`, `work.queued` trigger inside the queue-write transaction). Dedicated committed-change events beyond `work.queued` stay deferred to follow-up work. |
| Bounded causal work | Every event type has measured limits, overflow counts, and recovery. Recursive changes and retries cannot bypass root-chain call and cost limits. | Delivered for job chains (`064_event_limits.sql`, 200-depth limit measured from live history, 90-day retention) plus per-stage hourly limits in `internal/app/stagelimits`. Per-event response limits beyond queue stages stay deferred to follow-up work. |
| Reliable state | Affected transaction, version, lease, access, cancellation, deletion, replay, recovery, and undo checks show no migration regression. Existing defects stay separately recorded. | Delivered and verified across 12-slice PostgreSQL integration CI and browser regression tests. |
| Five test layers | Architecture, owner contracts, recorded replay, concurrency and ordering, and nightly real-model evaluation all have evidence under [Five Test Layers](#five-test-layers). | Delivered. Architecture tests, owner contracts, replay diagnostics (exact + identity mapping + runtime-versus-business classification), concurrency/undo tests, and nightly Codex evaluation (`scripts/nightly-eval.sh`) are in place; multi-night trend analysis continues operationally. |
| Resource evidence | Calls, context, costs, duration, and progress have comparable baselines and results. Regressions have resolved causes or an explicit scope decision. | Baseline recorded in [foundation inventory](evaluations/2026-10-08-foundation-inventory.md) and [first live readings](evaluations/2026-10-11-activity-baseline.md); ongoing comparisons continue during post-foundation repairs. |
| Local repair | Investigations locate both an incorrect action and a missing expected action. Trace inputs, candidates, scheduling, decisions, validation, and actual writes. Identify the responsible boundary and its affected checks. | Delivered through domain-separated schedulers, receipts, `model_calls`, `recorded_events`, `background_stage_events`, and `DayActivity`. |
| Completed replacement | Replaced paths are removed. Necessary compatibility has supported callers and a removal condition. No unexplained parallel implementation remains. | Delivered. Legacy routing/answer, unused card generation, duplicate call journals, and all pilot Temporary Parts are removed. Only `ProcessCard` remains for pre-upgrade queue compatibility. |
| Honest quality status | Known business defects remain open with evidence. Architecture acceptance does not claim that those defects are repaired. | Maintained in [Project Status](status.md#known-boundaries) and [Open Issues](tasks/backlog.md). |
| Current documents | The whitepaper, architecture, service reference, status, and executor rules agree. Every document is indexed. | The [documentation index](README.md) covers Phase 6 through `4b9349f6`. |

Test the complete relevant paths through the real default model channel on an isolated data copy when changing model inputs or behavior.
Follow the workflow's release and live-check rules for each authorized code release.
The same boundaries apply to the remaining Phase 6 and Phase 7 work.

## 11 Assignment Boundaries

This specification gives the enforced architecture boundaries and acceptance criteria. It does not authorize an unreviewed database migration.
Each new feature or repair scope identifies its permitted changes, interfaces, recovery guarantees, checks, and obsolete paths to remove.
Only an assigned scope can change an architecture guardrail under [Executor Rules](../AGENTS.md#6-architecture-guardrails).
The [stop conditions](../AGENTS.md#9-stop-and-ask) apply to all unassigned changes.
