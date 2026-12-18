# PCAS Web

Frontend implementation reference. Updated 2026-12-17 (React 19 + TypeScript + Vite 7 + React Router 7).

React and TypeScript provide the interface. The Go API stores business data in PostgreSQL.
Login uses an HttpOnly session cookie.
Product requirements are in the [Whitepaper](../docs/whitepaper.md).
Presentation rules are in the [Interface Principles](../docs/design/principles.md).

## Development

Use the Node version necessary by [package.json](package.json).
Start the Go API at `127.0.0.1:8090` for the default development proxy.
From `web/`, run:

```sh
npm ci
npm run dev
```

Vite proxies `/v1` to the API. In production, Go serves `dist`.
See [Deployment](../docs/deployment.md) for credentials and model settings.

## Implementation References

| Area | Reference |
|---|---|
| Canonical route normalizer | [Canonical routes](src/routes/canonical.ts) (normalizes legacy `/inputs?tab=*`, `/library?tab=graph\|training`, `/observe?tab=orders\|tidy`). |
| Home conversation, schedule and work pool | [HallPage](src/pages/HallPage.tsx), [Hall model](src/domain/hall.ts), [TeamActivity](src/components/TeamActivity.tsx), and [NowSheet / HandoverSummaryCard](src/components/NowPanel.tsx). |
| Workspace, inline properties and exports | [ThingPage](src/pages/ThingPage.tsx), [FactPopover](src/components/FactPopover.tsx), [ThingDocuments](src/pages/ThingDocuments.tsx), and [Workspace store](src/store/studio.ts). |
| Knowledge Library, profile summary, graph & ontology | [LibraryPage](src/pages/LibraryPage.tsx), [KnowledgeRepoView](src/components/KnowledgeRepoView.tsx), [GlobalKnowledgeGraph](src/components/GlobalKnowledgeGraph.tsx), and [OntologyCuratorModal](src/components/OntologyCuratorModal.tsx). |
| Observation panel & full call payloads | [ObservePage](src/pages/ObservePage.tsx), [ReplayPane](src/components/observe/replay/ReplayPane.tsx), and [CacheXRayPane](src/components/observe/cache/CacheXRayPane.tsx). |
| Settings, Team Playbooks, Model & Multi-Search Hub | [SettingsPage](src/pages/SettingsPage.tsx), [ModelsRoutingHub](src/components/settings/ModelsRoutingHub.tsx), [ModelProviderSheet](src/components/settings/ModelProviderSheet.tsx), [SearchProviderCard](src/components/settings/SearchProviderCard.tsx), and [RolePlaybookSheet](src/components/RolePlaybookSheet.tsx). |
| External Inputs & single-purpose drawers | [InputsPage](src/pages/InputsPage.tsx), [GmailDrawers](src/components/inputs/GmailDrawers.tsx), [CalendarDrawer](src/components/inputs/CalendarDrawer.tsx), [SensorsDrawer](src/components/inputs/SensorsDrawer.tsx), [ConnectorModal](src/components/inputs/ConnectorModal.tsx), and global [ImportCenterTab](src/components/inputs/ImportCenterTab.tsx). |
| Commands and persisted state | [Store code](src/store/). |
| Interface preview data | [Agent preview](src/domain/agent.ts). Server context and access checks apply to executed work. |
| Browser notifications | [Service worker](public/sw.js). It handles notifications without a page cache. |
| Application installation | [Manifest](public/manifest.webmanifest). |

Commands use `requestId` and the applicable revision checks.
Only a successful server response marks data as saved. After a conflict, load the current state.
Undo checks its recorded dependencies. A repeated request must not execute again.
See [Service Reference](../docs/memory-service.md) for server behavior.

The workspace time zone controls home grouping and timelines, including daylight-saving changes.
On first login, a new workspace uses the browser's IANA time zone when supplied.
A client without a time zone uses UTC. Browser login does not replace an existing workspace setting.

## Home and workspaces

Home places the conversation beside the schedule, work pool and active workspaces at widths of 960 pixels and above.
On narrower screens the conversation comes first. The schedule and work pool collapse independently.
A workspace lists saved documents under 工作区成果 / 归档. Download one as Markdown or all as a ZIP archive.
Open the call trace from the same section when a task has recorded calls.

Production Inputs shows Gmail, X, calendar and manual file or chat imports. Gmail includes mail approvals.
Development builds also show sensors, geofences and other connectors. Set `pcas_dev_mode` to `1` in local storage
and reload to show those controls in a production build.

## Memory and observation

The four privacy drawers show eligible models and scoped MCP keys. A model has one trust tier across all drawers.
The vault allows only local or intranet models. The three retention presets preserve existing group exceptions.
In the library, pinning prevents decay. 翻篇别再提 clears the memory's AI readers. Undo restores the previous list.

Replay groups extra retrieval stars after the first ten and keeps assistant notes on a separate arc.
The sixth chapter links model rounds and tool calls when the call has multiple rounds or uses tools outside the diary.
Select a round or tool star in an online replay to open that round in 组装.
Select a star to inspect its details. Open the overflow list for additional records.
Drag to pan, use the wheel to zoom, or select 适应画布 to reset the view.
Press Escape to close the inspector or exit full screen.
The map hides vault labels. The redacted export omits private and vault labels and the cache report.
The file can still contain the query. Keep it private.

The 组装 tab shows Cache X-ray above the searchable prompt layers.
For multi-round calls, the timeline shows what the model received and which tools it called.
Search includes saved messages, arguments and tool results. Truncation indicators identify incomplete text.
The replay breakpoint and older `?tab=cache` links focus this section.
If the report is unavailable, a short note leaves the prompt layers accessible.

Cache X-ray shows the reported hit rate, costs and token counts by round.
The two prompt tracks use one byte scale, including for older reports that restart offsets after the system segment.
Select the first difference to focus the character comparison.
The common prefix shows matching bytes. Provider usage confirms cache hits.

## Companion settings

Open `/settings?tab=team` to select a [skin and project presets](src/components/settings/TeamSettings.tsx).
The hall and project conversations share the hall name. Each project can use its own avatar and label.
Open a playbook to edit standing rules or change the routing tier. Background roles appear in a collapsed group.

Open `/settings?tab=self` to edit the [state card and assistant memories](src/components/settings/SelfMemorySettings.tsx).
Card history supports comparison and restoration. Both reset options require confirmation and preserve owner records.
The [review controls](src/components/settings/SelfReviewPanels.tsx) set the review hour, exploration budget and daily run limit.
[Home](src/components/SelfHomeStrip.tsx) shows at most one open question and one pending suggestion.
See the [service reference](../docs/memory-service.md#assistant-memory) for memory isolation and summary timing.

## Verification

From `web/`, run the checks that apply to the change:

```sh
npm run lint
npm run type-check
npm run build
```

For browser replay, use a temporary test database and test service:

```sh
env -u DISPLAY npx playwright install chromium
env -u DISPLAY \
  PCAS_TEST_BASE_URL=http://127.0.0.1:18090 \
  PCAS_TEST_API_TOKEN=test-only-secret-at-least-32-characters \
  npx playwright test
```

For acceptance with the actual backend, run from the repository root:

```sh
env -u DISPLAY bash web/tests/support/real-backend.sh
```

The [Backend Test Guide](tests/support/README.md) gives setup, fixtures, evidence limits, and cleanup behavior.
Fixture-model acceptance and real-model acceptance have different evidence.
Use the [Development Workflow](../docs/tasks/process.md#3-verification) for real-model checks.
