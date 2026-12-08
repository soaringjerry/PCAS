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
  uid: string
  title: string
  location?: string
  description?: string
  startsAt: string
  endsAt: string
  allDay: boolean
  status: string
}

export interface CalendarConflict {
  id: string
  leftTitle: string
  leftKind: string
  rightTitle: string
  rightKind: string
  overlapStart: string
  overlapEnd: string
  overlapMinutes: number
  summary: string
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

export interface GoogleStatusView {
  configured: boolean
  envConfigured: boolean
  clientId?: string
  secretConfigured: boolean
  connected: boolean
  email?: string
  scopes?: string[]
  gmailQuery: string
  syncCalendar: boolean
  autoCreateStudio: boolean
  lastSyncAt?: string
  lastSyncImported: number
  lastError?: string
  redirectUri: string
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
