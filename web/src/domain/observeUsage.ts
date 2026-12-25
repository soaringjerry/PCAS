import type { RoundTranscriptItem, RoundUsageItem } from '../api/types'

export interface UsageDurationStat {
  measuredCalls?: number
  median: number | null
  max: number | null
}

export interface UsagePurpose {
  purpose: string
  calls: number
  inputTokens: number
  cachedInputTokens?: number
  cacheWriteTokens?: number
  cacheSavings?: number
  outputTokens: number
  cost: number
  estimatedTokenCalls: number
  estimatedCostCalls: number
  durationMs: UsageDurationStat
}

export interface UsageTiming {
  kind: string
  tier: string
  executions: number
  prepareMs: UsageDurationStat
  answerMs: UsageDurationStat
  selfcheckMs: UsageDurationStat
  writebackMs: UsageDurationStat
  modelMs: UsageDurationStat
  totalMs: UsageDurationStat
  otherMs: UsageDurationStat
}

export interface UsageDay {
  date: string
  purposes: UsagePurpose[]
  timings: UsageTiming[]
}

export interface UsageSummary {
  days: UsageDay[]
  purposes?: UsagePurpose[]
  timings?: UsageTiming[]
}

export interface UsageCallRef {
  id: string
  version: number
  kind: 'claim' | 'source' | 'chunk' | 'episode' | 'summary' | 'entity' | string
  text: string
  deleted: boolean
  sourceId?: string
  sourceVersion?: number
}

export interface UsageCall {
  id: string
  callId?: string | null
  hasPayload?: boolean
  at: string
  purpose: string
  agentId: string | null
  model: string
  inputTokens: number
  cachedInputTokens?: number
  cacheWriteTokens?: number
  outputTokens: number
  cost: number
  cacheSavings?: number
  turnId: string | null
  runId: string | null
  jobId: string | null
  refs: UsageCallRef[]
  tier: string
  plan?: unknown
  inputEstimated: boolean
  outputEstimated: boolean
  costEstimated: boolean
  durationMs: number | null
  executionTiming?: {
    kind: string
    tier: string
    prepareMs: number
    answerMs: number
    selfcheckMs: number
    writebackMs: number
    modelMs: number
    totalMs: number
    otherMs: number
  }
}

export function refKindLabel(kind: string): string {
  switch (kind) {
    case 'claim':
      return '记忆'
    case 'source':
      return '来源原文'
    case 'chunk':
      return '原文切片'
    case 'episode':
      return '情景摘要'
    case 'summary':
      return '摘要'
    case 'entity':
      return '实体'
    default:
      return kind || '记录'
  }
}

export function summarizeUsageRefs(refs: UsageCallRef[]): string {
  const counts = new Map<string, number>()
  const order = ['claim', 'source', 'chunk', 'episode', 'summary', 'entity']
  for (const r of refs) {
    const key = r.kind || 'claim'
    counts.set(key, (counts.get(key) ?? 0) + 1)
  }
  const parts: string[] = []
  for (const k of order) {
    const n = counts.get(k)
    if (n && n > 0) {
      parts.push(`${n} 条${refKindLabel(k)}`)
      counts.delete(k)
    }
  }
  for (const [k, n] of counts.entries()) {
    parts.push(`${n} 条${refKindLabel(k)}`)
  }
  return parts.join(' · ')
}

export function isEmbeddingFunction(fn: string): boolean {
  return fn === 'embedding' || fn === 'query_embedding'
}

export interface UsageCallsPage {
  items: UsageCall[]
  next?: string
}

export interface ToolTraceItem {
  round: number
  role?: string
  tool: string
  reason?: string
  summary?: string
  query?: string
  count?: number
  startedOffsetMs?: number
  durationMs?: number
  error?: string
  errorDetail?: string
}

export interface UsageTraceInvocation {
  errorDetail?: string
  recoveryReason?: string
  id: string
  executionId: string
  rootExecutionId: string
  function: string
  stage: string
  provider: string
  model: string
  routingRole?: string
  promptName: string
  schemaName: string
  outcome: string
  errorCode: string
  accountingState: string
  attempt: number
  attemptLimit: number
  recoveryState: string
  unsupportedFallback?: unknown
  inputBytes?: number
  coverage?: string
  gaps: string[]
  hasPayload?: boolean
  smoke?: boolean
  toolTraces?: ToolTraceItem[]
  searches?: string[]
}

export interface UsageTraceChainCall {
  errorDetail?: string
  recoveryReason?: string
  recoveryState?: string
  id: string
  usageId: string | null
  function: string
  stage: string
  provider: string
  model: string
  routingRole?: string
  promptName: string
  outcome: string
  errorCode: string
  accountingState: string
  durationMs: number | null
  inputTokens: number | null
  cachedInputTokens?: number | null
  outputTokens: number | null
  cost: number | null
  cacheSavings?: number | null
  refCount: number
  at: string
  isCurrent: boolean
  hasPayload?: boolean
  toolTraces?: ToolTraceItem[]
  searches?: string[]
}

export interface ModelCallPayload {
  recoveryReason?: string
  recoveryState?: string
  callId: string
  executionId: string
  rootExecutionId: string
  usageId: string | null
  function: string
  stage: string
  provider: string
  model: string
  promptName: string
  instructionHash: string
  schemaName: string
  outcome: string
  errorCode: string
  accountingState: string
  attempt: number
  attemptLimit: number
  createdAt: string
  startedAt: string | null
  finishedAt: string | null
  durationMs: number | null
  inputTokens: number | null
  cachedInputTokens?: number | null
  cacheWriteTokens?: number | null
  outputTokens: number | null
  cost: number | null
  cacheSavings?: number | null
  hasPayload: boolean
  truncated: boolean
  instructions: string
  modelInput: string
  promptJson?: unknown
  schemaJson?: unknown
  requestMeta?: Record<string, unknown> & {
    roundTranscripts?: RoundTranscriptItem[]
    roundUsages?: RoundUsageItem[]
    toolTraces?: ToolTraceItem[]
  }
  rawOutput: string
  errorDetail: string
}

export interface UsageTracePlanGroup {
  key: string
  kind: 'self' | 'entity' | string
  name: string
}

export interface UsageTraceTurn {
  id: string
  thingId: string | null
  question: string
  answer: string
  createdAt: string
  dependencyKeys: string[]
}

export interface UsageTraceRun {
  id: string
  thingId: string | null
  kind: string
  status: string
  prompt: string
  outputPreview: string
  error: string
}

export interface UsageTraceAction {
  id: string
  source: string
  summary: string
  changes: number
  createdAt: string
  undoneAt: string | null
  expiredAt: string | null
  itemIds: string[]
}

export interface UsageCallTrace {
  call: UsageCall
  invocation: UsageTraceInvocation | null
  chain: UsageTraceChainCall[]
  planGroups: UsageTracePlanGroup[]
  turn: UsageTraceTurn | null
  run: UsageTraceRun | null
  actions: UsageTraceAction[]
}
