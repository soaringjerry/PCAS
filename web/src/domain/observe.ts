import type { Tone } from './labels'
import observeLabels from './observe-labels.json'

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
  toolTraces?: ToolTraceItem[]
  searches?: string[]
}

export interface UsageTraceChainCall {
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
  requestMeta?: Record<string, unknown>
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

export const activityKindOrder: ActivityEventKind[] = ['action', 'call', 'run', 'stage', 'decision', 'undo', 'usage']

export const activityKindLabel: Record<ActivityEventKind, string> = {
  call: '模型调用',
  usage: '历史用量',
  action: '执行动作',
  undo: '撤销记录',
  run: '副手任务',
  stage: '后台阶段',
  decision: '日期复查',
}

const functionLabels: Record<string, string> = observeLabels.functions
const reasonLabels: Record<string, string> = observeLabels.reasons
const reasonPrefixes: Record<string, string> = observeLabels.reasonPrefixes

export function functionLabel(name: string): string {
  if (!name) return '未命名环节'
  if (functionLabels[name]) return functionLabels[name]
  const base = name.split(':')[0]
  if (functionLabels[base]) return functionLabels[base]
  return name
}

const outcomeLabels: Record<string, { text: string; tone: Tone }> = {
  returned: { text: '已返回', tone: 'success' },
  recorded: { text: '已记录', tone: 'neutral' },
  executed: { text: '已执行', tone: 'success' },
  undone: { text: '已撤销', tone: 'neutral' },
  done: { text: '已完成', tone: 'success' },
  success: { text: '成功', tone: 'success' },
  deferred: { text: '延后等待', tone: 'warning' },
  waiting: { text: '等待中', tone: 'warning' },
  running: { text: '进行中', tone: 'accent' },
  prepared: { text: '已准备', tone: 'info' },
  started: { text: '调用中', tone: 'accent' },
  failed: { text: '失败', tone: 'danger' },
  failure: { text: '失败', tone: 'danger' },
  overflow: { text: '预算裁剪', tone: 'neutral' },
  unknown: { text: '结果未知', tone: 'warning' },
  kept: { text: '保持不变', tone: 'neutral' },
  keep: { text: '保持不变', tone: 'neutral' },
  drop: { text: '已关闭日期', tone: 'info' },
  task: { text: '转为待办', tone: 'success' },
  idea: { text: '转为想法', tone: 'accent' },
  closed: { text: '已关闭日期', tone: 'info' },
  converted: { text: '已转为事项', tone: 'success' },
  skipped: { text: '已跳过', tone: 'neutral' },
}

export function outcomeBadge(outcome: string): { text: string; tone: Tone } {
  return outcomeLabels[outcome] ?? { text: outcome || '未知', tone: 'neutral' }
}

export function reasonLabel(reason: string): string {
  if (!reason) return ''
  if (reasonLabels[reason]) return reasonLabels[reason]
  for (const [prefix, label] of Object.entries(reasonPrefixes)) {
    if (reason.startsWith(prefix)) {
      const rest = reason.slice(prefix.length)
      if (!rest) return label.replace(/：$/, '')
      return `${label}${reasonLabels[rest] ?? rest}`
    }
  }
  return reason
}

const accountingLabels: Record<string, string> = {
  settled: '已结算',
  not_reserved: '未预占（未发往模型）',
  reserved: '已预占',
  pending: '待结算',
  held: '保留预占（实际花费未知）',
  failed: '记账失败',
}

export function accountingLabel(state: string): string {
  return accountingLabels[state] ?? state
}

export function recoveryStateLabel(state: string): string {
  switch (state) {
    case 'exhausted':
      return '自动恢复耗尽（已暂停）'
    case 'budget_exhausted':
      return '恢复预算不足（已暂停）'
    case 'replaced':
      return '已重试替换'
    case 'active':
      return '正常'
    default:
      return state
  }
}

export function isTerminalRecovery(state?: string): boolean {
  return state === 'exhausted' || state === 'budget_exhausted'
}

const gapLabels: Record<string, string> = {
  'an action has no recorded link to the model call that proposed it; both carry the execution identity when the action came from a secretary turn':
    '执行动作本身未直接存模型调用 ID；来自秘书轮次的动作与调用共享同一个执行 ID，可用于关联查看。',
  'a background action and a date review decision carry no execution identity':
    '后台动作与日期复查决策当前未记录执行 ID，不会按相近时间强行猜测关联。',
  'usage written before the call journal has no outcome or reason':
    '统一调用流水上线前的历史用量缺少状态与原因字段。',
}

export function gapLabel(gap: string): string {
  return gapLabels[gap] ?? gap
}

/** Formats USD currency without rounding small sub-cent costs down to zero or losing fractional cents. */
export function formatCost(amount: number | null | undefined, known = true): string {
  if (!known || amount === null || amount === undefined || Number.isNaN(amount)) return '未知'
  if (amount === 0) return '$0'
  const abs = Math.abs(amount)
  if (abs < 0.01) return `$${amount.toFixed(4)}`
  if (abs < 0.1 && Math.abs(abs * 100 - Math.round(abs * 100)) > 1e-6) return `$${amount.toFixed(4)}`
  return `$${amount.toFixed(2)}`
}

export function formatTokens(n: number | null | undefined): string {
  if (!n) return '0'
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`
  if (n >= 10_000) return `${(n / 1_000).toFixed(1)}k`
  return n.toLocaleString('zh-CN')
}

export function formatDurationMs(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || Number.isNaN(ms)) return '—'
  if (ms < 1000) return `${Math.round(ms)} ms`
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)} s`
  return `${(ms / 60_000).toFixed(1)} min`
}

/** Shifts a YYYY-MM-DD civil date by `deltaDays` without local timezone drift. */
export function shiftCivilDate(date: string, deltaDays: number): string {
  const [y, m, d] = date.split('-').map(Number)
  const utc = Date.UTC(y, m - 1, d + deltaDays)
  return new Date(utc).toISOString().slice(0, 10)
}

/**
 * Transient scheduler yield: a bounded background write gave way to another
 * concurrent writer and automatically re-runs on the next scheduling tick.
 */
export function isTransientScheduleYield(e: ActivityEvent): boolean {
  return e.kind === 'stage' && e.reason === 'schedule_background_write_busy'
}

/**
 * Genuine unresolved failure, unknown call outcome, or terminal recovery pause.
 * Normal budget truncation (overflow), superseded transient retries (replaced),
 * compatibility fallbacks, and transient scheduler yields are not treated as hard anomalies.
 */
export function isEventProblem(e: ActivityEvent): boolean {
  if (e.kind === 'call' && e.evidence.recoveryState === 'replaced') return false
  if (isTransientScheduleYield(e)) return false
  if (e.kind === 'call' && isTerminalRecovery(e.evidence.recoveryState)) return true
  return e.outcome === 'failed' || e.outcome === 'failure' || e.outcome === 'unknown'
}

export function isEventDeferred(e: ActivityEvent): boolean {
  return e.outcome === 'deferred' || e.outcome === 'waiting' || isTransientScheduleYield(e)
}

export interface EventResolutionGuide {
  severity: 'auto' | 'action'
  headline: string
  whatHappened: string
  actionText: string
  linkTo?: string
  linkLabel?: string
}

/** Plain-language explanation & actionable next step for a failure or deferral reason. */
export function eventResolutionGuide(reason?: string, outcome?: string): EventResolutionGuide | null {
  const r = (reason ?? '').trim()
  if (!r && outcome !== 'failed' && outcome !== 'failure' && outcome !== 'unknown') return null

  if (r === 'schedule_background_write_busy' || r === 'background_write_busy') {
    return {
      severity: 'auto',
      headline: '短暂调度让行，系统会自动补跑，无需你处理',
      whatHappened:
        '后台写入为了不卡住你的操作，给数据库设了极短的 100ms 抢锁 / 2 秒事务上限；当另一条写入正好占着锁时，这次调度会主动让行退出。',
      actionText: '你的数据没有丢失，下个周期会自动继续执行；如果同一阶段持续频繁出现，可点开「花费与健康」确认状态。',
      linkTo: '/observe?tab=background',
      linkLabel: '查看花费与健康',
    }
  }
  if (r === 'provider_not_configured' || r === 'provider_unavailable' || r === 'model_provider_not_available') {
    return {
      severity: 'action',
      headline: '模型通道未配置好或当前不可用',
      whatHappened: '本次调用尝试访问的模型供应商接口无法连接、密钥失效或尚未启用。',
      actionText: '前往「模型设置」检查对应通道的 API Key / 本地服务状态并测试连通，修好后回到「花费与健康」一键重试。',
      linkTo: '/settings?tab=models',
      linkLabel: '检查模型通道设置',
    }
  }
  if (r === 'provider_rate_limited') {
    return {
      severity: 'auto',
      headline: '触发模型限流，已自动进入冷却等待',
      whatHappened: '上游模型接口返回限流或配额紧张，系统已自动拉长重试间隔保护账号。',
      actionText: '通常等几分钟会自动恢复；如果经常触发，建议在设置里切换或补充备用模型通道。',
      linkTo: '/settings?tab=models',
      linkLabel: '查看模型通道',
    }
  }
  if (r === 'budget_exceeded' || r === 'budget_deferred') {
    return {
      severity: 'auto',
      headline: '已触发每日预算保护上限',
      whatHappened: '为防止后台自动整理花超，系统在达到你设定的每日预算后主动暂停了新的调用。',
      actionText: '明天会自动恢复；如果今天需要继续运行，可在设置中调高每日预算上限。',
      linkTo: '/settings',
      linkLabel: '调整预算设置',
    }
  }
  if (
    r.endsWith('_hourly_limit') ||
    r === 'topic_project_daily_limit' ||
    r === 'handover_interval' ||
    r === 'project_handover_interval'
  ) {
    return {
      severity: 'auto',
      headline: '正常节流等待，到点后系统会自动继续',
      whatHappened: reasonLabel(r) || '该后台环节已达到本小时安全调用上限，主动排队以控制费用和速度。',
      actionText: '属于正常保护机制，不需要你手动干预。',
      linkTo: '/observe?tab=background',
      linkLabel: '查看各阶段小时配额',
    }
  }
  if (
    r === 'model_output_invalid' ||
    r.endsWith('_invalid_output') ||
    r === 'no_json_object' ||
    r === 'invalid_json' ||
    r === 'invalid_field_type'
  ) {
    return {
      severity: 'auto',
      headline: '模型输出格式未通过校验，已拦截保护原数据',
      whatHappened: '模型这次返回没有遵守严格的结构化 JSON 约定，系统已自动丢弃这次异常输出，不会污染你的记忆或事项。',
      actionText: '后台稍后会自动重跑；若同一任务反复格式出错，可切到「原始输入/输出」检查返回内容，或在设置里更换更稳定的模型。',
      linkTo: '/settings?tab=models',
      linkLabel: '检查模型配置',
    }
  }
  if (
    r === 'file_parse_failed' ||
    r.startsWith('file_pdf_') ||
    r.startsWith('file_audio_') ||
    r.startsWith('file_text_') ||
    r === 'file_parser_unsupported'
  ) {
    return {
      severity: 'action',
      headline: '附件解析未能完成，原始文件仍安全保留',
      whatHappened: reasonLabel(r) || '附件格式暂不支持、超出单次大小/页数上限或文件已损坏。',
      actionText: '前往「花费与健康」可原地重试或忽略该条报错；如果是超大 PDF/音频，可拆分或转为文本后再导入。',
      linkTo: '/observe?tab=background',
      linkLabel: '前往花费与健康处理',
    }
  }
  if (r === 'queue_attempts_exhausted' || r === 'provider_recovery_budget_exhausted') {
    return {
      severity: 'action',
      headline:
        r === 'provider_recovery_budget_exhausted'
          ? '模型渠道自动恢复额度已用尽，本轮已安全暂停'
          : '自动重试次数已用完，需手动决定是否重试',
      whatHappened:
        r === 'provider_recovery_budget_exhausted'
          ? '该模型通道在短时间内连续超时或结果未知，系统主动停下本轮自动恢复以防反复空转烧额度，原数据完好无损。'
          : '该任务连续多次尝试均未成功，系统暂停自动重试以避免白花额度。',
      actionText: '先确认网络和模型通道正常；如果顶部红色横幅或「花费与健康」里有暂停的任务，直接点「重新运行」或「忽略报错」即可。',
      linkTo: '/observe?tab=background',
      linkLabel: '前往花费与健康查看',
    }
  }
  if (
    r === 'timeout' ||
    r === 'deadline_exceeded' ||
    r === 'provider_outcome_unknown' ||
    r === 'model_call_failed' ||
    outcome === 'unknown'
  ) {
    return {
      severity: 'auto',
      headline: '模型接口超时或连接中断',
      whatHappened: reasonLabel(r) || '请求在等待模型响应时超时或网络中途断开，系统已记录状态并防止重复计费。',
      actionText: '偶发波动后台会自动重试恢复；如果频繁发生，请检查代理网络或前往模型设置切换接口。',
      linkTo: '/settings?tab=models',
      linkLabel: '检查模型连接',
    }
  }
  if (outcome === 'failed' || outcome === 'failure' || r.startsWith('schedule_') || r.startsWith('postgres_')) {
    return {
      severity: 'action',
      headline: '后台本次执行未完成，原数据保持完好',
      whatHappened: reasonLabel(r) || '后台环节在写入或调度时遇到了异常并已安全中止。',
      actionText: '建议打开「花费与健康」查看近 1 小时该阶段的运行状态与队列列表，如任务已暂停可直接原地重试。',
      linkTo: '/observe?tab=background',
      linkLabel: '前往花费与健康排查',
    }
  }
  return null
}

export function isEventOverflow(e: ActivityEvent): boolean {
  return e.outcome === 'overflow'
}

/** Whether an action row is eligible to offer the undo button (server still enforces all invariants). */
export function canOfferUndo(e: ActivityEvent): boolean {
  if (e.kind !== 'action' || e.outcome !== 'executed') return false
  if (e.evidence.undoneAt || e.evidence.expiredAt || e.evidence.undoOf) return false
  const ageMs = Date.now() - Date.parse(e.at)
  return Number.isFinite(ageMs) && ageMs < 30 * 24 * 60 * 60 * 1000
}

export const tidyClassLabel: Record<string, string> = {
  past: '已过日期',
  unclear: '日期未说清',
  habit: '无钟点固定安排',
}

export const tidyDecisionLabel: Record<TidyDecisionKind, { text: string; tone: Tone }> = {
  drop: { text: '已移出', tone: 'info' },
  keep: { text: '留着观察', tone: 'neutral' },
  task: { text: '建成待办', tone: 'success' },
  idea: { text: '建成想法', tone: 'accent' },
}

const connectorLabels: Record<string, string> = {
  'archive-records': '历史聊天导入',
  archive: '导入归档包',
  'archive-attachment': '归档附件',
  desk: '秘书对话',
  actions: '操作回执',
  capture: '随手记',
  'memory-input': '手动补充资料',
  telegram: 'Telegram 消息',
  gmail: 'Gmail 邮件',
  'gmail-attachment': 'Gmail 附件',
  calendar: '日历',
  'calendar-import': '日历导入',
  'attachment-text': '附件提取文字',
  corrections: '记忆纠正',
  'file-import': '文件导入',
}

export function connectorLabel(connector: string): string {
  return connectorLabels[connector] ?? (connector || '其他来源')
}

export function coverageGapLabel(reason: string, errorCode?: string): string {
  if (reason === 'attachment_redacted') return '原始附件已移除（保留文字）'
  if (reason === 'job_blocked') return errorCode ? `后台处理受阻：${reasonLabel(errorCode)}` : '后台处理受阻'
  if (reason === 'job_failed') return errorCode ? `处理失败：${reasonLabel(errorCode)}` : '处理失败'
  return reasonLabel(reason)
}

export const importBatchStateLabel: Record<string, { text: string; tone: Tone }> = {
  importing: { text: '导入中', tone: 'accent' },
  paused: { text: '已暂停', tone: 'warning' },
  done: { text: '已完成', tone: 'success' },
  failed: { text: '失败', tone: 'danger' },
}

export function formatBytes(bytes: number | null | undefined): string {
  if (bytes === null || bytes === undefined || Number.isNaN(bytes) || bytes <= 0) return '—'
  if (bytes >= 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
  if (bytes >= 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${bytes} B`
}

const selfGroupLabels: Record<string, string> = {
  'self:identity': '自我身份',
  'self:taste': '个人偏好',
  'self:rule': '行为规则',
  'self:goal': '长期目标',
}

export function planGroupLabel(group: UsageTracePlanGroup): string {
  if (group.kind === 'entity') {
    return group.name ? `对象：${group.name}` : `对象：${group.key.replace(/^entity:/, '').slice(0, 6)}`
  }
  return selfGroupLabels[group.key] ?? group.key
}

const depthLabels: Record<string, string> = {
  light: '轻度检索',
  medium: '标准检索',
  heavy: '深度检索',
}

export function recallDepthLabel(depth: string | undefined): string {
  if (!depth) return ''
  return depthLabels[depth] ?? depth
}

const traceRoleLabels: Record<string, string> = {
  secretary: '阿序·前台',
  archivist: '司卷·档案',
  scout: '驿使·情报',
  butler: '度支·管家',
  deputy: '执笔·副手',
  auditor: '明察·审校',
  shopkeeper: '项目掌门',
  specialist: '团队专家',
}

export function traceRoleLabel(role: string | undefined): string {
  if (!role) return ''
  const key = role.trim().toLowerCase()
  if (key.startsWith('shop:')) return '项目掌门'
  return traceRoleLabels[key] ?? role
}

const toolActionLabels: Record<string, string> = {
  archivist_deep_research: '档案深度研判',
  archivist_read_evidence: '顺指针翻看原文',
  archivist_search_memories: '检索记忆库',
  archivist_browse_group: '翻阅记忆分组',
  archivist_search_sources: '全文搜原始资料',
  archivist_scan_sources: '全库跨源盘点',
  scout_check_gmail: '核查 Gmail 邮箱',
  scout_web_search: '联网检索公开资料',
  scout_fetch_webpage: '实时读取公开网页',
  web_search: '联网检索',
  butler_check_schedule: '核对日程与冲突',
  butler_check_context: '核查位置与现场信号',
  shopkeeper_inspect: '调取项目全貌',
  consult_specialist: '专家模型会诊',
}

export function toolActionLabel(tool: string): string {
  return toolActionLabels[tool] ?? tool
}

export type ToolExecutionKind = 'local' | 'external' | 'subagent'

export interface ToolKindMeta {
  kind: ToolExecutionKind
  badge: string
  shortBadge: string
  hint: string
}

const subagentTools = new Set(['archivist_deep_research', 'consult_specialist'])
const externalTools = new Set(['scout_check_gmail', 'scout_web_search', 'scout_fetch_webpage', 'web_search'])

export function toolKindInfo(tool: string): ToolKindMeta {
  if (subagentTools.has(tool)) {
    return {
      kind: 'subagent',
      badge: 'AI 子助手 · 独立模型',
      shortBadge: '子AI',
      hint: '会调用独立子模型做深度研判；触发后可在左侧调用链点开查看它自己的完整 Prompt 组装',
    }
  }
  if (externalTools.has(tool)) {
    return {
      kind: 'external',
      badge: '外部查证工具 · 无独立模型',
      shortBadge: '外联',
      hint: '由主模型直接调用的邮箱/网页/搜索接口工具，不经过独立子模型，也没有子 Prompt',
    }
  }
  return {
    kind: 'local',
    badge: '本地查库工具 · 无独立模型',
    shortBadge: '查库',
    hint: '由主模型直接调用的本地数据库查询函数（毫秒级），不经过独立子模型，也没有子 Prompt',
  }
}

const toolErrorLabels: Record<string, string> = {
  read_failed: '读取失败',
  search_failed: '检索失败',
  scan_failed: '盘点失败',
  fetch_failed: '网页抓取失败',
  consult_failed: '专家会诊调用失败',
  project_not_found: '未找到对应项目',
  group_not_found: '未找到对应记忆分组',
  unknown_ref: '未找到对应记忆/来源编号',
  invalid_ref: '编号格式无效',
  missing_ref: '缺少必填编号参数',
  missing_query: '缺少检索关键词',
  missing_url: '缺少网址参数',
  missing_question: '缺少提问内容',
  consult_limit: '达到单轮会诊次数上限',
  invalid_role: '不支持的专家角色',
  no_execution: '当前上下文不支持会诊',
  invalid_policy: '当前策略不支持会诊',
  unavailable: '工具未配置或不可用',
  unsupported_tool: '不支持的工具名称',
  panic: '工具执行发生内部异常',
}

export function toolErrorLabel(code: string | undefined): string {
  if (!code) return ''
  return toolErrorLabels[code] ?? code
}

export function formatToolErrorText(tr: Pick<ToolTraceItem, 'error' | 'errorDetail'>): string {
  if (!tr.error) return ''
  const label = toolErrorLabel(tr.error)
  const head = label === tr.error ? `失败：${tr.error}` : `${label}（${tr.error}）`
  const detail = tr.errorDetail?.trim()
  if (detail) return `${head} — ${detail}`
  return head
}

export function formatProviderModel(provider: string | undefined, model: string | undefined): string {
  const p = (provider ?? '').trim()
  const m = (model ?? '').trim()
  if (!p) return m || '未记录模型'
  if (!m) return p
  if (p.toLowerCase() === m.toLowerCase()) return m
  return `${p} / ${m}`
}
