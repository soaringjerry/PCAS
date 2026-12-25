import type { CalendarConflict } from './schedule'

export type { CalendarConflict }

export interface ConnectionItem {
  id: string
  name: string
  kind: string
  url?: string
  token_env?: string
  enabled: boolean
  version: number
  interval_seconds: number
  status: string
  imported: number
  error?: string
  gaps: string[]
  folder?: string
  last_sync?: string
  config?: Record<string, unknown>
}

export interface ConnectorTestResult {
  ok: boolean
  kind: string
  latencyMs: number
  message: string
  count?: number
  samples?: string[]
  error?: string
}

export interface SignalRecord {
  id: string
  kind: string
  occurredAt: string
  endedAt?: string
  placeId?: string
  placeName?: string
  payload: Record<string, unknown>
}

export interface SignalTimeline {
  counts: Record<string, number>
  total: number
  items: SignalRecord[]
}

export interface GeofenceEntry {
  entityId: string
  name: string
  lat: number
  lng: number
  radiusM: number
  address?: string
}

export interface ProactiveSuggestion {
  id: string
  kind: string
  title: string
  reason: string
  placeName?: string
  projectId?: string
  taskId?: string
  status: string
  createdAt: string
}

export interface CalendarEventView {
  id: string
  connectorId?: string
  uid: string
  title: string
  location?: string
  description?: string
  startsAt: string
  endsAt: string
  allDay: boolean
  status: string
}

export interface CalendarView {
  from: string
  to: string
  events: CalendarEventView[]
  conflicts: CalendarConflict[]
}

export type ModelModality = 'chat' | 'embedding' | 'transcription' | 'decision'

export interface AccountView {
  id: string
  name: string
  kind: 'codex' | 'siwc' | 'openrouter' | 'openai_compat' | 'anthropic' | 'gemini' | 'local' | string
  default_protocol: string
  base_url?: string
  local: boolean
  default_trust_tier: 'local' | 'trusted_cloud' | 'restricted' | string
  app_name?: string
  site_url?: string
  enabled: boolean
  available: boolean
  key_configured: boolean
  built_in: boolean
  managed: boolean
  models_count: number
  supports_discovery: boolean
}

export interface AccountsStatus {
  editable: boolean
  accounts: AccountView[]
}

export interface DiscoveredModel {
  id: string
  name: string
  description?: string
  modality: ModelModality | string
  protocol?: string
  tier?: string
  vision?: boolean
  reasoning?: boolean
  search?: boolean
  free?: boolean
  context_length?: number
  dimensions?: number
  input_usd_per_million?: number
  output_usd_per_million?: number
  audio_usd_per_minute?: number
  recommended?: boolean
}

export interface AccountModelsResult {
  account_id: string
  source: 'live' | 'catalog' | 'curated' | string
  warning?: string
  models: DiscoveredModel[]
}

export interface ActiveSlots {
  vision_provider?: string
  embedding_provider?: string
  transcription_provider?: string
  decision_provider?: string
}

export interface PoolProviderView {
  id: string
  account_id?: string
  account_name?: string
  modality?: ModelModality | string
  name: string
  protocol: string
  base_url?: string
  model: string
  tier: string
  local: boolean
  default_trust_tier?: string
  uncensored: boolean
  vision: boolean
  search: boolean
  input_usd_per_million: number
  output_usd_per_million: number
  input_cny_per_million?: number
  output_cny_per_million?: number
  audio_usd_per_minute?: number
  language?: string
  dimensions?: number
  embedding_query_prefix?: string
  cost_mode: string
  enabled: boolean
  available: boolean
  key_configured: boolean
  managed: boolean
  built_in?: boolean
}

export function providerInputPrice(p: { input_usd_per_million?: number; input_cny_per_million?: number }): number {
  return p.input_usd_per_million ?? p.input_cny_per_million ?? 0
}

export function providerOutputPrice(p: { output_usd_per_million?: number; output_cny_per_million?: number }): number {
  return p.output_usd_per_million ?? p.output_cny_per_million ?? 0
}

export interface DecisionStatus {
  automatic: boolean
  editable: boolean
  enabled: boolean
  available: boolean
  base_url: string
  model: string
  input_usd_per_million: number
  key_configured: boolean
  openrouter_key_available: boolean
  using_shared_key: boolean
}

type DecisionChoice = 'drop' | 'keep' | 'open'
export type DecisionTestResult = { latency_ms: number; model: string } & (
  | { ok: true; choice: DecisionChoice; probabilities: Record<DecisionChoice, number> }
  | { ok: false; error: string }
)

export interface TranscriptionConfigStatus {
  editable: boolean
  configured: boolean
  available: boolean
  managed: boolean
  provider: string
  name: string
  base_url: string
  model: string
  language?: string
  audio_usd_per_minute: number
  cost_mode: string
  local: boolean
  enabled: boolean
  key_configured: boolean
  openrouter_key_available: boolean
}

export interface TranscriptionTestResult {
  ok: boolean
  provider: string
  model: string
  protocol: string
  latency_ms: number
  text_preview?: string
  error?: string
}

export interface OpenRouterStatus {
  editable: boolean
  configured: boolean
  base_url: string
  site_url: string
  app_name: string
  key_checked?: boolean
  key_valid?: boolean
  key_label?: string
  is_free_tier?: boolean
  limit_usd?: number | null
  limit_remaining_usd?: number | null
  usage_usd?: number
  usage_daily_usd?: number
  key_error?: string
  chat_models_count: number
  embedding_using_openrouter: boolean
  embedding_model?: string
  decision_using_openrouter: boolean
  decision_model?: string
  transcription_using_openrouter: boolean
  transcription_model?: string
}

export interface OpenRouterCatalogItem {
  id: string
  name: string
  description?: string
  kind: 'chat' | 'embedding' | 'transcription' | string
  context_length?: number
  input_usd_per_million: number
  output_usd_per_million: number
  audio_usd_per_minute?: number
  free: boolean
  vision?: boolean
  audio_input?: boolean
  reasoning?: boolean
  search?: boolean
  tier?: string
  providers?: string[]
  recommended?: boolean
}

export interface OpenRouterCatalogResult {
  kind: string
  total: number
  cached: boolean
  updated_at: string
  items: OpenRouterCatalogItem[]
}

export interface RoutingPolicy {
  auto_enabled: boolean
  budget_downgrade_pct: number
  prefer_local_background: boolean
  allow_codex_credits?: boolean
  secretary_provider?: string
  deputy_provider?: string
  background_provider?: string
  private_provider?: string
  vision_provider?: string
  embedding_provider?: string
  transcription_provider?: string
  decision_provider?: string
}

export interface SelectionDecision {
  role: string
  provider_id: string
  provider_name: string
  model: string
  tier: string
  local: boolean
  reason: string
  fallback_used: boolean
  candidates_count: number
}

export interface PoolStatus {
  editable: boolean
  providers: PoolProviderView[]
  catalog?: PoolProviderView[]
  accounts?: AccountView[]
  routing: RoutingPolicy
  active_slots?: ActiveSlots
  previews: SelectionDecision[]
}

export interface ProviderTestResult {
  ok: boolean
  provider_id: string
  provider_name: string
  model: string
  protocol: string
  latency_ms: number
  reply_preview?: string
  error?: string
}

export interface GmailBackfillOptions {
  backfillWindowDays: number
  backfillMaxImports: number
  backfillAttachments: boolean
}

interface GmailBackfillProgress extends Partial<GmailBackfillOptions> {
  backfillCapReached?: boolean
  fullBackfill?: boolean
  backfillPageToken?: string
  backfillCompletedAt?: string
  backfillListed?: number
  backfillImported?: number
  backfillDuplicates?: number
  backfillFilteredNoise?: number
  backfillFailed?: number
}

export interface GoogleAccountSummary extends GmailBackfillProgress {
  email: string
  connected: boolean
  primary: boolean
  scopes?: string[]
  lastSyncAt?: string
  nextSyncAt?: string
  lastSyncFetched: number
  lastSyncImported: number
  lastSyncDuplicates: number
  lastSyncFailed: number
  lastSyncDurationMs: number
  lastError?: string
}

export interface GoogleStatusView extends GmailBackfillProgress {
  configured: boolean
  envConfigured: boolean
  clientId?: string
  secretConfigured: boolean
  connected: boolean
  email?: string
  scopes?: string[]
  gmailQuery: string
  maxResults?: number
  autoSync?: boolean
  syncIntervalMinutes?: number
  syncAttachments?: boolean
  syncCalendar: boolean
  calendarIds?: string[]
  autoCreateStudio: boolean
  lastSyncAt?: string
  nextSyncAt?: string
  lastSyncFetched?: number
  lastSyncImported: number
  lastSyncDuplicates?: number
  lastSyncFailed?: number
  lastSyncDurationMs?: number
  lastError?: string
  redirectUri: string
  accounts?: GoogleAccountSummary[]
}

export interface GoogleCalendarInfo {
  id: string
  summary: string
  description?: string
  primary: boolean
  backgroundColor?: string
  accessRole?: string
  timeZone?: string
  selected: boolean
}

export interface GmailSyncProgress {
  running: boolean
  accountEmail?: string
  phase?: string
  listed: number
  skipped: number
  fetched: number
  imported: number
  duplicates: number
  attachments: number
  errors: number
  totalEstimate: number
  startedAt?: string
  updatedAt?: string
  message?: string
}

export interface SyncedEmailBrief {
  sourceId?: string
  externalId: string
  title: string
  from?: string
  date: string
  status: string
  attachments?: string[]
  attachmentsImported?: number
  proposalDetected?: boolean
}

export interface GoogleSyncResponse {
  backfill?: boolean
  filteredNoise?: number
  account?: string
  fetched: number
  listed?: number
  imported: number
  duplicates: number
  skippedExisting?: number
  failed?: number
  blocked?: number
  attachmentsImported?: number
  studiosCreated: number
  calendarEvents: number
  calendarWarning?: string
  hasMore?: boolean
  nextPageToken?: string
  resultSizeEstimate?: number
  durationMs?: number
  gaps?: string[]
  items?: SyncedEmailBrief[]
  status?: GoogleStatusView
}

export interface ChannelSourceItem {
  id: string
  version: number
  connector: string
  externalId: string
  title: string
  excerpt: string
  from?: string
  to?: string
  account?: string
  conversationKey?: string
  attachments?: string[]
  gaps?: string[]
  expressedAt: string
  recordedAt: string
  jobState: string
  jobError?: string
  memoryCount: number
  derivedCount: number
}

export interface ChannelSourcePage {
  total: number
  extractedCount: number
  processingCount: number
  failedCount: number
  items: ChannelSourceItem[]
  next?: string
}

export interface ConnectorItemsResponse {
  kind: 'sources' | 'calendar'
  connection: ConnectionItem
  total: number
  extractedCount?: number
  processingCount?: number
  failedCount?: number
  items?: ChannelSourceItem[]
  next?: string
  events?: CalendarEventView[]
}

export interface EmailImportResult {
  email: { subject: string; from: string; date: string; attachments?: string[] }
  proposal: {
    detected: boolean
    projectTitle: string
    taskTitle: string
    dueAt?: string
    startDate?: string
    estimatedHours?: number
    reason: string
  }
  projectId?: string
  taskId?: string
}

export interface XAccount {
  userId: string
  username: string
  mode: 'oauth' | 'user' | 'app'
  streams: string[]
  imported: number
  lastSyncAt?: string
  nextSyncAt?: string
  lastError?: string
  rateLimitedUntil?: Record<string, string>
}

export interface XStatus {
  configured: boolean
  clientConfigured: boolean
  tokenConfigured: boolean
  envToken: boolean
  connected: boolean
  redirectUri: string
  syncPosts: boolean
  syncBookmarks: boolean
  syncLikes: boolean
  autoSync: boolean
  syncIntervalMinutes: number
  maxResults: number
  accounts: XAccount[]
}

export interface XProgress {
  running: boolean
  account?: string
  stream?: string
  listed: number
  imported: number
  duplicates: number
  deferred: number
  failed: number
}
