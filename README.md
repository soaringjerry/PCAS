# PCAS

PCAS is an open-source, self-hosted personal AI support team built on one shared PostgreSQL + pgvector memory core.
The secretary, deputy, project workspaces, knowledge graph, observation panel, multimodal inputs, and Telegram companion share the same versioned memory and action system.

## Key Capabilities (Through Phase 5)

- **Secretary, Deputy & Project Workspaces (`/`)**: Natural-language turns execute reversible workspace actions with undo receipts, project handovers, document versions, effort estimation, and start dates.
- **Global Knowledge Graph & Memory Ontology Engine (`/library`)**: Interactive wide-screen constellation graph (`hierarchy` / `claim` / `conversation` edges), virtual Markdown repository with Obsidian/GitHub `.zip` export, 0-LLM ontology health audit + single-call production AI semantic audit, and 1-click reversible curation (`split_by_source`, cross-type `merge`, `reparent`, `retype`, `hide`).
- **Observation Panel (`/observe`)**: Daily activity with drill-down, usage & cost charts, folded call evidence, cross-day tidy review, background stage health with batch retry, and agent memory access controls.
- **Multimodal Inputs & Multi-Model Auto-Router (`/inputs`)**: Sign in with Google (OAuth 2.0 + PKCE read-only Gmail & optional Google Calendar sync), native IMAP/`.eml` auto-studio preparation, `.ics` calendar + conflict radar, Yufolo/Telegram/WhatsApp archive import, 0-LLM GPS/phone signals & Haversine geofence arrival suggestions, and a budget-aware multi-model pool (Codex, Ollama/local, fast/balanced/reasoning/uncensored tiers).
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
