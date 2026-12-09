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

export interface PoolProviderView {
  id: string
  name: string
  protocol: string
  base_url?: string
  model: string
  tier: string
  local: boolean
  uncensored: boolean
  vision: boolean
  search: boolean
  input_cny_per_million: number
  output_cny_per_million: number
  cost_mode: string
  enabled: boolean
  available: boolean
  key_configured: boolean
  managed: boolean
}

export interface RoutingPolicy {
  auto_enabled: boolean
  budget_downgrade_pct: number
  prefer_local_background: boolean
  secretary_provider?: string
  deputy_provider?: string
  background_provider?: string
  private_provider?: string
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
  routing: RoutingPolicy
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

export interface GoogleAccountSummary {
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

export interface GoogleStatusView {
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
