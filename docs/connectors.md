# PCAS Input Reference

Current implementation reference. Updated 2026-12-16.

PCAS reads [Gmail and Google Calendar](#6-sign-in-with-google-gmail-oauth-20--pkce-multi-account--multi-calendar) and [X](#10-read-only-x-twitter-connector) through separate connectors.
Other inputs include Telegram, IMAP, calendar feeds, Yufolo transcripts, IM archives, companion signals and geofences.
PCAS also accepts webhooks, HTTP polling, folders and conversation archives.

Each record keeps a source identity, version, text, statement time, role, parent message, and branch when supplied.
Duplicate source versions do not create duplicate memory.
Source storage and asynchronous interpretation have different progress states.
See [Project Status](status.md) for delivered functions and remaining targets.

## Input signal policy

The [signal policy](../internal/connectors/signal_policy.go) assigns each source to one of four tiers.
The [extraction service](../internal/interpretation/extraction/service.go) uses the tier and the connector to decide whether to extract statements from an individual record.

| Tier | Examples | Individual statement extraction |
|---|---|---|
| `direct_self` | Owner messages and verified posts by the owner on X | Eligible |
| `personal_contract` | Mail, calendar entries and direct messages from other people | Eligible except for the internal connectors `actions`, `corrections` and `memory-input` |
| `attention_and_media` | X references (`x_reference`), incidental group chat (`group_bystander`), browsing history and passive media | Skip |
| `sensor_telemetry` | GPS readings, geofence events and screen heartbeats | Skip |

PCAS stores passive sources and telemetry and indexes available text for full-text and vector search.
The extraction job records an empty result without a model call. Tokenization and embedding proceed independently.

## 1 Webhook Input

Create the connector in External Inputs (`/inputs`, embedded inside Settings, via **添加连接器**). The interface supplies its write-only Bearer token once.
A paused connector rejects writes. The token cannot read memory or manage the workspace.

```http
POST /v1/connectors/{id}/records
Authorization: Bearer CONNECTOR_TOKEN
Content-Type: application/json
```

```json
{
  "records": [{
    "id": "conversation-42/message-7",
    "version": "3",
    "title": "Project discussion",
    "text": "I decided to use the shared memory service.",
    "media_type": "text/plain",
    "expressed_at": "2026-09-29T09:00:00Z",
    "conversation_id": "conversation-42",
    "parent_id": "message-6",
    "role": "user",
    "branch": "active",
    "episode_key": "project-example",
    "episode_title": "Project discussion",
    "missing_attachments": []
  }],
  "gaps": []
}
```

The record must have an ID and nonempty text.
An omitted version uses a stable content hash. Content must not change under an explicit version.
An explicit `episode_key` can connect a shared episode across inputs.
Without that key, equal conversation names do not identify a shared episode.

The X connector sets `EpisodeTitle` to `Record.Title`.
If `EpisodeTitle` is blank, [connector ingestion](../internal/postgres/intakestore/connectors.go) uses `Record.Title`.
For each episode in a batch, PCAS uses the first nonblank title.
When new records supply no title, PCAS keeps the existing episode title.

The response reports references, imports, duplicates, blocked records, and gaps.
Blocked records do not prevent other accepted records from import.

## 2 HTTP Polling

The data source returns the record format above with pagination fields:

```json
{"records": [], "next_cursor": "page-2", "has_more": true, "gaps": []}
```

Later requests include `?cursor=...`.
A continued page must have a new nonempty cursor.
The service advances the cursor after successful data commit.
The final ETag is an input to subsequent conditional requests.
Failures keep the cursor and expose their state.

The source must use incremental cursors to prevent repeated retrieval of previous pages.

Private source credentials use a configured environment variable with the `PCAS_CONNECTOR_` prefix.
Credentials stay on the server. Redirects must not forward them to a different destination.
HTTP polling enforces SSRF IP/host blocking by default (`PCAS_ALLOW_LOCAL_POLL=true` opts into self-hosted local bridges while cloud metadata addresses remain unconditionally blocked).
General connectors also expose `DELETE /v1/connectors/{id}`, live pre-save testing via `POST /v1/connectors/test`, and per-connector synced item inspection via `GET /v1/connectors/{id}/items`.
See [Connector Runner](../internal/postgres/connector_runner.go) and [Connector Test](../internal/connectors/test_conn.go).

## 3 Folder Input

The native path is `PCAS_INBOX_DIR/{connector ID}`.
Compose uses `/var/lib/pcas/inbox/{connector ID}` in the persistent file volume.
Supported formats include TXT, Markdown, JSON, JSONL, and ZIP.
The service scans regular files in that folder. It does not follow symlinks or recurse into subfolders.

Content fingerprints identify new or changed files.
Removing an upstream file does not delete stored memory.
The connector does not move or delete the input file.

## 4 Conversation Archives

Supported inputs include ChatGPT conversation trees, Claude message archives, generic records, JSONL, TXT, and Markdown.
Preview shows accepted content and gaps before import.
Import batches support pause, resume, and the implemented organization options.
The current web path supports upload pieces for large archives.

```http
POST /v1/connectors/archive/preview
POST /v1/connectors/archive
POST /v1/connectors/archive/uploads
GET /v1/connectors/imports
POST /v1/connectors/imports/{id}/pause
POST /v1/connectors/imports/{id}/resume
```

[Archive Upload Routes](../internal/httpapi/archive_uploads.go) gives piece and completion operations.
[Archive Routes](../internal/httpapi/connectors.go) gives preview, import, and batch operations.

Speaker roles and active or historical branches stay distinct.
ZIP handling selects supported conversation content and does not extract archive paths into the filesystem.
Media that is not parsed stays a gap. Archive import does not include OCR or transcription of each embedded file.

Deleting a source can remove a saved source original of an archive that contains its text.
Other message sources stay stored with their own source identities.
Reimport checks deletion markers and must not reverse a user correction.

## 5 Implemented Limits

These values come from current code paths. Measure capacity and speed through the complete system.

| Input | Value | Overflow behavior | Code |
|---|---|---|---|
| Ordinary attachment | 20 MiB | Reject the oversized binary. | [File store](../internal/blob/files.go). |
| Archive upload | 512 MiB | Return an archive-size error. | [Archive reader](../internal/connectors/archive_stream.go). |
| Decoded archive content | 512 MiB | Return an archive-size error. | [Archive reader](../internal/connectors/archive_stream.go). |
| Kept archive messages | 200,000 | Keep newer entries and report `LeftOut`. | [Archive reader](../internal/connectors/archive_stream.go). |
| Upload piece | 8 MiB | Reject an oversized piece. | [Upload routes](../internal/httpapi/archive_uploads.go). |
| Connector record batch | 100 records | Reject an oversized batch. | [Connector write](../internal/postgres/intakestore/connectors.go). |
| One record's text | 1 MiB | Reject invalid content. | [Record validation](../internal/connectors/archive.go). |
| Parsed PDF | 100 pages | Keep the source and report a parsing failure. | [Attachment processing](../internal/postgres/intakestore/attachments.go). |

The former 20 MiB archive and 10,000-message values are obsolete.
Ordinary attachment limits still apply to ordinary attachment uploads.
Large-archive selection is bounded. `LeftOut` means incomplete import, not complete coverage.
This reference does not establish a measured capacity rationale for each limit.
For new or changed limits, record the reason, overflow path, and count in the applicable change.

## 6 Sign in with Google (Gmail OAuth 2.0 + PKCE, Multi-Account & Multi-Calendar)

PCAS supports direct Gmail read-only access via standard **OAuth 2.0 Authorization Code + PKCE (`S256`)** without app passwords or manual IMAP setup ([Gmail client](../internal/connectors/google_gmail_client.go), [sync service](../internal/connectors/googlesync/), [OAuth routes](../internal/httpapi/google_oauth.go)):

- **Routes**:
  - `GET /v1/connectors/google/status` — returns non-secret connection status, multi-account summaries (`accounts`), derived `redirectUri`, Gmail filter query, batch scale (`maxResults`, default `100`, up to `1000`), background auto-sync settings (`autoSync`, `syncIntervalMinutes`), attachment parsing toggle (`syncAttachments`), selected `calendarIds`, and sync metrics (`lastSyncFetched`, `lastSyncImported`, `lastSyncDuplicates`, `lastSyncFailed`, `nextSyncAt`).
  - `PUT /v1/connectors/google/config` — saves OAuth `clientId` / `clientSecret` and sync preferences into the persistent server-side volume (`google-oauth.json`, `0600` permissions; never returned to the browser). Environment variables `PCAS_GOOGLE_CLIENT_ID` and `PCAS_GOOGLE_CLIENT_SECRET` take precedence when set.
  - `POST /v1/connectors/google/auth-url` — generates a single-use CSRF `state` (bound to an `HttpOnly` `SameSite=Lax` cookie) and PKCE `S256` challenge, requesting `userinfo.email`, `gmail.readonly`, and optionally `calendar.readonly` (`addAccount: true` connects additional Google accounts without overwriting the primary account).
  - `GET /v1/connectors/google/callback` — validates CSRF `state` and its cookie binding, exchanges the authorization code + PKCE `code_verifier` for tokens, fetches the Gmail address, and redirects to `/inputs?tab=connectors&google=connected`.
  - `POST /v1/connectors/google/sync` — automatically refreshes expired access tokens (serialized with `refreshMu`), paginates `users/me/messages` via `nextPageToken` up to `maxResults` (`1000` max, 3-minute write deadline), pre-filters already-stored `external_id`s to skip redundant `format=full` fetches, ingests canonical sources with thread `source_contexts` (`gmail-thread:<threadId>`, `role="email"`, `branch=<accountEmail>`) and linked thread `episodes`, downloads supported attachments (PDF/image/audio/text/`.ics`, capped at 15 MiB each) into derived sources, runs noise-filtered `AnalyzeEmailForStudio`, and optionally syncs 60 days of events across selected Google Calendars.
  - `GET /v1/connectors/google/sync-progress` — returns live in-flight sync phase and counters while a Gmail sync is running.
  - `GET /v1/connectors/google/messages` — lists paginated, searchable, status/account-filterable synced Gmail sources with extracted memory counts, processing status, sender/attachment metadata, and gaps.
  - `GET /v1/connectors/google/calendars` — lists all visible Google Calendars for multi-calendar selection.
  - `DELETE /v1/connectors/google/connection` — revokes Google tokens via `application/x-www-form-urlencoded` POST body (`?email=...` disconnects one account and promotes remaining accounts cleanly; omitted disconnects all) without affecting previously imported memories.
- **Background Auto-Sync, On-Demand Read-Only Chat Check & Library Grouping**: `RunGoogleAutoSync` runs inside `pcas serve` to sync due connected accounts automatically when `autoSync` is enabled. During interactive Secretary turns, `scout_check_gmail` ([scout.go](../internal/workspace/teamtools/scout.go)) checks local synced emails first and can execute a bounded read-only live Gmail API fetch (`≤15s`, `≤20` messages) on demand (`sync_now=true` or zero local hits), auto-ingesting new messages into canonical `sources` so `archivist_read_evidence` can inspect full order/tracking bodies immediately without ever sending or modifying email. In `/library?tab=sources`, synced Gmail messages (`gmail`), imported emails (`email-import`), and connector streams (`connection:<id>`) are grouped cleanly by channel rather than flooding standalone document rows.

### Read-only Gmail history

In **同步设置**, select **历史补捞（含账单、续费与合作邮件）** for one account.
The [Gmail drawer](../web/src/components/inputs/GmailDrawers.tsx) opens a confirmation dialog (`ConfirmModal`) before you enable, start or restart backfill or raise the import limit.
The dialog shows the time range, import limit, attachment handling and estimated extraction cost.
The estimate uses $0.015–$0.02 per new message. Actual costs depend on the model and message length.

To enable backfill through the API, send `{"fullBackfill":true}` to `PUT /v1/connectors/google/config`.
To start a batch immediately, send `{"backfill":true}` to `POST /v1/connectors/google/sync`.
Omit `account` to select the primary mailbox.

| Account setting | [Gmail backfill rules](../internal/connectors/google_gmail.go) |
|---|---|
| `backfillWindowDays` | The default is 365 days (`newer_than:365d -in:spam -in:trash`). PCAS limits positive values to 30–3650 days. Only `-1` selects all years (`-in:spam -in:trash`). |
| `backfillMaxImports` | The default cap is 300 new messages per account. The maximum is 5000. To control extraction costs, the [sync service](../internal/httpapi/google_oauth.go) caps `maxResults` at the remaining allowance for each batch. |
| `backfillAttachments` | For messages older than 30 days, backfill keeps filenames and skips downloads by default. For these messages, PCAS requires both `backfillAttachments` and `syncAttachments` to download supported attachments. |

PCAS saves the account's `backfillPageToken` and counters together in `google-oauth.json`.
If a batch stops partway through a page, PCAS counts committed imports and keeps the previous cursor for retry.
If you re-enable backfill, change the effective window or set `resetBackfill: true`, PCAS clears the cursor and counters.
Existing sources remain available.
When a saved account lacks `backfillWindowDays`, PCAS discards the old all-time cursor but keeps the import count.

Before it resumes a history page, scheduled sync checks up to 100 recent messages to leave time for history.
If automatic sync is off, select **继续补捞**.
When `backfillCapReached` is true, scheduled sync pauses backfill and keeps `backfillPageToken`.
Incremental sync continues with the account query, which defaults to `newer_than:30d -in:spam -in:trash`.
If the cap is below 5000, raise it above the import count to resume from the saved cursor.

[Email classification](../internal/connectors/email_classify.go) gives billing, renewal, quota, security, reply, academic and partnership messages priority over bulk filters.
Incremental Gmail sync and history backfill use the same filters for promotions and automated social updates.
IMAP applies the same rules using mail headers without Gmail categories.
Both connectors shorten tracking URLs and combine GitHub Actions notifications for each workflow run in a batch.
Explicit `.eml` imports retain the source.
For stored bulk mail, [signal classification](../internal/connectors/signal_policy.go) skips individual extraction unless the message is sent, a reply or high value.
Full-text and vector indexing remain available. Transport headers stay outside the model input.
For mail older than 30 days at import, PCAS retains facts, relationships and future deadlines.
PCAS does not automatically create tasks, ideas or assignment projects from these messages.

Status reports imports, duplicates (including folded CI alerts), filtered noise and failures (including blocked imports).
When Gmail returns no further page, PCAS sets `backfillCompletedAt` after processing the final page.
Check `backfillFailed` for gaps even after completion.

### Separate Gmail sender for Butler

The [sender](../internal/connectors/google_sender.go) uses its own OAuth client configuration, PKCE state, and `google-sender-oauth.json` file (mode `0600`).
The file stays beside `google-oauth.json`. Read-only Gmail sync cannot supply the sender token.

1. Read `GET /v1/connectors/google-sender/status`. Register its `redirectUri` with the sender OAuth client.
2. Send `clientId` and `clientSecret` to `PUT /v1/connectors/google-sender/config` as JSON.
3. Call `POST /v1/connectors/google-sender/auth-url`. Open the returned `authUrl` in the same browser.
4. Grant only `userinfo.email` and `gmail.send`. The `GET .../callback` endpoint checks the single-use state and browser cookie.
5. Review each outgoing message before approval. Use `POST .../disconnect` to remove local sender tokens.

The sender uses the connected account. It sends a Gmail thread ID only for a matching source account.
New imports preserve RFC message IDs and references. Older imports can lack those headers.

## 7 Telegram Super-Bot (0-Token Commands, Rich HTML/Quotes, Inline Workbench & Multimodal Drop)

The private Telegram companion bot ([poller.go](../internal/telegram/poller.go), [commands.go](../internal/telegram/commands.go), [format.go](../internal/telegram/format.go), [api.go](../internal/telegram/api.go), [tghtml](../internal/telegram/tghtml/tghtml.go), and [notify/telegram.go](../internal/notify/telegram.go)) automatically registers a native Telegram slash command menu (`setMyCommands`) and sends live `typing` chat-action heartbeats while transcribing or reasoning:

- **Live progress and native SSE streaming (`sendMessageDraft`)**. During tool calls and Secretary answer generation, the bot streams live progress and incremental reply text into a single native Telegram Bot API 9.5 `sendMessageDraft` preview (automatically falling back to a temporary progress message if `sendMessageDraft` is unsupported, and clearing aborted drafts on cancellation). Once actions commit, permanent delivery replaces the preview cleanly, and the final reply bubble includes receipts, cards, buttons and a collapsed collaboration summary.
- **Concurrent input**. The [Telegram coordinator](../internal/telegram/async_coordinator.go) accepts updates while the secretary works. Commands, button taps, location updates, draft edits and calendar or email imports run independently. The bot acknowledges an option selection immediately and queues the answer in conversation order.
- **Message grouping**. The bot shows the typing indicator and waits 2.2 seconds after each message. Continuation punctuation adds 0.8 seconds. The waiting period ends after 5.5 seconds, but the bot waits for earlier media to finish preparation. A group holds up to six messages, 3,800 characters and four attachments. Overflow starts the next turn. Voice transcripts, photos, PDFs and text keep their message order. The bot replies to the last message.
- **Follow-ups**. Before the secretary starts writing, a follow-up that fits the group can cancel generation. The bot checks for a saved result before combining the original input with the follow-up. After writing starts, the first reply finishes and only the new input goes into the next turn. `/new` closes the previous group and starts a separate conversation.
- **Recovery**. The bot advances the Telegram offset when it accepts an update. Pending groups and jobs live in memory. A restart can lose accepted input that the secretary has not saved.
- **Rich Telegram HTML Replies, Collapsible Quotes & Multi-Chunk Delivery**: Secretary replies, deputy result notifications, and `/runs` previews render Markdown into Telegram-safe HTML (`<b>`, `<i>`, `<s>`, `<code>`, `<pre><code class="language-...">`, `<tg-spoiler>`, clickable `<a href="...">`, mobile-friendly tables, and auto-expanding `<blockquote expandable>`). Memory evidence citations (`sources`) render inside collapsible `<blockquote expandable>` cards with timestamps, web search links render as compact clickable citations, execution receipts and voice transcripts render in clean quote blocks, short clarifying options pack 2 per row, and long answers split across up to 3 tag-balanced UTF-16-safe chunks with automatic unescaped plain-text fallback if Telegram rejects markup.
- **Native Threading & Partial Quote Context (`reply_parameters` + `TextQuote`)**: Outbound replies thread directly onto the user's message via `reply_parameters` (`allow_sending_without_reply: true`); inbound swipe-replies prioritize Telegram Replies 2.0 highlighted partial quotes (`message.quote`) over the full replied message while preserving forwarded-message (`forward_origin`) provenance.
- **0-Token Instant Commands & In-Place Interactive Cards**: `/start`, `/help`, `/today`, `/inbox`, `/todo <title>`, `/idea <text>`, `/cal` (date-grouped with time ranges), `/mem <query>` (localized nature tags), `/runs` (Chinese status badges + expandable output previews), `/status` (itemized USD `$` budget breakdown & cache savings), and `/new`. Inline buttons (`✓ 完成`, `+1天`, `✓ 采纳建议`, dashboard tabs) edit cards in place (`editMessageText`, treating `message is not modified` as a clean no-op) without cluttering the chat or spending LLM tokens.
- **Notifications & Direct File Drop**: Reminder and deputy-result pushes render rich HTML quote cards with public-URL inline link buttons; native Telegram Location pins trigger 0-LLM geofence check-ins (`RecordSignal`); dropped `.ics` calendar files import into Conflict Radar and `.eml` files ingest into canonical memory + assignment Studio detection; consumed Undo/Option buttons are automatically cleared.

### Butler approval cards

Only the configured private chat can act on a card.
Select **修改草稿** and reply to the bot's prompt with the complete replacement body.
Start a reply with `修改要求：` to request a rewrite. The worker prepares a new version under the same budget.
While the rewrite waits, approval is disabled. Each edit invalidates earlier buttons.
Select **批准发送** on the current version to submit one reply. Connecting the sender alone sends nothing.
For an uncertain submission, check Gmail Sent before taking further action.

Bill cards offer **建待办跟进**, **已处理**, and **忽略**. Butler never opens checkout links, submits payment forms, or pays bills.
See [Butler actions](memory-service.md#butler-actions) for API fields and patrol limits.

## 8 Phase 5 Native Adapters, Companion Signals, and Routing

Migration `066_phase5_multimodal_and_routing.sql` expands `connector_configs` with native connector kinds (`email_imap`, `calendar_ics`, `yufolo`, `im`, `phone`), plus `calendar_events` and `proactive_suggestions`.

- **Email (`.eml` + TLS IMAP + Auto-Studio)**: [email.go](../internal/connectors/email.go), [net_guard.go](../internal/connectors/net_guard.go), and [studio_detect.go](../internal/connectors/studio_detect.go) enforce SSRF dial guards and IMAP control-character checks, support custom IMAP mailboxes (`mailbox`), emit assignment proactive suggestions from IMAP sync, filter out newsletter/receipt/billing/GitHub-notification false positives, and create Workspace Studios with materials and suggested start dates via `POST /v1/connectors/email/import`.
- **Calendar (ICS / `webcal://` + `RRULE` + Conflict Radar)**: [ics.go](../internal/connectors/ics.go) fetches feeds through the SSRF-guarded HTTP client using the owner's configured timezone, expands RFC 5545 `RRULE` recurrences (`DAILY`/`WEEKLY`/`MONTHLY`/`YEARLY`, `BYDAY`, `BYMONTHDAY`, `COUNT`, `UNTIL`, `EXDATE`, `RECURRENCE-ID`, bounded to 250 instances per series) alongside `VALARM` isolation and Windows TZID resolution via `POST /v1/connectors/calendar/import`, and surfaces schedule overlaps and deadline conflicts via `GET /v1/workspace/calendar` (capped at 366 days) and `GET /v1/workspace/schedule`.
- **Yufolo & IM Archives**: [yufolo_im.go](../internal/connectors/yufolo_im.go) imports Yufolo transcripts (JSON, SRT, VTT), Telegram `result.json` (preserving 64-bit integer IDs), and WhatsApp `_chat.txt` (preserving multi-line messages) into canonical versioned sources.
- **0-LLM Companion Signals & Geofences**: `POST /v1/signals` requires an owner session or a valid `Bearer` connector token (returning `401` on invalid tokens) for GPS, battery, activity, and voice-note signals. Haversine matching against configured geofences (`GET/POST /v1/places/geofences`, `DELETE /v1/places/geofences/{id}`, with browser GPS autofill and rename/edit support) generates deduplicated proactive arrival suggestions (`GET /v1/workspace/suggestions`) with zero LLM calls.
- **Multi-Model Pool, OpenRouter Full-Platform Hub, Managed ASR, Multi-Search Pool & Automatic Router**: [router.go](../internal/ai/router.go), [openrouter.go](../internal/ai/openrouter.go), [transcription.go](../internal/ai/transcription.go), [search_provider.go](../internal/ai/search_provider.go), [search_tool.go](../internal/ai/search_tool.go), `/v1/models/openrouter{,/catalog}`, `/v1/models/transcription{,/test}`, `/v1/models/pool{,/{id}/test}`, `/v1/models/routing{,/preview}`, and `/v1/models/search{,/providers,/providers/{id},/providers/{id}/test,/test}` manage a shared OpenRouter master key with live USD credit check and 3-modality live catalog (chat/vision/reasoning, embeddings including `:free`, and ASR), managed audio transcription (native OpenRouter JSON `input_audio` defaulting to `qwen/qwen-audio-3.1-asr-flash` with `ffmpeg` WAV fallback, plus OpenAI/Groq/SiliconFlow/local multipart), 22 curated LLM presets, 11 embedding presets (all priced in USD `$`), live provider connectivity probes, multiple simultaneous external web search providers wired via native `web_search` tool calling into all HTTP models, per-role/shop tiers, 24-hour cache stickiness, and daily budget-utilization auto-downgrade.
- **Unified Inputs & Drawers UI**: External inputs at `/inputs` ([InputsPage](../web/src/pages/InputsPage.tsx)) are organized into clean channel status cards with single-purpose drawers (`GmailSettingsSheet`, `GmailInboxSheet`, `CalendarDrawer`, `SensorsDrawer` with live active arrival suggestions & dismiss, and `ConnectorModal`), inline per-connector connectivity testing (`测试连通`), and a shared global file import drawer (`ImportCenterTab`) opened from Library, Inputs, and `⌘K`. Voice memos record directly inside the Secretary composer (`useVoiceMemo`) and post to `POST /v1/workspace/transcribe` → `voice.Transcriber` → `modelcall.Gateway.CallTranscription`. Legacy `/inputs?tab=*` query parameters redirect cleanly via [canonical.ts](../web/src/routes/canonical.ts); all OpenRouter, model, ASR, embedding, routing, and web search settings live solely at `/settings?tab=models` ([ModelsRoutingHub](../web/src/components/settings/ModelsRoutingHub.tsx)).

To retain itemized receipts, Gmail and email imports compare visible characters after excluding URLs and whitespace.
For plain text up to 800 characters, PCAS selects HTML if it has twice as many characters and at least 240 more.
Shorter stubs can also qualify under the [short message rule](../internal/connectors/email.go).

## 9 Derived Summaries and Activity

`POST /v1/memory/summary` returns an extractive summary with dependencies, coverage gaps, and cache state.
The cache depends on the principal, root version, budget, and members.
Corrections, deletion, access changes, or new members can invalidate it.
A summary is not an independent fact store.

`POST /v1/memory/activity` changes the applicable decay, reinforcement, and pin settings.
User adoption can strengthen activity. Retrieval and display do not count as adoption.
Reminder state, memory validity, and task status are different properties.

## 10 Read-only X (Twitter) connector

The [X connector](../internal/connectors/x_sync.go) reads posts, bookmarks, and likes.
Select the streams in External Inputs. PCAS never posts, replies, likes, or changes bookmarks on X.

| Connection | Account and access |
|---|---|
| OAuth 2.0 with PKCE | Register the callback URL from `status`. PCAS verifies the account through `/users/me` and saves each rotated refresh token before use. Granted scopes determine stream access. |
| Manual user token | PCAS checks the token through `/users/me`. The token must permit each selected stream. Replace expired tokens manually. |
| App Bearer token | Supply a public `@username`. PCAS can read that timeline only. The selected account does not establish the owner's identity. |

Background auto-sync is off by default (`autoSync: false`) to protect pay-per-use X API credits. The owner can start a manual sync, request an on-demand refresh through `scout_check_x(sync_now=true)`, or enable scheduled auto-sync with a configurable interval from `60` to `10,080` minutes (default `1,440` minutes / 24 hours).
The default limit is 100 timeline or reaction entries per stream and account. The configurable range is 1 to 1,000.
This limit bounds each sync. Progress reports listed records, imports, duplicates, failures, and deferrals.
Only stream entries count toward the limit, listed total, and cursor position.
Expanded originals count separately as imports or duplicates.
The API does not provide a count of all remaining entries.

PCAS resumes an incomplete incremental timeline before it advances the newest post ID.
Because X bookmark and like endpoints do not support `since_id`, incremental bookmark and like checks probe from the top without expansions (`max_results=1` for bookmarks once a head ID is recorded, `max_results=5` for likes) and stop immediately when the head ID is unchanged and already stored.
When new entries appear, page sizes escalate geometrically up to the remaining limit and three consecutive known entries end a scan.
Only newly discovered entries with referenced tweets or media attachments are hydrated through `GET /2/tweets`, and external author profiles are cached locally per owner (30-day TTL, up to 2,000 entries) and resolved through `GET /2/users` only when missing or expired.
After a limit or interruption, PCAS resumes the unfinished page or the next page.
After overlap or the last page, the next sync starts at the top.
HTTP 429 or zero remaining requests starts a cooldown for that account and endpoint.
PCAS uses the reset time from X or waits 15 minutes if that time is unavailable.

Only verified user accounts can supply owner statements from their own posts, replies, and quotes.
PCAS keeps expanded originals in separate `x_reference` records in the same conversation.
App timelines, reposts, bookmarks, and likes also use `x_reference`.
The [input signal policy](#input-signal-policy) treats these records as passive material.
Existing reference statements retain their attribution. These records cannot create personal tasks or ideas.

The [`scout_check_x` tool](../internal/workspace/teamtools/x_scout.go) searches local records or gives a panoramic view of a stream.
With an empty query, it selects `overview` unless the caller specifies `search`.
The [overview](../internal/workspace/teamtools/persona_tool.go) shows counts, leading authors, topic trends and representative sources visible to the agent.
See the [sampling limits](memory-service.md#4-current-processing-values) before interpreting the counts.

Disconnecting removes the connection and retains imported records.
Training exports exclude samples that depend on X sources or statements supported by X, including dependencies of runs.
See the [service reference](memory-service.md#2-http-interfaces) for the HTTP operations.
