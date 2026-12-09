# PCAS

PCAS is an open-source, self-hosted personal AI support team built on one shared PostgreSQL + pgvector memory core.
The secretary, deputy, project workspaces, knowledge graph, observation panel, multimodal inputs, and Telegram companion share the same versioned memory and action system.

## Key Capabilities (Through Phase 5.5)

- **Single Front-Door Concierge, Named Team Playbooks & Project Shopkeepers (`/`)**: One direct front-door secretary handles every request while letting you walk into any role or project shop workspace. Six core named roles (`secretary`, `deputy`, `archivist`, `scout`, `butler`, `auditor`) plus dynamic project Shopkeepers (`shop:<id>`) and Area Managers (`area:<id>`) each expose a live Playbook (`《岗位说明书》`) showing their embedded `internal/prompts` system instructions + SHA-256 hash, guardrails, 7-day cache-hit metrics, editable name/badge/tier, and owner standing rules.
- **Situational Anchor ("Who · Where · What") & 3-Layer Prompt Cache Accounting**: Owner identity, geofence/pinned location, and active focus are injected into both Secretary and Deputy contexts in a deterministic 3-layer cache-friendly layout (`L1` global prefix, `L2` frozen role/shop snapshot, `L3` dynamic tail). OpenAI Chat/Responses, Anthropic (automatic `ephemeral` cache control), and Codex cache read/write tokens and savings (`cached_input_tokens`, `cache_write_tokens`, `cache_savings`) are tracked end-to-end.
- **Delivery Order Tracker, Area/Shop Directory & Six-Element Task Dossier (`/`, `/t/:id`, `/observe?tab=orders`)**: Requests and deputy runs appear as trackable courier orders with 4-stage steppers, named-role hops, routing explanations, itemized Prompt Cache receipts, 1-click full payload inspection (`CallPayloadSheet`), a 0-LLM Area Manager & Shop directory, and a Six-Element Case File (`when`, `where`, `who`, `origin`, `journey`, `outcome`) on every task/project page.
- **Global Knowledge Graph & Memory Ontology Engine (`/library`)**: Three primary views — interactive wide-screen constellation graph (`hierarchy` / `claim` / `conversation` edges), virtual Markdown directory (`me/`, `projects/`, `people/`, `areas/`, `topics/`, `places/`) with Obsidian/GitHub `.zip` export, and structured memories/sources/training samples — plus 0-LLM ontology health audit, single-call production AI semantic audit, and 1-click reversible curation (`split_by_source`, cross-type `merge`, `reparent`, `retype`, `hide`).
- **Observation Panel (`/observe`)**: Runtime audit and policy control — Delivery Order Logistics Center (`?tab=orders`), daily activity with drill-down, full model call payload inspection (`068_model_call_payloads.sql`), usage & cost charts, folded call evidence, cross-day tidy review, background stage health with batch retry, and agent memory access/retention policy (`?tab=memory`).
- **Inputs Center (`/inputs`)**: Three clean tabs — Live Connections (Sign in with Google OAuth 2.0 + PKCE read-only Gmail & optional Calendar sync, IMAP TLS, ICS subscription, Webhook, HTTP polling, Folder), Unified File Import (auto-detecting ChatGPT/Claude/Telegram/WhatsApp/Yufolo/EML/ICS + quick paste auto-studio), and Calendar & Sensors (14-day conflict radar, 0-LLM GPS/phone signals, Haversine geofence arrival suggestions, voice memos).
- **Single-Gateway Multi-Model Router with Role Tiers & Cache Stickiness (`/settings?tab=models`)**: All calls pass through `modelcall.Gateway`, supporting subscriptions, API keys, local Ollama/free and cloud model pools (`fast`/`balanced`/`reasoning`/`local`), per-role and per-shop tier routing, 24-hour per-role Prompt Cache stickiness, and automatic daily budget-redline downgrade (legacy `/inputs?tab=models` redirects here).
- **Telegram Super-Bot**: Native command menu (`/today`, `/inbox`, `/todo`, `/idea`, `/cal`, `/mem`, `/runs`, `/status`, `/new`), live `typing` heartbeats, in-place task completion/deferral buttons, voice transcription, native Location geofence check-in, reply/forward context preservation, and direct `.ics`/`.eml` file drop.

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
