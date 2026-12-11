# PCAS Memory Architecture

Current memory specification. Updated 2026-12-09.

The core keeps sources, interprets changes, retrieves information, and supplies current context to the team.
Product requirements are in the [Whitepaper](whitepaper.md#3-memory-core).
Code paths and HTTP interfaces are in the [Service Reference](memory-service.md).
[Project Status](status.md) lists implementation gaps.

## 1 Layers and Identity

| Layer | Stores or produces | Identity |
|---|---|---|
| Context | Original messages, files, media, and conversation context. | Source ID and version. |
| Structured | Entities, statements, evidence, relationships, and time. | Record ID and version. |
| Vector | Semantic indexes of stored text. | Record reference, provider, model, and dimension. |
| Current state | Handovers, dates, and user requirements. | Source dependencies and processing-rule version. |

Keep source media and parsed representations as different objects.
Vectors, summaries, and handovers are derived data. They must not create an independent fact store.
A workspace has a scope in the shared core. Related retrieval can extend outside that scope.

## 2 Structured Objects

| Object | Meaning |
|---|---|
| Entity | A person, place, organization, object, or project with a stable ID. |
| Alias | A different name for an entity, with evidence. |
| Episode | A related experience or discussion with linked messages and files. |
| Statement | An independently correctable fact, preference, intention, plan, or decision. |
| Evidence | A source location or execution record that supports or contradicts a statement. |
| Relationship | An evidenced connection, such as membership, dependency, change, or correction. |
| Group | A scope for a person, project, topic, domain, or type of personal information. |
| Date entry | A deadline, appointment, recurring arrangement, or unresolved date with a source. |
| User requirement | A lasting instruction about team behavior, with an applicable scope. |
| Habit | A pattern with evidence, a statistical period, uncertainty, and applicable time. |

One statement can belong to several groups.
Names alone do not prove that two entities are the same.
Statements keep their subject, value, scope, expression type, evidence, and time.
Memory confidence, activity, and task status are different properties.
Habit statistics and advanced episode association stay targets where the code does not supply them.

## 3 Time and Change

The core distinguishes three time axes:

- Event or validity time: when an event occurs or a statement applies.
- Statement time: when the source expresses the information.
- Record time: when PCAS stores the information.

Unknown times and time ranges stay explicit.
A late import must not replace newer information only because PCAS stored the imported source after it.
New information can repeat, supplement, change, or correct an earlier statement.
Compatible statements can coexist. Repeated evidence can strengthen one statement.

A replaced statement leaves the current view but stays available in history.
A correction keeps its reason and source.
Quotation, uncertainty, negation, and speaker identity stay part of the meaning.
An AI reply can give context. It does not become the user's decision.

## 4 Input and Processing

The system first saves the source, its identity, its version, and the necessary work event.
The source write and work event use one transaction.
Parsing, chunking, extraction, indexing, and vector generation can proceed asynchronously.
Duplicate source versions do not create duplicate records.
Unprocessed sources stay available for retrieval. Show the coverage gap.

Extraction uses surrounding conversation when necessary. Each statement and relationship has evidence.
Keep branches and speaker roles different. Shared branch content must have duplicate control.
Comparison selects candidates from related scopes and entities.

The model identifies semantic repetition, compatibility, replacement, and alias identity.
The program validates identities, types, dates, references, and output structure.
The system must not make a semantic decision from string similarity alone.

Processing rules have versions. Rule changes identify affected records for bounded reprocessing.
After an interruption, continue from saved progress without a complete restart.

## 5 Retrieval

| Purpose | Context requirements |
|---|---|
| Continue work | Current objects, applicable requirements, task state, and related sources. |
| Recall a past statement | Statement time, entities, expression type, source context, and subsequent changes. |
| Read complete history | Linked sources and versions, branches, pagination, and coverage gaps. |

The query plan identifies explicit conditions and uncertain hints as different input types.
Structured retrieval uses reliable conditions. Text and vector retrieval supplement the result.
If the system removes an uncertain query condition, show the reason.
The system checks source text and current versions before supplying working context.

For the Chengdu example, "last year" refers to statement time when the user asks what they said last year.
Place, subject, and intention type select related statements.
Related conversation can supply content that does not repeat the place name.
Show completed and canceled intentions in history.

Lexical and vector scores have different scales.
The team path combines their ranks where rank fusion applies.
The public fallback path must not claim the same ranking without a code check.

Retrieval limits cover candidates, relation edges, context size, and traversal depth.
Each limit has a reason, an overflow path, and a count.
A fixed candidate count must not claim complete historical coverage.
Activity affects exposure and ranking. It does not exclude a memory from explicit recall.

## 6 Context for Work

Applicable requests receive the global handover, related dates, and global requirements up to the declared limits.
Scoped requirements enter through related retrieval.
A handover includes its update time. Give priority to newer source information.
Source content and remembered requirements do not authorize unrelated work.

Context depth uses the cost of an error, task scope, user needs, and available time.
The implemented light, medium, and heavy modes permit different retrieval and review budgets.
The service records the mode, groups read, omitted content, and failed reads.

The system can expand evidence into nearby conversation.
It keeps speaker roles, statement time, source version, and branch identity.
An excerpt is not a complete conversation. Missing context must not be filled with invented details.

The team shares the core by default. User access controls stay available.
External principals use explicit grants.
The system checks access, scope, and affected versions before applying generated work.

## 7 Current State and Dates

Current state comprises global and project handovers, a date table, and scoped user requirements.
It does not use the removed per-group status cards.
Project handovers use current memory, tasks, dates, current document versions, and deputy results.
Each handover statement has a source.

Affected changes invalidate the applicable view. Unchanged input does not trigger an unnecessary rewrite.
During regeneration or failure, the previous accepted handover stays available with its update time.
Corrections apply to the underlying memory or task.

Date storage and date display have different responsibilities.
An extracted date can refer to a past event, quotation, consideration, or active commitment.
The home schedule displays applicable timed work.
Unresolved dates and arrangements without a usable time stay outside the home timeline.
Closing a date marks the applicable memory version as done, dropped, or transferred to a task.

The source memory stays available. Undo restores date state when its dependencies permit restoration.
Background date review records its decision and reason. Uncertain results keep the previous state.

## 8 Consistency and Recovery

Structured writes use version checks and atomic events.
Workers use leases and fencing tokens. A worker that loses its lease cannot commit.
Generated work is checked against affected dependencies before application.
An unrelated change must not invalidate the complete request without a related dependency.

Each model stage has its own call budget.
The system records deferred work and the reason for deferral.
Interactive and background work must continue to make progress: when upstream subscription quota windows approach saturation (85% 5h / 92% 7d on Codex) or return HTTP 429 with zero usage (`provider_rate_limited`), background jobs defer cleanly without burning attempts or fabricating usage charges so interactive turns retain headroom.
Failed calls or invalid output must not overwrite accepted data or mark unfinished work as complete.
Saved model results can be retried for storage without a new model call.

Deletion clears selected records and affected copies, including training exports where applicable.
A source outside the selected deletion scope stays stored.
Minimal markers prevent blocked content from returning through import.
Corrected data must not revert when a previous archive is imported again.

## 9 Activity and Learning

User mention, confirmation, and adoption can strengthen activity up to configured limits.
System retrieval, display, and repetition do not count as user adoption.
Decay affects exposure. It does not delete a fact or complete a task.
Reminder state and memory activity are different properties.

Habit statements keep evidence and a statistical period.
User feedback can revise a habit. A lack of undo is not an automatic correctness label.
Training samples keep sources and versions.

## 10 Verification

Test recall, current work, and correction as complete paths.
Use incorrect dates, matching names, quotations, subsequent changes, missing media, and unrelated content as interference.
Measure evidence recall, object errors, state errors, correction effects, context size, and response time.
Use representative group sizes and concurrent input, scheduling, and user requests.
Examine real model output when a change affects context, prompts, or output format.

The [Whitepaper](whitepaper.md#11-product-acceptance) gives product scenarios.
Reports apply only to their recorded scope.

## 11 Knowledge Graph, Virtual Repository, and Ontology Governance

The memory core projects directly into a read-only virtual Markdown repository (`/v1/workspace/knowledge/tree`, `/node`, `/export.zip`) and a full-canvas interactive Global Knowledge Graph (`/v1/workspace/knowledge/graph`) without duplicating canonical records.

### Memory Layers and Multimodal Runway
Migration `065_knowledge_graph_p5_ready.sql` classifies each claim revision into `memory_layer` (`semantic`, `episodic`, or `reference`) and adds `entity_places` (geofence coordinates), `memory_signals` (zero-LLM sensor/location/activity events), and `memory_patterns` (statistical habit candidates).

### Explicit Hierarchy and Multi-Signal Graph Edges
Migration `067_ontology_hierarchy_and_curation.sql` adds `entity_relations` (`belongs_to`, `part_of`, `related_to`, `works_on`, `located_in`, `teaches`) and `entity_curation_proposals`.
`ReadKnowledgeGraph` builds edges across three distinct tiers:
1. **`hierarchy`**: Explicit parent-child ontology links from `entity_relations` (always preserved in the graph backbone and mirrored as nested children in `/tree` and `/node`).
2. **`claim`**: Direct single-claim entity co-occurrence.
3. **`conversation`**: Specificity-weighted co-occurrence across the same `source_contexts.conversation_key`, rescuing people, places, and sub-tasks mentioned in sibling turns of the same conversation from appearing as false orphans.

### Source-Context Organization and Reversible Curation
- During background `organize`, each claim batch is enriched with its `sourceTitle` (`source_versions.title`) and sibling `contextEntities` from the same conversation thread, while [organize.txt](../internal/prompts/organize.txt) forbids declaring bare generic deliverable labels (such as `A1`, `Assignment 1`, `Lab 1`, `作业`, `报告`) as top-level projects and wires optional `parent` declarations into `entity_relations`.
- The hybrid Ontology Curator ([ontology_curator.go](../internal/postgres/statestore/ontology_curator.go), [ontology_ai.go](../internal/workspace/ontology_ai.go), `/v1/workspace/knowledge/audit` & `POST /v1/workspace/knowledge/audit/ai`) pairs a fast 0-token structural scan with an on-demand, single-call production AI deep semantic audit (~3.5K–5.5K tokens through the configured Multi-Model Router, logged in `model_usage`) for optimal quality-to-cost ratio, proposing reversible governance actions:
  - `split_by_source`: splits mixed generic deliverable tags (e.g. `A1` spanning multiple courses) back into each claim's true parent course/project using conversation titles, claim text, and sibling entities.
  - `merge`: resolves cross-type exact duplicates (e.g. a project/tool erroneously also extracted as a `person`), migrating `claim_revisions.subject_id`, `claim_mentions` (with normalized role), and `aliases` via `entity_merges`.
  - `reparent`: establishes parent-child links (`belongs_to`) for single-course deliverables, sub-projects, course staff, and project-to-area ownership.
  - `retype` and `hide`: corrects misclassified entity types or folds isolated 1-claim clutter out of the graph without deleting any underlying memory.
- Every applied curation proposal stores a complete JSON rollback snapshot and logs to `action_log`, supporting 1-click Undo (`/v1/workspace/knowledge/proposals/{id}/undo`).
- **Production AI Semantic Ontology Audit** ([ontology_ai.go](../internal/workspace/ontology_ai.go), [ontology-audit.txt](../internal/prompts/ontology-audit.txt), `POST /v1/workspace/knowledge/audit/ai`): complements the 0-LLM deterministic structural audit with a single compact gateway-tracked LLM call (~18K input tokens) over the top entity taxonomy to uncover semantic `reparent`, `merge`, `retype`, and `hide` proposals, which enter the same reviewable and 1-click reversible proposal queue.


### Relational Knowledge Graph v2: Property-Graph Weaving, Hard Selectors & Detective Engine (`073`)
Migration `073_relational_knowledge_graph.sql` upgrades the relational graph layer into an investigative property-graph database backed by PostgreSQL + pgvector, with pure domain logic in [internal/workspace/graphintel](../internal/workspace/graphintel/) and storage adapters in [knowledge_graph_v2.go](../internal/postgres/statestore/knowledge_graph_v2.go) and [graph_intel.go](../internal/postgres/statestore/graph_intel.go):
- **18-Predicate Bitemporal Property Graph & Epistemic Isolation**: `entity_relations` adds 18 investigative predicates (`belongs_to`, `part_of`, `located_in`, `works_at`, `represents`, `manages`, `teaches`, `collaborates_with`, `knows`, `works_on`, `uses`, `depends_on`, `funds_or_grants`, `produces`, `applies_to`, `causes`, `blocks`, `related_to`), `epistemic_tier` (`fact` | `selector` | `hypothesis`), concise Chinese `label`, `valid_from` / `valid_to`, and `evidence_claim_ids` / `evidence_source_ids` JSONB arrays. Observed facts and hard selectors are rendered solid; detective statistical hypotheses stay isolated as dashed edges until owner confirmation.
- **First-Class `organization` Entities & Zero-Orphan Topology**: `organization` entities (companies, universities, vendors) are first-class citizens across `/tree`, `/node`, `/graph`, `/subgraph`, `/path`, and `.zip` exports. `SelectBalancedEdges` combines Owner Ego De-biasing, PMI × cross-channel × recency scoring, per-node Top-3 edge protection, and Maximum Spanning Forest bridges so low-frequency contacts never appear as false orphans on the canvas. Louvain community detection and Brandes betweenness centrality are computed on the full owner graph.
- **Zero-LLM Hard Selector Index**: `entity_selectors` deterministically extracts non-generic corporate email domains, named email addresses, Gmail threads, course codes, and URL hosts to link people, organizations, and projects without LLM calls.
- **Autonomous AI Graph Weaver (`memory.graph_weave`) & Real-Time Extraction Relations**: `structured-extraction.txt` accepts optional grounded top-level `relations` persisted during extraction, while `memory.graph_weave` (20 calls/hr, watermarked in `graph_weaver_state`, [graph-weave.txt](../internal/prompts/graph-weave.txt)) incrementally weaves entity neighborhoods via `modelcall.Gateway` (`purpose='graph_weave'`). Owners can also trigger on-demand weaving via `POST /v1/workspace/knowledge/weave`.
- **Two-Stage Criminological/Behavioral Detective (`memory.graph_detective`)**: Stage 1 mines 6 statistically guarded candidate classes with zero LLM calls (`say_do_gap`, `silence_cliff`, `semantic_bridge` via pgvector centroids ≥ 0.78 across ≥ 3 hops, `temporal_resonance` via one-tailed Fisher exact test + Benjamini-Hochberg FDR + ≥ 3 independent ISO weeks + counterexamples, `structural_hub`, and `conflict_double_bind`). Stage 2 runs an AI falsifier ([graph-detective.txt](../internal/prompts/graph-detective.txt), `purpose='graph_detective'`, 4 calls/hr) that rejects coincidences and attaches raw evidence timelines. Owner feedback (`POST /v1/workspace/knowledge/insights/{id}/feedback`) promotes confirmed hypotheses to solid facts or permanently suppresses dismissed `dedupe_key` patterns.
- **Investigation Canvas & Specialist Graph Tool**: The frontend upgrades [GlobalKnowledgeGraph.tsx](../web/src/components/GlobalKnowledgeGraph.tsx) with 1–2 hop full-DB Investigation Board expansion (`/subgraph`), Hidden Path + pgvector Semantic Bridge lookup (`/path`), clickable Edge Evidence Sheet ([GraphEdgeSheet.tsx](../web/src/components/GraphEdgeSheet.tsx)), Detective Insights & AI Weaver Drawer ([GraphInsightsDrawer.tsx](../web/src/components/GraphInsightsDrawer.tsx)), ego de-biasing toggle, and temporal evolution scrubber. Secretary and Deputy also gain the read-only `archivist_investigate_graph` specialist tool.
