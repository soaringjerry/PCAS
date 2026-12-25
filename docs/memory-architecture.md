# PCAS Memory Architecture

Current memory specification. Updated 2026-12-16.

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
| Current state | Handovers, dates, user requirements and the Owner Persona Mirror. | Source dependencies and processing-rule version. |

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

The [input signal policy](../internal/connectors/signal_policy.go) assigns each source to one of four tiers.
Owner statements (`direct_self`) and personal communications (`personal_contract`) can supply statements for extraction.
PCAS stores passive references and media (`attention_and_media`) and sensor readings (`sensor_telemetry`) without extracting statements from each record.
PCAS still indexes available text for full-text and vector search.
The [Input Reference](connectors.md#input-signal-policy) lists connector exceptions.

Extraction uses surrounding conversation when necessary. Each statement and relationship has evidence.
The [extraction rules](../internal/prompts/reference-extraction.txt) exclude unresolved fragments, transient reactions, routine meal and ride receipts, and notices without specific changes.
The original sources remain searchable. A tentative plan can qualify when its subject and purpose are clear.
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

To limit interactive delays, the secretary allows up to 1.5 seconds for a query embedding.
If the embedding times out or is unavailable, [interactive recall](../internal/postgres/intakestore/retrieval.go) records the gap and continues without a query vector.
Cancellation of the turn or failure to save the call record still stops recall.

Retrieval limits cover candidates, relation edges, context size, and traversal depth.
Each limit has a reason, an overflow path, and a count.
A fixed candidate count must not claim complete historical coverage.
Activity affects exposure and ranking. It does not exclude a memory from explicit recall.

## 6 Context for Work

Applicable requests receive the global handover, related dates, and global requirements up to the declared limits.
Scoped requirements enter through related retrieval.
A handover includes its update time. Give priority to newer source information.
Source content and remembered requirements do not authorize unrelated work.

The [global handover](#7-current-state-and-dates) normally draws on up to 260 eligible memories.
Pinned memories and evidence for requirements and deadlines can exceed this limit.
When all citations remain current and permitted, the [Owner Persona Mirror](#owner-persona-mirror) supplies a [read-only L2 brief](../internal/postgres/statestore/roles_situation.go) to the Secretary and Deputy.
Verifiable facts, explicit instructions and newer user decisions always take precedence over persona inferences.

Context depth uses the cost of an error, task scope, user needs, and available time.
The implemented light, medium, and heavy modes permit different retrieval and review budgets.
The service records the mode, groups read, omitted content, and failed reads.

For turns that support evidence tools, the [JEV reader](../internal/contextbuilder/jev.go) (`reader:jev`) screens up to 32 permanent pointer candidates (`M<n>` for claims, `S<n>` for sources; `memory_records.short_id` via migration `087_permanent_short_pointer_ids.sql`) before the secretary opens source originals.
The reader receives a masked query and candidate summaries (drawing up to 12 recalled source excerpts within a 7,200-rune pre-review cap so vector-matched sources reach candidate review). Stable rules and deadlines remain available outside the review.
With a shared OpenRouter key, the gateway defaults to `typesafe/jev-1.14` through the [OpenRouter Decisions API](memory-service.md#openrouter-decisions).
To bound the initial context, the secretary validates the selected pointers, keeps up to six summaries, and opens at most two originals within the shared 1,400-rune verbatim budget.
If the review fails, the secretary retains candidate summaries without opening originals.

The session-stable L2b directory uses permanent typed entity pointers (`AR<n>` area, `PJ<n>` graph project, `TP<n>` topic, `PE<n>` person, `OR<n>` organization, `PL<n>` place, `E<n>` other/unknown, plus fixed `SF:identity`/`SF:taste`/`SF:goal`/`SF:rule`) rather than positional `G<n>` numbers.
Active `entity_relations` organize L2b into a deterministic 2-level tree (Areas → indented active workspace projects and up to 4 core child topics per area, with up to 3 non-vault cross-chapter `→` neighbor pointers per node), while inactive historical projects stay outside BP2 and are recalled on demand.
After JEV finishes, the L4a dynamic tag list is refined strictly from JEV-kept memories (up to 12 groups) so tags belonging only to dropped noise memories do not enter the main prompt.

For ordinary text turns without tool support, the secretary supplies bounded excerpts directly.
The secretary also skips review when fewer than three dynamic candidates total at most 1,400 characters.
See [Execution and Evidence](memory-service.md#3-execution-and-evidence) for the shared excerpt budget.

The system can expand evidence into nearby conversation.
It keeps speaker roles, statement time, source version, and branch identity.
An excerpt is not a complete conversation. Missing context must not be filled with invented details.

The team shares the core by default. User access controls stay available.
External principals use explicit grants.
The system checks access, scope, and affected versions before applying generated work.

## 7 Current State and Dates

Current state includes global and project handovers, a date table, scoped user requirements and the derived [Owner Persona Mirror](#owner-persona-mirror).
It does not use the removed per-group status cards.
Project handovers use current memory, tasks, dates, current document versions, and deputy results.
Each handover statement has a source.

[Migration 077](../internal/postgres/migrations/077_panoramic_handover_members.sql) retains current rules, deadlines and recent or repeated identity, goal and taste statements.
It also includes durable, direct semantic statements about identity, tastes, goals, opinions, other people and progress regardless of age.
Direct statements about people and progress also qualify within 90 days or with two independent sources.
The original identity, goal and taste window remains 30 days or two independent sources.

To bound model input, the [global handover selector](../internal/currentstate/handover/candidates.go) uses a default limit of 260 candidates.
[Storage](../internal/postgres/statestore/status_handover.go) reads current revisions and supporting evidence in a batch to assess trust. It excludes inferred statements.
The selector keeps all eligible pinned memories and all eligible memories that support requirements or deadlines, even above the limit.
The selector ranks other candidates for the remaining places. Storage records the number omitted in `omittedMemories`.
See the [ranking rules](memory-service.md#4-current-processing-values).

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

### Owner Persona Mirror

The [persona service](../internal/workspace/persona/) derives behavioral patterns from current statements and sources.
[Migration `076_owner_persona_mirror.sql`](../internal/postgres/migrations/076_owner_persona_mirror.sql) stores one mirror per owner with its statistics and versioned evidence references.

Rule version 2 excludes assistant replies, text shorter than eight characters and automated payment, billing and shipping notices before clustering.
The dossier samples identity, worldview, tastes, projects, relationships and attention to liked or bookmarked X posts.
It filters known owner aliases from people and reads X authors from post bylines. The sync account does not establish authorship.

The [vector calculation](../internal/workspace/persona/vectors.go) subtracts the mean vector for each combination of channel and modality.
For groups with fewer than four vectors, it uses the global mean.
Before [topic clustering](../internal/workspace/persona/clustering.go), the service separates positive, negative and neutral observations by polarity.
The resulting dossier compares stated preferences with observed behavior. A bookmark or like alone does not establish agreement.

The `memory.persona` stage uses the dossier to generate the mirror.
Each `[E*]` citation, such as `[E2]`, identifies a specific statement or source version.
The [validator](../internal/workspace/persona/parse.go) discards patterns and contrasts without valid evidence references.

On each read, [storage](../internal/postgres/statestore/persona_store.go) checks the cited versions and access rules.
If any cited statement or source changes, becomes restricted or leaves the current record set, PCAS withholds the mirror and its L2 brief.
This includes superseded versions, withdrawn sources and retired statements.
The owner can still read current statistics and [request a refresh](memory-service.md#2-http-interfaces).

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

The virtual Markdown repository and the knowledge graph read the same memory records.
Under `/v1/workspace/knowledge`, the repository provides `/tree`, `/node` and `/export.zip`. The graph uses `/graph`.

### Memory Layers and Graph Edges

Migration `065_knowledge_graph_p5_ready.sql` adds `memory_layer` to each statement revision (`semantic`, `episodic` or `reference`).
It also adds `entity_places` for coordinates, `memory_signals` for sensor events and `memory_patterns` for habit candidates.

Migration `067_ontology_hierarchy_and_curation.sql` adds `entity_relations` and `entity_curation_proposals`.
[Graph assembly](../internal/postgres/statestore/knowledge_graph_assemble.go) preserves explicit parent links (`hierarchy`), which also appear in `/tree` and `/node`.
It links entities that occur in the same statement (`claim`) or in different turns of one conversation (`conversation`).

### Source-Context Organization and Reversible Curation

During [organization](../internal/prompts/organize.txt), PCAS supplies each statement's `sourceTitle` and the conversation's `contextEntities`.
The title and related entities help distinguish deliverables with the same label, such as `A1` in two courses.
PCAS stores parent links in `entity_relations`.

The [ontology curator](../internal/postgres/statestore/ontology_curator.go) checks structure without a model at `GET /v1/workspace/knowledge/audit`.
For a [semantic audit](../internal/workspace/ontology_ai.go), `POST /v1/workspace/knowledge/audit/ai` requests one model call through the gateway.
Both audits propose changes for review.

| Proposal | Effect |
|---|---|
| `split_by_source` | Assign statements with a shared label to the applicable course or project. |
| `merge` | Combine duplicate entities and transfer statement references, mentions and aliases. |
| `reparent` | Set the parent of a deliverable, project or person. |
| `retype` | Correct the entity type. |
| `hide` | Remove an entity from the graph view and retain its memory. |

The owner can preview or apply a [batch sweep](memory-service.md#unknown-entity-cleanup) with `POST /v1/workspace/knowledge/audit/unknowns`.
The curator checks active, visible `unknown` entities for typed twins, which are duplicate records that already have a type.
It compares names, aliases, type indicators and mention roles.
It can request model review for unresolved identities.
With `autoApply`, only unambiguous merges and type changes with at least 90% confidence qualify for automatic application.
A preview saves no changes.

PCAS saves an undo snapshot for each applied proposal and records the action in `action_log`.
The curator undoes the latest batch in reverse order. Owners can undo individual proposals at `POST /v1/workspace/knowledge/proposals/{id}/undo`.

### Relational Knowledge Graph v2

Migrations [073](../internal/postgres/migrations/073_relational_knowledge_graph.sql) and [074](../internal/postgres/migrations/074_graph_v2_integrity_and_lifecycle.sql) add typed relations, validity intervals and evidence references.
The [graph domain](../internal/workspace/graphintel/) distinguishes `fact`, `inferred`, `selector` and `hypothesis` relations.
The Detective uses `hypothesized_link` to keep hypotheses separate from the 18 other predicates.
[Graph storage](../internal/postgres/statestore/knowledge_graph_snapshot.go) retains claim and source IDs for evidence.

Graph views and exports include `organization` entities.
[Edge scoring](../internal/workspace/graphintel/topology_scoring.go) uses pointwise mutual information, channel diversity and recency.
To keep less frequent contacts visible, `SelectBalancedEdges` protects local links and maximum spanning forest edges.
PCAS calculates Louvain communities and Brandes betweenness on the owner's graph.
[Selectors](../internal/workspace/graphintel/selectors.go) link entities through email addresses, domains, Gmail threads, course codes and URL hosts without model calls.

[Extraction](../internal/prompts/structured-extraction.txt) can supply relations with supporting evidence.
The [Graph Weaver](../internal/workspace/graphintel/weaver.go) (`memory.graph_weave`) infers relations through the model gateway and tracks progress in `graph_weaver_state`.
Owners can request a scan at `POST /v1/workspace/knowledge/weave`.
To limit background costs, [stage limits](../internal/app/stagelimits/stagelimits.go) allow 20 Weaver calls and four Detective calls per rolling hour. Excess jobs wait for capacity.

### Graph Detective

The [Detective](../internal/workspace/graphintel/detective_service.go) (`memory.graph_detective`) first identifies candidates without a model.
It checks six kinds of patterns (`say_do_gap`, `silence_cliff`, `semantic_bridge`, `temporal_resonance`, `structural_hub` and `conflict_double_bind`).
The [semantic bridge check](../internal/workspace/graphintel/detective_miners_structure.go) compares statement vectors for entities more than two hops apart or in separate components.
The [temporal check](../internal/workspace/graphintel/detective_miners_temporal.go) tests associations across independent weeks and checks for counterexamples.
A [model review](../internal/prompts/graph-detective.txt) then checks the evidence for coincidences and counterexamples.

When other behavioral patterns qualify, the Detective keeps at most one expiry candidate per scan.
It keeps the highest-ranked expiry so other patterns can reach review.
If only expiries qualify, the usual limit of four candidates for that pattern applies.

For each [expiry](../internal/workspace/graphintel/detective_expiry.go), the Detective selects at most one specific primary entity and an optional partner.
It excludes `area` nodes and nodes that represent the owner.
It ranks evidence from the triggering claim first, then evidence from the same source, followed by related text.

For insights of the same kind, the [duplicate check](../internal/workspace/graphintel/detective_duplicates.go) matches claim IDs first.
It then matches distinct source IDs among the remaining references.
Each evidence set must contain at least two references. A match requires at least 60% overlap in the smaller set.
Within a scan, the Detective keeps the candidate with the highest score.

A manual scan at `POST /v1/workspace/knowledge/detective/run` returns only active insights.
The [drawer](../web/src/components/GraphInsightsDrawer.tsx) checks each card's state before display.
PCAS updates an active match in place. Confirmed or dismissed matches prevent new cards.
See [Detective insights](memory-service.md#detective-insights) for additional expiry and feedback rules.

The [graph view](../web/src/components/GlobalKnowledgeGraph.tsx) supports one-hop and two-hop expansion, path searches, semantic bridges and [edge evidence](../web/src/components/GraphEdgeSheet.tsx).
Owners can review insights at `POST /v1/workspace/knowledge/insights/{id}/feedback`.
The secretary and deputy can inspect the graph with the read-only `archivist_investigate_graph` tool.
