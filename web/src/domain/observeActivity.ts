export type ActivityEventKind = 'call' | 'usage' | 'action' | 'undo' | 'run' | 'stage' | 'decision'

export interface ActivityEventEvidence {
  provider?: string
  model?: string
  prompt?: string
  usageId?: string
  accounting?: string
  inputTokens?: number
  cachedInputTokens?: number
  outputTokens?: number
  cacheSavings?: number
  durationMs?: number
  costEstimated?: boolean
  heldReservation?: number
  retryOf?: string
  cause?: string
  attempt?: number
  attemptLimit?: number
  recoveryState?: string
  recoveryReason?: string
  errorDetail?: string
  applicationOutcome?: string
  applicationReason?: string
  unsupportedFallback?: unknown
  changes?: number
  undoOf?: string
  undoneAt?: string
  expiredAt?: string
  turn?: string
  thing?: string
  items?: string[]
  actionAt?: string
  agent?: string
  count?: number
  claim?: string
  claimVersion?: number
  class?: string
  item?: string
  action?: string
  hasPayload?: boolean
  smoke?: boolean
}

export interface ActivityEvent {
  at: string
  kind: ActivityEventKind
  eventId: string
  executionId: string | null
  rootExecutionId: string | null
  function: string
  outcome: string
  summary: string
  reason: string
  cost: number | null
  costKnown: boolean
  evidence: ActivityEventEvidence
}

export interface ActivityFunctionCost {
  function: string
  invocations: number
  returned: number
  settled: number
  unknownCost: number
  inputTokens: number
  cachedInputTokens?: number
  outputTokens: number
  cacheSavings?: number
}

export interface ActivityCost {
  settled: number
  cacheSavings?: number
  totalInputTokens?: number
  cachedInputTokens?: number
  invocations: number
  estimatedCostInvocations: number
  unknownCostInvocations: number
  heldReservations: number
  byFunction: ActivityFunctionCost[]
}

export interface ActivityDaySummary {
  failures: number
  deferrals: number
  overflows: number
}

export interface DayActivityHourlyRow {
  hour: number
  kind: ActivityEventKind
  function: string
  count: number
  cost: number
  cacheSavings: number
  failures: number
  deferrals: number
}

export interface DayActivity {
  date: string
  timezone: string
  dayStart?: string
  dayHours?: number
  hour?: number
  eventCount: number
  omittedEvents: number
  summary?: ActivityDaySummary
  kinds: Partial<Record<ActivityEventKind, number>>
  hourly?: DayActivityHourlyRow[]
  events: ActivityEvent[]
  cost: ActivityCost
  gaps: string[]
}

export interface BackgroundStageHealth {
  stage: string
  hourlyBudget: number
  success: number
  deferred: number
  failure: number
  overflow: number
  deferredBy: Record<string, number>
  lastFailure: string
  withdrawn: {
    deadlines: number
    requirements: number
  }
  calls: number
}

export interface BackgroundOverflow {
  stage: string
  reason: string
  count: number
}

export interface BackgroundHealth {
  stages: BackgroundStageHealth[]
  overflow: BackgroundOverflow[]
}

export type TidyDecisionKind = 'drop' | 'keep' | 'task' | 'idea'
export type TidyDateClass = 'past' | 'unclear' | 'habit'

export interface TidyDecisionItem {
  id: string
  at: string
  claimId: string
  claimVersion: number
  class: TidyDateClass
  decision: TidyDecisionKind
  entryTitle: string
  title: string
  reason: string
  itemId: string | null
  actionId: string | null
  undone: boolean
  undoable: boolean
  claimText: string
}

export interface TidyDecisionsPage {
  counts: {
    total: number
    drop: number
    keep: number
    task: number
    idea: number
    undone: number
  }
  total: number
  hasMore: boolean
  items: TidyDecisionItem[]
}

export interface InputConnectorCoverage {
  connector: string
  total: number
  attachments: number
  redacted: number
  latestAt: string
}

export interface InputImportBatch {
  id: string
  name: string
  state: 'importing' | 'paused' | 'done' | 'failed'
  total: number
  stored: number
  leftOut: number
  errorCode: string
  updatedAt: string
}

export interface InputCoverageGap {
  jobId?: string
  sourceId: string
  version: number
  title: string
  connector: string
  reason: 'attachment_redacted' | 'job_failed' | 'job_blocked' | string
  errorCode: string
  at: string
}

export interface InputCoverage {
  sourcesTotal: number
  attachmentsTotal: number
  redactedAttachments: number
  sourceJobsQueued: number
  sourceJobsFailed: number
  connectors: InputConnectorCoverage[]
  importBatches: InputImportBatch[]
  gaps: InputCoverageGap[]
}
