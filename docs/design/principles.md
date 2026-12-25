# PCAS Interface Principles

Current interface specification. Updated 2026-12-10.

The interface helps the user start work quickly, see what is happening, and inspect evidence on demand.
The [Whitepaper](../whitepaper.md) gives product behavior and action boundaries.
This document gives presentation rules. It does not change those boundaries.

## 1 Conversation and Results

Use one secretary input on the home page and in each workspace.
Keep the input available while an answer or background action is in progress.
Keep an unsent draft after refresh.
Support optional voice memo recording directly inside the secretary input without leaving the current page.
Show receipts beside the resulting work.
Show the actual outcome, including skipped and failed actions.

Ask only about the field that contains a meaningful ambiguity.

## 2 Visual Information

Use cards for sourced answers, timelines for work, and charts for cost.
Use date blocks and a current-time line for schedules.
Use short text for receipts, reasons, and necessary explanations.
Do not repeat a displayed list in a long paragraph.
Give each source a way to open its source content.

The main action controls are completion, change or undo, and necessary confirmation.
Users can edit a title, note, or document in place.
Show the save status of an edit. Keep the draft when saving fails.

## 3 Home

Make the home page a daily launchpad so the user immediately sees what matters today and can start acting:

1. Greeting with a compact situational pill (location/focus) opening the Situation sheet, plus a shortcut to the full handover and schedule drawer.
2. Launchpad desk: today's focus (`最要紧` / `接下来准备做` with direct completion and step breakdown), up to three simultaneous proactive suggestions above the secretary input (each individually dismissible), and the unified secretary input with voice memo and two quick launch prompts.
3. Unified team activity strip below the input: pending decisions first, active in-flight deputy runs (never repeating ordinary secretary replies, with zero cost/cache/token figures), and automatic background work summary (`你不在的时候`) with undo.
4. Schedule timeline (`今天和接下来`): put only applicable timed entries on the timeline, insert calendar conflict rows directly at their overlap time, show overdue work without making each previous entry an urgent warning, surface an unclear-date count pill (`N 条日期未定`) at the footer when ambiguous dates exist (without cluttering timeline rows), and keep the full schedule and current handover accessible via the `NowSheet` drawer (`全部日程与交接`).
5. Show untimed tasks and live ideas together in `待办与想法`. Filter by kind or by inactivity. Put awakened ideas first until postponed.
6. Show one project list with status, health and the shopkeeper badge. Group projects by area only when at least two areas exist.

Remove empty sections from the daily view. Never show duplicate project lists or cost/cache receipts on the home page.

## 4 Workspace

For projects, show the handover conclusion, blockers, and next action at the top.
Show the handover update time and sources.
During regeneration, identify the previous handover as the previous result.
If there is no handover, show that the handover is unavailable.
Correct underlying information through the secretary.

Use one inline property bar (`.info-line`) whose pills open focused popovers (bottom sheet on mobile) to edit status, schedule/deferral, project membership, priority, or additional fields; never duplicate those controls in a second toolbar.
Show a concise one-line origin summary (`OriginLine`) in the header and open the full case file (`DossierSheet`) on demand via `?panel=dossier` (including one-click `撤销最近改动` when `undoableActionId` is available), keeping cost, token, and raw payload inspection linked to `/observe` rather than printed on the daily workspace surface.
Keep the plan timeline, files, document versions, quick delegation, and deputy results in the workspace.
Show additions and removals when comparing versions.
Show processing and upload failures beside the file.
Keep the secretary input in the same workspace with the project's shopkeeper speaker badge.

## 5 Observation Panel

Put internal processing information in the observation panel across three plain-language top-level views plus a full-screen trace workbench:

- **今天** (`activity`, default): single-column chronological story timeline (`你交代的` / `系统整理`) with collapsible per-hour background rhythm bands (`hourly` rollup + `?hour=N`), filter views (`?view=orders`, `?view=tidy`), and a 1-click raw 24h telemetry / failure drill-down (`?raw=1`, `?raw=1&issues=1`).
- **花费与后台** (`usage`, with `?tab=background` canonicalized to the same merged view): daily spend & cache savings charts, actionable stuck queue jobs separated clearly from historical day failure records (with retry/dismiss actions), stage health, and input coverage gaps.
- **记忆规则** (`memory`): rule-level memory governance over all memories at once (log-scale 3-layer forgetting curves + group overrides, 3 Chinese fill-in-the-blank trust gates, searchable sensitivity/privacy firewall with model trust circles, and a conditional diff save bar).
- **全屏调用追踪工作台** (`/observe/trace`): unified Left Call Tree = Timing Waterfall (`272px`), Prompt Assembly Accordion with proportional vertical Minimap (hidden for single-layer calls like `Embed 向量化文本`) and dashed Cache Boundary, explicit execution-kind tags separating deterministic local DB / external lookup tools (`无独立模型`) from gateway-backed AI sub-agents (`独立模型`), always-on per-step model-stated `原因备注` (gracefully marking missing notes without blocking execution, also available inside collapsed Web & Telegram team summaries), and concrete `errorDetail` display on failed tool invocations.

Show deferral and failure with different status labels, and distinguish actionable stuck background jobs from historical failure logs.
Give the user a path from each result to its action, call payload, and source.
Daily work must proceed without approval of each memory or processing step.

## 6 Errors and Motion

Show the failed step, reason, and available recovery action.
Do not show an expected future action as completed work.
Use empty-state text that agrees with the data.
Limit motion to useful changes, such as new receipts and the current-time line.
Stop nonessential motion during input, pointer interaction, or reduced-motion mode.

## 7 Team Roles, Settings, and Metaphor Discipline

Keep warm team-role identity (`前台总管`, `掌门人`, `区域经理`, `交办`, `交接`) while retiring courier/storefront metaphors (`门店`, `门店街`, `推门巡视`, `委托订单`, `物流中心`, `看包裹`, `退单`) from daily surfaces.

- **Role Playbooks**: put the person first (name, title, badge color, charter, responsibilities, guardrails, and standing rules). Fold `preferredTier`, context assembly details, 7-day call stats, and raw embedded prompts (with SHA-256) inside a default-collapsed `高级：算力档位与底层说明书` section.
- **Situational Anchor**: keep everyday fields (`我是谁`, `我在哪`, `我在干什么`) free of cache-layer jargon; fold the L1/L2/L3 cache layout inside a default-collapsed technical disclosure.
- **Model Routing Precedence**: per-role `preferredTier` takes precedence over the coarse scenario pins in `模型与预算` (unset shopkeepers inherit the deputy tier); surface an explicit notice when role overrides exist.
- **Settings, 3-Tier Multimodal Model Hub & Inputs**: organize Settings into grouped destinations (`通用`, `团队与岗位`, `模型与预算`, `接入`, `数据`) with no duplicate overview tiles. Under `模型与预算`, separate concerns strictly into three tiers: **Tier 1 (`用什么模型`)** assigns all active capabilities in one board (four chat scenes plus vision, ASR, JEV decision, and a locked embedding slot behind `EmbeddingGuardSheet` requiring explicit risk acknowledgement before switching primary embedding models or migrating to 3072d shadow storage), **Tier 2 (`我的模型库`)** manages individual models across all modalities (`chat`, `embedding`, `transcription`, `decision`) with `+ 添加模型`, live per-account model discovery, and inline `测试连通` / `编辑` / `移除` controls, and **Tier 3 (`供应商与订阅`)** centralizes credentials, subscriptions (ChatGPT Codex/OAuth with quota & credit controls, OpenRouter, official/relay APIs, and local engines) with `+ 添加供应商` and default privacy trust tiers. External web search engines (`SearchProviderCard`) live under `接入` (`/inputs`) alongside Gmail, Calendar, Sensors, MCP keys, and custom connectors, sharing the global file import drawer (`openImport`).

## 8 Navigation, Canonical Links, and Shortcuts

Keep top-bar navigation compact with four items: Search (`⌘K` / `Ctrl K`), Library (`/library`), Observe (`/observe`), and Settings (`/settings`, active on both `/settings` and `/inputs`).
Flatten Library into three single-level tabs (`记忆 · 来源 · 目录`, with `列表 | 星图` view switch inside `目录`), keep the personal profile & handover summary (`我的记忆总结`) directly visible at the top of `记忆` alongside a `画像与日程` drawer trigger, and keep training data under Settings (`数据`).

The [Library summary](../../web/src/components/NowPanel.tsx) opens the owner’s deep profile (`深层画像`) when a mirror is available.
Otherwise, show the global handover (`交接底本`) first if it has content.
If neither exists, offer generation only when the [persona service](../memory-service.md#4-current-processing-values) reports available records.
Keep both views accessible during a refresh. Show the generation time, coverage, and any change to the underlying evidence.
Each citation opens its original excerpt and links to the memory or the cited source version.

Normalize all legacy and backend-emitted deep links through `web/src/routes/canonical.ts` using replace redirects that preserve unrelated query parameters and hash fragments.
Expose a single `<main>` landmark per route, zero horizontal overflow down to 390px viewports, keyboard arrow navigation on segmented controls, and one unified `/` shortcut handler that focuses the active page's primary input (or opens search) without leaking through open modals or IME composition.
