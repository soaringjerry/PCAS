import { reasonLabel, formatCallDiagnostic, outputLimitReason, replacementLabel } from './observeDiagnostics'
import type { Tone } from './labels'
import observeLabels from './observe-labels.json'
import type { ActivityEventKind, ActivityEvent, TidyDecisionKind } from './observeActivity'

export * from './observeDiagnostics'
export * from './observeActivity'
export * from './observeUsage'
export * from './observeTraceLabels'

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
  if (e.kind === 'call' && replacementLabel({ ...e.evidence, errorCode: e.reason })) return false
  if (isTransientScheduleYield(e)) return false
  if (e.kind === 'call' && isTerminalRecovery(e.evidence.recoveryState)) return true
  return e.outcome === 'failed' || e.outcome === 'failure' || e.outcome === 'unknown'
}

/**
 * Indexes active failed/unknown model calls by (executionId, reason) so a
 * companion background stage echo (e.g. model_call_failed on the same job)
 * is not counted or rendered as a second independent failure card.
 */
export function failedCallReasonKeys(events: ActivityEvent[]): Set<string> {
  const keys = new Set<string>()
  for (const ev of events) {
    if (ev.kind !== 'call' || !isEventProblem(ev) || !ev.reason) continue
    if (ev.executionId) keys.add(`${ev.executionId}\0${ev.reason}`)
    if (ev.rootExecutionId) keys.add(`${ev.rootExecutionId}\0${ev.reason}`)
  }
  return keys
}

export function isRedundantStageFailure(ev: ActivityEvent, failedCallKeys: Set<string>): boolean {
  if (ev.kind !== 'stage' || !isEventProblem(ev) || !ev.reason) return false
  return Boolean(
    (ev.executionId && failedCallKeys.has(`${ev.executionId}\0${ev.reason}`)) ||
      (ev.rootExecutionId && failedCallKeys.has(`${ev.rootExecutionId}\0${ev.reason}`)),
  )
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
export function eventResolutionGuide(reason?: string, outcome?: string, errorDetail?: string): EventResolutionGuide | null {
  const guide = baseGuide(reason, outcome, errorDetail)
  if (!errorDetail) return guide
  const result: EventResolutionGuide = guide ?? {
    severity: 'action', headline: '调用未完成', whatHappened: reasonLabel(reason || '') || '调用出现异常',
    actionText: '查看调用记录，确认失败阶段后再重试。',
  }
  return { ...result, whatHappened: result.whatHappened + ' 具体报错：' + errorDetail }
}

function baseGuide(reason?: string, outcome?: string, errorDetail?: string): EventResolutionGuide | null {
  const info = { errorCode: reason, errorDetail, outcome }
  if (outputLimitReason(info)) return {
    severity: 'action', headline: '模型用尽单次输出额度', whatHappened: formatCallDiagnostic(info),
    actionText: '缩小问题范围或拆分任务后重试，也可以提高模型的单次输出上限。',
  }
  if (reason === 'turn_superseded' || reason === 'soft_timeout_fallback') return {
    severity: 'auto', headline: reasonLabel(reason), whatHappened: formatCallDiagnostic(info),
    actionText: reason === 'turn_superseded' ? '请查看合并后的回复。' : '无需重试，可在调用链中查看后续步骤。',
  }
  if (reason === 'preparation_timeout') return {
    severity: 'action', headline: reasonLabel(reason), whatHappened: formatCallDiagnostic(info),
    actionText: '模型尚未开始生成。请稍后重试，若反复出现，请检查数据库连接与锁等待。',
  }
  if (/http[ =]+\d{3}/i.test(errorDetail || '')) return {
    severity: 'action', headline: '上游模型接口返回错误', whatHappened: reasonLabel(reason || '') || '模型请求未完成。',
    actionText: '请按上游状态码检查鉴权、请求参数、额度或服务可用性。',
  }
  const r = (reason ?? '').trim()
  if (!r && outcome !== 'failed' && outcome !== 'failure' && outcome !== 'unknown') return null

  if (r === 'vault_cloud_blocked') {
    return {
      severity: 'action',
      headline: '已由保险库隐私防火墙拦截，内容未发送至云端',
      whatHappened: '这条来源当前位于「保险库」隐私抽屉，系统禁止将其发往云端模型，且不会产生扣费。',
      actionText: '如确认无需锁在保险库，可前往资料库将该来源改回「私密/工作」抽屉（系统会自动重跑）；如希望继续留在保险库，可配置本地模型或在顶部横幅点「忽略报错」。',
      linkTo: '/library',
      linkLabel: '前往资料库调整隐私抽屉',
    }
  }
  if (r === 'model_call_failed') return {
    severity: 'action', headline: '模型调用没有完成', whatHappened: '模型未能返回可用的结果。',
    actionText: '请查看失败步骤的报错详情和输入输出，确认原因后重试。',
  }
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
