# PCAS

PCAS is a source-available, self-hosted personal AI support team built on one shared PostgreSQL + pgvector memory core.
The secretary, deputy, project workspaces, knowledge graph, observation panel, multimodal inputs, and Telegram companion share the same versioned memory and action system.

## Key Capabilities (Through Phase 6)

- **Daily Launchpad Home, Single Front-Door Secretary & Named Team Playbooks (`/`, `/settings?tab=team`)**: Home opens directly as a daily launchpad — greeting with situational pill, `最要紧` & `接下来准备做` focus strip with 1-click completion and step breakdown, up to 3 proactive suggestions, unified front-door secretary composer with built-in voice memo recording, unified `TeamActivity` strip, schedule timeline with inline calendar conflicts and unclear-date indicator (`NowSheet` drawer), and a single unified project list merging health and Shopkeeper badges. Six core named roles (`secretary`, `deputy`, `archivist`, `scout`, `butler`, `auditor`) plus dynamic project Shopkeepers (`shop:<id>`) and Area Managers (`area:<id>`) each expose a live Playbook (`《岗位说明书》`) showing embedded `internal/prompts` system instructions + SHA-256 hash, guardrails, 7-day cache metrics, editable name/badge/tier, and owner standing rules.
- **Situational Anchor ("Who · Where · What") & 3-Layer Prompt Cache Accounting**: Owner identity, geofence/pinned location, and active focus are injected into both Secretary and Deputy contexts in a deterministic 3-layer cache-friendly layout (`L1` global prefix, `L2` frozen role/shop snapshot, `L3` dynamic tail). OpenAI Chat/Responses, Anthropic (automatic `ephemeral` cache control), and Codex cache read/write tokens and savings (`cached_input_tokens`, `cache_write_tokens`, `cache_savings`) are tracked end-to-end.
- **Workspace Page & Six-Element Task Dossier (`/t/:id`)**: Unified inline property bar (`FactPopover`), top project handover conclusion/blockers/next action, concise header provenance (`OriginLine`), and on-demand Six-Element Case File drawer (`DossierSheet` covering `when`, `where`, `who`, `origin`, `journey`, `outcome` plus one-click undo of the latest reversible change), keeping telemetry and payload inspection cleanly linked to `/observe?view=orders`.
- **Library (`/library`)** lets you switch between the handover summary in [`NowPanel`](web/src/components/NowPanel.tsx) and the [Owner Persona Mirror](docs/memory-architecture.md#owner-persona-mirror) in [`PersonaPanel`](web/src/components/PersonaPanel.tsx) on the Memories tab (`记忆`). Inspect the evidence for each pattern or refresh the mirror. The Sources tab (`来源`) shows the original records. The Directory tab (`目录`) offers a Markdown repository, ZIP export, an interactive knowledge graph and reversible ontology changes. Training samples and JSONL export remain under `/settings?tab=data`.
- **Observation Panel (`/observe`)** shows daily activity, costs, system health and memory rules. Open the Trace Workbench (`/observe/trace`) to inspect calls, tool results and model inputs.
- **Settings and external inputs (`/settings`, `/inputs`)** let you manage Gmail, calendars, locations, signals, file imports and [read-only X sync](docs/connectors.md#10-read-only-x-twitter-connector). The team's `scout_check_x` tool can search visible posts, bookmarks and likes or give a panoramic overview of authors and topic trends.
- **Team research** starts with a cited dossier from the archivist. The Secretary can also request a specialist report.
- **Butler approval cards** show mail drafts and bill alerts. Review them in [Telegram](docs/connectors.md#butler-approval-cards) or in `/inputs?panel=butler`. [Butler](docs/memory-service.md#butler-actions) sends a reply only after you approve the current draft. You can create a task for a bill or mark it handled.
- **Unified Model Hub, Multi-Search Pool with Live `web_search` Tool Execution, Exact Budget Breakdown & 429 Hardening (`/settings?tab=models`)**: Single entry point for adding and managing all model providers with 22 curated LLM presets, 7 embedding presets, inline live connectivity testing (`POST /v1/models/pool/{id}/test`), and a multi-search provider pool supporting multiple simultaneous external search engines (Tavily, Parallel Search, Bocha, Brave, Serper, Exa, Jina, local SearXNG, custom) with top-2 parallel fan-out, URL dedup, automatic fallback, per-provider testing (`POST /v1/models/search/providers/{id}/test`), and native `web_search` tool calling wired into OpenAI/Gemini, Responses, and Anthropic secretary & deputy turns. All calls route through `modelcall.Gateway` with per-role/shop tiers, 24-hour Prompt Cache stickiness, exact `budgetBreakdown`, and 5-layer HTTP 429 protection (proactive Codex 5h/7d quota headroom guard pausing background jobs at 85%/92% to protect interactive chat, adaptive background pacing, per-provider exponential cooldown with `Retry-After`, queue-wide LLM deferral, and zero-usage 429 handling).
- **Telegram Super-Bot**: Native command menu (`/today`, `/inbox`, `/todo`, `/idea`, `/cal`, `/mem`, `/runs`, `/status`, `/new`), native Bot API 9.5 `sendMessageDraft` real-time SSE reply streaming (with automatic fallback) & live `typing` heartbeats, rich Telegram HTML replies (Markdown → HTML with syntax-highlighted code blocks, mobile-friendly tables, auto-expanding `<blockquote expandable>` memory citations, clickable web links, 2-column option packing, and up to 3 tag-balanced UTF-16 chunks), `reply_parameters` threading + Replies 2.0 partial `TextQuote` support, in-place task completion/deferral buttons, rich HTML reminder & deputy-result pushes, voice transcription, native Location geofence check-in, reply/forward context preservation, and direct `.ics`/`.eml` file drop.

[Documentation](docs/README.md) is the entry point for current specifications and historical records.
Start with the [Whitepaper](docs/whitepaper.md), [System Architecture](docs/architecture.md), [Memory Architecture](docs/memory-architecture.md), and [Project Status](docs/status.md).

## Run

Use Docker Compose. Copy `.env.example` to `.env`.
Set a database password. Set the owner UUID. Set a random API token with at least 32 characters.

```sh
chmod 600 .env
DOCKER_BUILDKIT=1 docker compose build api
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

`make check` checks formatting, vets and tests Go packages without requiring Python, and builds `bin/pcas` and `bin/pcas-ops`.
Use a disposable integration test database with pgvector.
Without its environment variable, PostgreSQL integration tests can skip.
Run Playwright and Chromium with `env -u DISPLAY`.
See [Frontend Tests](web/README.md) for the applicable commands and isolated backend setup.
[Project Status](docs/status.md) gives the limits of recorded model and live checks.

## License

Copyright (C) 2026 CoYume Pty Ltd (Australia).

PCAS uses the [AGPL-3.0 + NO CLAUDE License (AGPLNC-1.0)](LICENSE) (`LicenseRef-AGPLNC-1.0`).
It incorporates the [GNU Affero General Public License v3.0](LICENSE) copyleft and network source-distribution terms for all eligible users, while expressly excluding Anthropic, PBC, its affiliates, and its models/crawlers/pipelines from any license or rights to use, train on, or otherwise access the work. Because of this targeted exclusion, it is a source-available copyleft license rather than an OSI-approved open-source license.
