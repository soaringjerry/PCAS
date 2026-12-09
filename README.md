# PCAS

PCAS is an open-source, self-hosted personal AI support team built on one shared PostgreSQL + pgvector memory core.
The secretary, deputy, project workspaces, knowledge graph, observation panel, multimodal inputs, and Telegram companion share the same versioned memory and action system.

## Key Capabilities (Through Phase 5.5+)

- **Daily Launchpad Home, Single Front-Door Secretary & Named Team Playbooks (`/`, `/settings?tab=team`)**: Home opens directly as a daily launchpad — greeting with situational pill, `最要紧` & `接下来准备做` focus strip with 1-click completion and step breakdown, up to 3 proactive suggestions, unified front-door secretary composer with built-in voice memo recording, unified `TeamActivity` strip, schedule timeline with inline calendar conflicts and unclear-date indicator (`NowSheet` drawer), and a single unified project list merging health and Shopkeeper badges. Six core named roles (`secretary`, `deputy`, `archivist`, `scout`, `butler`, `auditor`) plus dynamic project Shopkeepers (`shop:<id>`) and Area Managers (`area:<id>`) each expose a live Playbook (`《岗位说明书》`) showing embedded `internal/prompts` system instructions + SHA-256 hash, guardrails, 7-day cache metrics, editable name/badge/tier, and owner standing rules.
- **Situational Anchor ("Who · Where · What") & 3-Layer Prompt Cache Accounting**: Owner identity, geofence/pinned location, and active focus are injected into both Secretary and Deputy contexts in a deterministic 3-layer cache-friendly layout (`L1` global prefix, `L2` frozen role/shop snapshot, `L3` dynamic tail). OpenAI Chat/Responses, Anthropic (automatic `ephemeral` cache control), and Codex cache read/write tokens and savings (`cached_input_tokens`, `cache_write_tokens`, `cache_savings`) are tracked end-to-end.
- **Workspace Page & Six-Element Task Dossier (`/t/:id`)**: Unified inline property bar (`FactPopover`), top project handover conclusion/blockers/next action, concise header provenance (`OriginLine`), and on-demand Six-Element Case File drawer (`DossierSheet` covering `when`, `where`, `who`, `origin`, `journey`, `outcome` plus one-click undo of the latest reversible change), keeping telemetry and payload inspection cleanly linked to `/observe?view=orders`.
- **Global Knowledge Graph, Memory Summary & Ontology Engine (`/library`)**: Flattened into three single-level tabs — Memories (`记忆`, with inline `我的记忆总结` personal profile & handover summary card at the top), Sources (`来源`), and Directory (`目录`, switching between virtual Markdown `列表` with Obsidian/GitHub `.zip` export and full-canvas interactive constellation `星图`) — plus 0-LLM ontology health audit, single-call production AI semantic audit, and 1-click reversible curation (`split_by_source`, cross-type `merge`, `reparent`, `retype`, `hide`). Training samples and JSONL export live under `/settings?tab=data`.
- **Observation Panel (`/observe`)**: Four top-level views — Activity (`动态`, switching `全部`, delegation orders `?view=orders`, and cross-day automatic tidy review `?view=tidy`), Cost & Calls (`花费`, `?tab=usage`, with full call payload inspection `068_model_call_payloads.sql`), Background & Recovery (`后台`, `?tab=background`), and Access & Policy (`访问`, `?tab=memory`).
- **Unified Settings & External Inputs (`/settings`, `/inputs`)**: Five grouped Settings sections (`通用`, `团队与岗位`, `模型与预算`, `接入`, `数据`). External Inputs (`/inputs`) presents clean channel status cards with single-purpose drawers (`Gmail 设置`, `Gmail 邮件`, `日历`, `常用地点与信号` including live active arrival suggestions), inline per-connector connectivity testing (`POST /v1/connectors/test`), and a global file import drawer (`ImportCenterTab`) reachable from Library, Inputs, and `⌘K`.
- **Unified Model Hub, Multi-Search Pool with Live `web_search` Tool Execution, Exact Budget Breakdown & 429 Hardening (`/settings?tab=models`)**: Single entry point for adding and managing all model providers with 22 curated LLM presets, 7 embedding presets, inline live connectivity testing (`POST /v1/models/pool/{id}/test`), and a multi-search provider pool supporting multiple simultaneous external search engines (Tavily, Parallel Search, Bocha, Brave, Serper, Exa, Jina, local SearXNG, custom) with top-2 parallel fan-out, URL dedup, automatic fallback, per-provider testing (`POST /v1/models/search/providers/{id}/test`), and native `web_search` tool calling wired into OpenAI/Gemini, Responses, and Anthropic secretary & deputy turns. All calls route through `modelcall.Gateway` with per-role/shop tiers, 24-hour Prompt Cache stickiness, exact `budgetBreakdown`, and 5-layer HTTP 429 protection (proactive Codex 5h/7d quota headroom guard pausing background jobs at 85%/92% to protect interactive chat, adaptive background pacing, per-provider exponential cooldown with `Retry-After`, queue-wide LLM deferral, and zero-usage 429 handling).
- **Telegram Super-Bot**: Native command menu (`/today`, `/inbox`, `/todo`, `/idea`, `/cal`, `/mem`, `/runs`, `/status`, `/new`), live `typing` heartbeats, rich Telegram HTML replies (Markdown → HTML with syntax-highlighted code blocks, mobile-friendly tables, auto-expanding `<blockquote expandable>` memory citations, clickable web links, 2-column option packing, and up to 3 tag-balanced UTF-16 chunks), `reply_parameters` threading + Replies 2.0 partial `TextQuote` support, in-place task completion/deferral buttons, rich HTML reminder & deputy-result pushes, voice transcription, native Location geofence check-in, reply/forward context preservation, and direct `.ics`/`.eml` file drop.

[Documentation](docs/README.md) is the entry point for current specifications and historical records.
Start with the [Whitepaper](docs/whitepaper.md), [System Architecture](docs/architecture.md), [Memory Architecture](docs/memory-architecture.md), and [Project Status](docs/status.md).

## Run

Use Docker Compose. Copy `.env.example` to `.env`.
Set a database password. Set the owner UUID. Set a random API token with at least 32 characters.

```sh
chmod 600 .env
docker compose build api
docker compose up -d --no-build
```

The default address is `http://127.0.0.1:12352`.
The login password is `PCAS_API_TOKEN`.
The default text channel uses the configured Codex account and `gpt-6.1-sol`.
API models, embeddings, and audio have different configuration.
See [Deployment](docs/deployment.md) and [Input Reference](docs/connectors.md).

## Check

Use the Go version in `go.mod` and the Node.js version range in `web/package.json`.

```sh
make check
PCAS_TEST_DATABASE_URL='postgres://user:password@localhost/test?sslmode=disable' make test-integration
cd web
npm ci
npm run lint
npm run type-check
npm run build
```

Use a disposable integration test database with pgvector.
Without its environment variable, PostgreSQL integration tests can skip.
Run Playwright and Chromium with `env -u DISPLAY`.
See [Frontend Tests](web/README.md) for the applicable commands and isolated backend setup.
[Project Status](docs/status.md) gives the limits of recorded model and live checks.

## License

Copyright (C) 2026 CoYume Pty Ltd (Australia).

PCAS uses the [GNU Affero General Public License v3.0](LICENSE).
The license gives source-distribution requirements for modified software offered over a network.
