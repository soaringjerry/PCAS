# PCAS Deployment

Current operating instructions. Updated 2026-12-25.

The Compose deployment contains PostgreSQL, migration, API, and worker services.
The image includes the frontend, Go program, Codex CLI, PDF tools, OCR, and audio tools.
The [Dockerfile](../Dockerfile) gives installed versions.
The [Compose file](../compose.yml) gives services, volumes, and default values.

## 1 Initial Setup

1. Copy `.env.example` to `.env`.
2. Set a database password that differs from other credentials.
3. Set the owner UUID.
4. Set a random API token with at least 32 characters.
5. Set the file mode to `0600`.
6. Build the service image.
7. Start the services.
8. Examine readiness and logs.

```sh
cp .env.example .env
chmod 600 .env
DOCKER_BUILDKIT=1 docker compose build api
docker compose up -d --no-build
docker compose ps
curl -fsS http://127.0.0.1:12352/readyz
docker compose logs --tail=50 api worker migrate
```

Enable BuildKit (`DOCKER_BUILDKIT=1`) during builds so [Dockerfile](../Dockerfile) reuses npm, Go module, and Go build caches.
[.dockerignore](../.dockerignore) excludes frontend test suites from the image build context.

Edit `.env` before starting services. Do not commit private settings.
The default address is `http://127.0.0.1:12352`.
For a public deployment, set the bind address and exact HTTPS origin:

```dotenv
PCAS_BIND_ADDRESS=0.0.0.0
PCAS_PORT=12352
PCAS_PUBLIC_URL=https://YOUR_HOST
```

The domain proxy supplies HTTPS. The public URL must match the browser origin.
The owner signs in with `PCAS_API_TOKEN`.
The service uses an HttpOnly session cookie. It does not save the token in browser storage.

Business routes must use authentication, with the applicable connector-token exception.
Health routes and the login page are public.
External AI tokens use `PCAS_AGENT_TOKENS_FILE` and explicit record grants in a native deployment.

## 2 Codex Channel

1. Sign in to PCAS.
2. Open the Codex account settings.
3. Start device login.
4. Enter the displayed code on the supplied verification page.
5. Examine the account status.
6. Select the subscription agent when necessary.

The configured default text model is `gpt-6.1-sol`.
PCAS keeps its Codex account in `PCAS_CODEX_HOME`. Do not share this directory with developer accounts.
Compose uses `/var/lib/pcas/codex` in the persistent file volume.
The model thread is temporary and read-only. Shell and local file tools stay disabled.

Explicit search-capable turns can use web search. Background generation uses the applicable generation path.
The Codex adapter reuses loaded subscription credentials unless the credential file changes (`ReloadSubscriptionOnChange`).
A proactive Codex quota headroom guard ([ratelimit.go](../internal/ai/ratelimit.go)) pauses background worker LLM jobs when 5-hour utilization reaches 85% or 7-day utilization reaches 92%, preserving remaining subscription headroom for interactive secretary and deputy turns.
See [Codex Adapter](../internal/ai/codex.go).
Subscription login does not configure vector or audio APIs.

## 3 API Models, Embeddings, and Web Search

Manage all subscription, pay-per-use API, local Ollama/free, and multimodal (chat, vision, transcription, decision, embedding) providers from `/settings?tab=models` (legacy `/inputs?tab=models` redirects there automatically); external web search providers live under `/inputs`.
Configure Tier-3 provider accounts & subscriptions under `/settings?tab=models` (`+ 添加供应商` / `POST /v1/models/accounts`), add models of any modality (`chat`, `embedding`, `transcription`, `decision`) from live discovered model lists or manual IDs (`+ 添加模型` / `ModelProviderSheet`), assign them in Tier 1 (with protected embedding switch confirmation in `EmbeddingGuardSheet`), and verify connectivity with inline `测试连通` (`POST /v1/models/pool/{id}/test`).
If the protocol uses a `/v1` path, include that path in the text URL.
Select the default text provider separately from the embedding provider (7 built-in embedding presets are available under the embedding fold).
Configured prices are inputs to budget estimates and daily budget protection; they are not provider quotations.
The workspace UI breaks daily spending down into pay-per-use API spend (`apiSettled`), subscription channel estimates (`subscriptionEst`), active reservations (`held`), and prompt-cache savings (`cacheSavings`).

Compose stores settings in `/var/lib/pcas/model-api.json` with mode `0600`, covering `text`, `embedding`, `pool`, `routing`, `search`, and `search_providers` (ordered multi-search provider pool).
Native deployments use `PCAS_MODEL_SETTINGS_FILE`.
The API and worker read updated settings without a service restart.
A blank key keeps the previous key only when the provider address is unchanged.

Multiple external web search providers can be configured and enabled simultaneously under `/inputs` (`GET/PUT /v1/models/search`, `POST /v1/models/search/providers`, `DELETE /v1/models/search/providers/{id}`, `POST /v1/models/search/providers/{id}/test`, `POST /v1/models/search/test`, implemented in [search_provider.go](../internal/ai/search_provider.go) and [search_tool.go](../internal/ai/search_tool.go)): Tavily, Parallel Search (`POST https://api.parallel.ai/v1/search`), Bocha, Brave Search, Serper, Exa (with `contents.highlights`/`text` extraction), Jina Search, local SearXNG, and custom endpoints.
When multiple search providers are enabled, PCAS fans out across the top two in parallel (deduplicating by URL) and falls back sequentially across remaining providers, exposing the search pool as a native `web_search` tool to OpenAI/Gemini, Responses, and Anthropic secretary and deputy turns.
Cloud search endpoints pass through SSRF protections; local SearXNG targets loopback/private hosts explicitly.

File-based provider definitions use `PCAS_MODELS_PATH` in Compose.
See [Model Configuration Example](../config/models.example.json).
The implementation supports OpenAI-compatible Chat Completions, Responses, and Anthropic Messages.
Local HTTP providers can use a supported protocol.
For file or environment changes, recreate the API and worker services.

```sh
docker compose up -d --force-recreate api worker
```

Embeddings have their own key and provider.
The default embedding model is `text-embedding-3-small`; see the configuration example for the current dimension.
Use the rebuild control to queue missing vectors after a provider change.
Queries compare compatible provider, model, and dimension values.
Text retrieval stays available when vectors are missing.

The optional local service uses the `local-embeddings` profile:

```sh
docker compose --profile local-embeddings up -d embeddings
```

Then select that service in the private embedding configuration.

**OpenRouter Full-Platform Hub & Managed Audio Transcription (ASR)**:
- Under `/settings?tab=models`, the **OpenRouter 全量接入中心** (`GET/PUT/DELETE /v1/models/openrouter`, `GET /v1/models/openrouter/catalog`, [openrouter.go](../internal/ai/openrouter.go)) stores a single shared OpenRouter API key (`sk-or-v1-...`, persisted in `model-api.json` with mode `0600`, never returned to clients) that is inherited dynamically at runtime by OpenRouter chat, embedding, and ASR entries whenever their per-entry `api_key` is left blank (and automatically cleaned of stale copies whenever the master key is rotated). It attaches attribution headers (`HTTP-Referer`, `X-Title`, `X-OpenRouter-Title`), checks live USD credit/limit telemetry (`/api/v1/key`), browses OpenRouter's live 3-modality catalog (475+ chat/vision/reasoning models, 42+ embedding models including `:free` $0 models, and 36+ speech-to-text models), passes through `cache_control` prefix breakpoints for `anthropic/*` and `google/gemini*` with `cache_write_tokens` accounting, adopts OpenRouter's exact settled USD `usage.cost`, and supports both native OpenRouter `:online` / `plugins: [{id: "web"}]` search and PCAS's external `web_search` tool loop.
- Managed speech-to-text (**语音识别（ASR）**, `GET/PUT/DELETE /v1/models/transcription`, `POST /v1/models/transcription/test`, [transcription.go](../internal/ai/transcription.go)) takes precedence over static `config/models.json` without restarting containers, serving the Web secretary mic button (`POST /v1/workspace/transcribe`), Telegram voice messages, and audio attachments via `voice.Transcriber` → `modelcall.Gateway.CallTranscription`. When targeting OpenRouter (default preset `qwen/qwen-audio-3.1-asr-flash`), PCAS uses OpenRouter's native JSON `POST /audio/transcriptions` (`input_audio` base64 + magic-byte/extension format sniffing, with automatic `ffmpeg` 16 kHz mono WAV fallback on format-rejection 400/415/422); OpenAI/Groq/SiliconFlow/local Whisper endpoints use standard `multipart/form-data`. The live connectivity probe treats Alibaba Qwen-Audio's silence response (`HTTP 400: ASR_RESPONSE_HAVE_NO_WORDS`) as healthy and surfaces explicit Chinese guidance when an OpenRouter workspace ZDR/Guardrail excludes a non-ZDR endpoint (HTTP 404, noting ZDR-compliant alternatives such as `qwen/qwen3-asr-1.7b`).
- **Unified USD Pricing (`$`)**: All model token prices (`input_usd_per_million`, `output_usd_per_million`), audio prices (`audio_usd_per_minute`), daily budgets, Observe charts/waybills, Telegram `/status` summaries, and `pcas-eval` reports use USD (`$`). Legacy `*_cny_*` JSON fields and `PCAS_EVAL_*_CNY_PER_MILLION` env vars remain accepted on read for backward compatibility.

## 4 ChatGPT Direct Channel

The direct channel is optional. Compose disables it unless `PCAS_CHATGPT_DIRECT_ENABLED=true`.
Codex stays the recorded default until the direct account meets the verification conditions.
The direct channel keeps its own credentials in `PCAS_CHATGPT_DIR`.
It does not reuse Codex authentication files.

For local login, use the direct-account control in settings.
The default callback is `http://127.0.0.1:1455/auth/callback`.
For remote login, the browser callback points to the user's computer.
The implemented settings flow accepts that complete callback address and finishes the pending login on the server.
See [Callback Handler](../internal/ai/siwc/manager.go) and [HTTP Routes](../internal/httpapi/chatgpt_direct.go).

The previous statement that callback paste is unimplemented no longer applies.

If the model list does not contain a usable model, enter its name manually.
The model must be available to the selected account and provider.
Manual selection does not prove account capability.

A local helper and secure credential import stay alternatives:

```sh
go build -o bin/pcas ./cmd/pcas
./bin/pcas chatgpt-login --dir data/chatgpt --port 1455
./bin/pcas chatgpt-import --dir /YOUR/PRIVATE/chatgpt /YOUR/PRIVATE/transfer.json
```

Transfer credentials through a protected channel. Keep private file permissions.
Do not expose access tokens or refresh tokens in browser responses, chat, or logs.
If the server uses a transferred session, do not revoke that session on the helper machine.

Complete lifecycle verification includes generation, refresh, generation after refresh, and remote revocation:

```sh
./bin/pcas chatgpt-verify --dir data/chatgpt
# Compose alternative:
docker compose exec -T api pcas chatgpt-verify --dir /var/lib/pcas/chatgpt
```

**This command revokes the account session. Reconnect after successful verification.**
If refresh is not yet permitted, use the next time reported by the command.
The existing record includes login and generation, but not complete real-account lifecycle verification.
The [Historical Account Record](history/chatgpt-plan-auth.md) keeps earlier decisions and test details.

## 5 Notifications, Sign in with Google (Gmail), Telegram Super-Bot & Attachments

Configure reminders and channels in settings (`/settings`) and multimodal inputs in `/inputs`:

- **Web Push**: Configure HTTPS (`PCAS_PUBLIC_URL`) and grant browser notification permission.
- **Telegram Super-Bot**: Pair your BotFather token in settings (`/settings`); PCAS automatically registers the native Telegram command menu (`/today`, `/inbox`, `/todo`, `/idea`, `/cal`, `/mem`, `/runs`, `/status`, `/new`, `/help`), supports live `typing` heartbeats, in-place task completion buttons, voice transcription (when an audio provider is configured), native Location geofence check-in, reply/forward context, and `.ics`/`.eml` file drop. Notification credentials are stored at `notify.json` (`0600`); `PCAS_NOTIFY_SETTINGS_FILE` selects a custom private path.
- **Sign in with Google (Gmail & Optional Google Calendar)**: Set `PCAS_GOOGLE_CLIENT_ID` and `PCAS_GOOGLE_CLIENT_SECRET` in `.env` (or enter them directly in `/inputs` inside the **Gmail 同步设置** drawer). Supports multi-account OAuth 2.0 + PKCE, paginated incremental sync, attachment ingestion, multi-calendar selection, and background auto-sync (`RunGoogleAutoSync`). Credentials and OAuth refresh tokens are stored atomically at `0600` in `/var/lib/pcas/google-oauth.json` (`PCAS_GOOGLE_OAUTH_FILE`) inside the persistent volume and are never exposed to the browser. Configure `PCAS_PUBLIC_URL` when running behind a reverse proxy (callback URIs do not trust spoofable `X-Forwarded-*` headers) and add `<PCAS_PUBLIC_URL>/v1/connectors/google/callback` as an Authorized Redirect URI in Google Cloud Console.
- **Three-Tier Model Hub & Auto-Router**: Manage subscriptions and provider accounts, multimodal models (chat, vision, transcription, decision, and guarded embedding switching), live provider connectivity probes, role/shop tiers, 24-hour Prompt Cache stickiness, and daily budget-utilization auto-downgrade rules in one place at `/settings?tab=models` (persisted in `model-api.json`; legacy `/inputs?tab=models` redirects there automatically), while the 9 external web search providers are managed under `/inputs`.

A server send result is not evidence of phone display.

Ordinary attachments and archives have different size limits.
See the [Input Reference](connectors.md#5-implemented-limits).
Parsing keeps the source original and exposes missing or failed representations.
A JSON export does not include binary attachments or model credentials.

## 6 Upgrade and Backup

Before an authorized release, check the target revision and backup location.

1. Create a database backup.
2. Make sure that the command succeeded and the backup file is nonempty.
3. Keep the necessary file-volume and private-configuration backups.
4. Build the approved revision.
5. Start services after migration succeeds.
6. Examine readiness and logs.
7. Complete the live checks.

```sh
set -eu
pcas_backup_path=$(mktemp ./pcas-backup.XXXXXX.dump)
docker compose exec -T db pg_dump -U pcas -d pcas -Fc > "$pcas_backup_path"
test -s "$pcas_backup_path"
docker compose exec -T db pg_restore --list < "$pcas_backup_path" > /dev/null
docker compose build api
docker compose up -d
curl -fsS http://127.0.0.1:12352/readyz
docker compose logs --tail=50 api worker migrate
```

The command uses a unique backup filename. If a backup or validation fails, stop the upgrade.
Keep backups in a protected location.
Keep both database and file volumes, private model settings, notification settings, account files, and `.env`.
Do not edit migrations that have been deployed.
Do not run `docker compose down -v` during an upgrade.

The repository includes a Go operations CLI (`cmd/pcas-ops`) with no Python dependency.
Use it on a host that keeps pinned releases under `../PCAS-deploy/releases` relative to the repository checkout.

```sh
make build-ops
./bin/pcas-ops prepare <main revision>     # export source, write compose files, build image with BuildKit cache mounts
./bin/pcas-ops deploy <main revision>      # stop, concurrent zstd DB + file backup, migrate, start, check readiness
./bin/pcas-ops live-check <main revision>  # four check-only turns with one deputy run, then cleanup
./bin/pcas-ops free-port                   # print an available loopback TCP port for local test scripts
```

| Flag | Environment variable | Default | Purpose |
|---|---|---|---|
| `--docker-host` | `PCAS_DOCKER_HOST` | `unix:///var/run/docker.sock` | Docker daemon endpoint. |
| `--repo` | `PCAS_REPO_DIR` | Auto-detected from `go.mod` and `compose.yml` | Local PCAS Git checkout. |
| `--releases` | `PCAS_RELEASES_DIR` | `../PCAS-deploy/releases` | Pinned release directories. |
| `--backups` | `PCAS_BACKUP_DIR` | `../pcas-backups` | Validated pre-upgrade backups. |
| `--env-file` | `PCAS_ENV_FILE` | `<repo>/.env` | Live deployment environment file. |
| `--base-url` | `PCAS_LIVE_BASE_URL` | `http://127.0.0.1:12352` | Live API address for readiness and smoke checks. |
| `--provider` (`live-check`) | — | Auto-detected | Optional expected secretary provider ID to assert; defaults to the active default secretary route from `/v1/models/routing/preview`. |
| `--skip-remote-check` (`prepare`) | — | `false` | Skip checking that `origin` `refs/heads/main` matches `<sha>`. |
| `--dump-compress` (`deploy`) | `PCAS_DUMP_COMPRESS` | `zstd:1` | Compression specification passed to `pg_dump -Fc --compress`. |
| `--include-codex-logs` (`deploy`) | — | `false` | Include transient Codex logs and caches in the file-volume archive. |
| `--stop-timeout` (`deploy`) | — | `45` | Graceful `docker stop` timeout in seconds. |

Unless `--skip-remote-check` is set, `prepare` verifies that `origin` `main` matches the revision.
It then extracts the source archive and builds the pinned image with `DOCKER_BUILDKIT=1`.
`deploy` stops the API and worker containers, then runs `pg_dump -Fc --compress=zstd:1` concurrently with a fast-gzip file-volume archive.
It validates the dump TOC and compares record counts before and after migration.
By default, the file-volume archive skips transient Codex paths (`codex/logs_*.sqlite*`, `codex/tmp`, `codex/shell_snapshots`, `codex/models_cache.json`) and keeps `codex/auth.json`, `blobs/`, and all configuration files.

After starting the new release, `deploy` polls `/readyz` every 250 ms.
If any step after container stop fails, `deploy` starts the previous pinned release again.
Both `prepare` and `deploy` print a JSON report with per-step `timingMs` values.
`live-check` resolves the active default secretary channel from `/v1/models/routing/preview` (or `--provider` when set), runs one smoke group on that channel, and cleans that group only.
Its last turn delegates the check task to the deputy, polls every 1 s, and reads the call record before cleanup.
It fails if a call is unfinished, a receipt failed, a Codex call falls back on unsupported capabilities, or a record count differs after cleanup.

For token rotation, change `PCAS_API_TOKEN` and recreate the API service.
Monitor host disk usage across releases: each `pcas-ops deploy` saves a validated backup under `../pcas-backups/` and a pinned Docker release image.
Keep the latest local backups on-host and archive older backups off-host (for example, checksum-verified `rclone copy` + `rclone check` to Google Drive before removing the local copy) so the root filesystem stays healthy.

## 7 Live Checks

Test the secretary through the real default Codex channel after deployment.
Use an answer, an arrangement, and a change when those actions apply to the release.
Examine the executed objects, receipts, and errors.
Record claim counts before and after cleanup. Attribute test records by request or source ID.

Do not select production cleanup records by creation time.

The owner Bearer token can use a new `smokeId` for a check-only conversation.
Use distinct request IDs in that group. Ordinary browser sessions and agent tokens cannot use this marker.
The check executes supported item actions without creating normal memory sources.

Attachments are not supported. Memory date closure is skipped in check mode.
A skipped action does not prove normal-mode behavior.

Clean the group with `DELETE /v1/desk/smoke/{smokeId}`.
Examine the response. A group changed by outside work can return `409` without cleanup.
Existing production memory is outside the group's cleanup scope.
Examine usage records and related sources as well as counts.

External notifications that were delivered cannot be undone by local cleanup.
The [Phase 3.6 Record](evaluations/2026-10-08-phase3_6-rollout.md) gives the known check-mode reply discrepancy.
