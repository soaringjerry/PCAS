# PCAS Implementation Plan: Named Subagent Roles, Playbooks, Situational Anchor, Delivery Orders & Six-Element Task Dossier

> **Status: Completed & Archived (Merged into `main` at `f7692d97` on 2026-12-09).**
> All milestones below were delivered, verified, and deployed live. Subsequent releases (`11689b2f`–`7b33dfce` and later) refactored the daily UI/UX (replacing `OrderTrackerStrip`, `ShopDirectory`, and inline `TaskDossierCard` with `TeamActivity`, unified Home project cards, header `OriginLine`, and on-demand `DossierSheet`) and added budget/429 hardening plus the unified Model & Multi-Search Provider Hub.
> See [docs/status.md](docs/status.md) and [docs/design/principles.md](docs/design/principles.md) for current live behavior.

Original branch: `feat/named-roles-orders-dossier-ux`
Original base: `main` (`06e55020`)

## Product & Architectural Goals

1. **Single Front Door + Walkable Role Workspaces**: Front-desk Secretary (`阿序 · 前台总管`, customizable) remains the sole direct entry point handling all requests end-to-end, while users can walk into any role's workspace (`/t/:id`, `/library`, `/inputs`, `/observe`, `/settings`) or inspect any role's Playbook at any time.
2. **Named Subagent Roles & Visible 《岗位说明书》 (Playbooks)**:
   - Decouple **Role Identity (Subagent Profile)** from **Model Provider (Compute)**.
   - 6 core named roles (`secretary`, `deputy`, `archivist`, `scout`, `butler`, `auditor`) + dynamic **Project Shopkeepers** (`shop:<projectId>`) & **Area Managers** (`area:<entityId>`).
   - Every role exposes a readable Playbook: human charter, write authority level, guardrails, live embedded system prompt + SHA-256 hash from `internal/prompts`, editable "主人便签" (standing rules), custom name/title/badge color, and 7-day usage/cache stats.
3. **Situational Awareness ("我是谁 · 我在哪 · 我在干什么") + 3-Layer Prompt Cache Architecture**:
   - Unified situational snapshot synthesized from `me/` claims, global `assistant_requirements`, latest 0-LLM `memory_signals`/`entity_places` geofence, timezone, `handover`, `in-progress` tasks, `schedule`, plus user pins (`owner_situation`).
   - Deterministic 3-layer cache-friendly context composer: **L1** (Global Stable Prefix: Charter + Who + Global Rules) -> **L2** (Frozen Shop/Role Snapshot: Area Brief + Handover + Role Standing Rules, version-hashed & deterministically ordered) -> **L3** (Short Dynamic Tail: Live Where & Now + Current Time + Request).
   - Real prompt cache token & savings accounting (`cached_input_tokens`, `cache_write_tokens`, `cache_savings`) parsed across OpenAI Chat, OpenAI Responses, Anthropic Messages, and Codex, stored in `model_usage`, and surfaced in `/observe` and Order receipts.
4. **Six-Element Task Dossier (`时间 · 地点 · 人物 · 起因 · 经过 · 结果`)**:
   - Synthesizes any Task / Project / Idea into a structured, human-scannable Case File with clickable source origins, real-world people + AI team members, chronological logistics timeline, and deliverables/undo receipts.
5. **Delivery / Courier Order Tracking UX & Shop/Area Directory**:
   - Unified Order read model (`GET /v1/workspace/orders`) aggregating turns, `agent_runs`, `model_calls`, `action_log`, and billing/cache receipts into courier-style waybills.
   - Area Manager + Project Shop directory (`GET /v1/workspace/shops`) with deterministic 0-LLM workload/deadline health summaries.
   - Seamless integration across Home (`/`), Workspace (`/t/:id`), and Observation Panel (`/observe?tab=orders` + `CallPayloadSheet`).

## Milestones & Verification Matrix

### Milestone 1: Migration `069` & Real Prompt Cache Accounting
- [ ] Add `internal/postgres/migrations/069_roles_situation_and_cache_metrics.sql` (`role_profiles`, `owner_situation`, `model_usage` cache columns).
- [ ] Parse real cached tokens in `internal/ai/provider.go` & `internal/ai/codex.go`; compute cache-discounted cost & `CacheSavings` safely.
- [ ] Propagate cache metrics through `internal/modelcall`, `internal/postgres/usagelog`, `internal/postgres/activitystore`.
- [ ] Verify: unit tests, edge/property tests (overflow, negative, free providers, legacy schema compatibility), `boundaries_test.go`, and Postgres integration tests.
- [ ] Commit milestone cleanly.

### Milestone 2: Named Roles, Playbooks, Situational Anchor & 3-Layer Cache Composer
- [ ] Add `internal/workspace/roles` (named roster, charter/playbooks backed by live `internal/prompts`, validation, situational synthesizer, deterministic L1/L2/L3 cache composer).
- [ ] Add storage adapter `internal/postgres/statestore/roles_situation.go` (strictly SQL, zero Chinese strings, zero prompt imports).
- [ ] Wire situational anchor & role standing rules cleanly into Secretary & Deputy context without breaking existing contracts.
- [ ] Add HTTP routes `GET/PUT /v1/workspace/roles`, `GET/PUT /v1/workspace/situation`.
- [ ] Verify: unit tests, L1/L2 byte-stability property tests across shuffled inputs, concurrency tests, Postgres integration tests.
- [ ] Commit milestone cleanly.

### Milestone 3: Delivery Orders, Shop/Area Directory & Six-Element Task Dossier
- [ ] Add `internal/workspace/orders` (order aggregation, 4-stage delivery stepper, role attribution, itemized cache receipt) and `internal/workspace/dossier` (6-element case file synthesizer + Area/Shop health aggregator).
- [ ] Add read-only storage queries `internal/postgres/activitystore/orders.go` and `internal/postgres/workspacestore/dossier.go`.
- [ ] Add HTTP routes `GET /v1/workspace/orders`, `GET /v1/workspace/shops`, `GET /v1/workspace/items/{id}/dossier`.
- [ ] Verify: unit tests, stress tests (large histories, concurrent access, missing links), Postgres integration tests.
- [ ] Commit milestone cleanly.

### Milestone 4: Master-Craft Frontend UI/UX
- [ ] Global Situational Awareness pill ("我是谁 · 我在哪 · 我在干什么") + Team Roster & 《岗位说明书》 SideSheet (`RolePlaybookSheet`, `SituationTeamBar`).
- [ ] Home (`/`): Named Single Front-Door Secretary + Live Delivery Order Tracker Strip (`OrderTrackerStrip`) + Area & Shop Directory (`ShopDirectory`).
- [ ] Workspace (`/t/:id`): Shopkeeper badge + Six-Element Task Dossier (`TaskDossierCard`) with clickable sources, role badges, and payload inspector links.
- [ ] Observation Panel (`/observe`): Logistics Orders tab (`ObserveOrdersTab`) with courier waybills, itemized cache-savings receipts, and 1-click `CallPayloadSheet` drill-down + cache metrics in Usage/Activity.
- [ ] Verify: `npm run lint`, `npm run type-check`, `npm run build` (Node 22).
- [ ] Commit milestone cleanly.

### Milestone 5: Full-Stack Verification, Playwright E2E, Adversarial Review & Refactor Loop
- [ ] Spin up isolated `pgvector/pgvector:0.8.2-pg16-bookworm` container and run full `make check` + `make test-integration`.
- [ ] Write & run Playwright E2E suite `web/tests/team-roles-orders-dossier.spec.ts` + regression check on existing Playwright specs against real backend.
- [ ] Adversarial code review pass: hunt for security/IDOR, XSS, race conditions, N+1 SQL, cache-busting bugs, UI polish issues; write failing counterexample tests, fix, refactor, and re-verify 100%.
- [ ] Clean up temporary test DB container and write `MORNING_REPORT.md`.
