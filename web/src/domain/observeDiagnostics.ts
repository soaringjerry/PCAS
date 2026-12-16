import observeLabels from './observe-labels.json'
import type { ActivityEvent } from './observeActivity'

const reasonLabels: Record<string, string> = observeLabels.reasons
const reasonPrefixes: Record<string, string> = observeLabels.reasonPrefixes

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

export function formatDurationMs(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || Number.isNaN(ms)) return '—'
  if (ms < 1000) return `${Math.round(ms)} ms`
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)} s`
  return `${(ms / 60_000).toFixed(1)} min`
}

export interface CallDiagnostic {
  errorCode?: string
  errorDetail?: string
  recoveryState?: string
  recoveryReason?: string
  outcome?: string
  provider?: string
  model?: string
  stage?: string
  durationMs?: number | null
}

export function replacementLabel(call: CallDiagnostic): string {
  if (call.errorCode === 'turn_superseded' || call.recoveryReason === 'turn_superseded') return '已让行'
  if (call.errorCode === 'soft_timeout_fallback' || ['lexical_recall_fallback', 'full_evidence_fallback'].includes(call.recoveryReason || '')) return '已降级'
  return call.recoveryState === 'replaced' ? '已替代' : ''
}

export function failedCall(call: CallDiagnostic): boolean {
  return !replacementLabel(call) && ['failed', 'failure', 'unknown'].includes(call.outcome || '')
}

export function outputLimitReason(call: CallDiagnostic): string {
  return call.errorDetail?.match(/finish_reason=(length|max_tokens|max_output_tokens)\b/)?.[1] ??
    (call.errorCode === 'output_truncated_length' ? 'length' : '')
}

const explanations: Record<string, string> = {
  '400': '上游拒绝请求参数', '401': '模型鉴权失败', '403': '上游拒绝访问', '404': '未找到模型或接口',
  '408': '上游请求超时', '429': '接口限流或额度不足', '500': '上游服务异常', '502': '上游网关异常',
  '503': '模型服务暂不可用', '504': '上游网关超时',
}

export function formatCallDiagnostic(call: CallDiagnostic): string {
  const code = call.errorCode?.trim() || ''
  const detail = call.errorDetail?.trim() || ''
  const replacement = replacementLabel(call)
  if (replacement === '已让行') return '收到后续补充消息，本轮已自动让行并合并回复'
  if (replacement === '已降级') return '超出快速响应预算，已自动降级继续执行（未中断本轮回复）'
  const limit = outputLimitReason(call)
  if (limit) return `模型输出触达长度上限被截断，未生成可见正文 (finish_reason=${limit})`
  if (code === 'preparation_timeout') return '调用前准备或抢锁超时 (context deadline exceeded)'
  if (code === 'provider_outcome_unknown') {
    if (detail.includes('context deadline exceeded')) {
      return `等待模型响应超时，连接已断开 (${call.durationMs ? formatDurationMs(call.durationMs) : 'deadline exceeded'})`
    }
    if (detail.includes('context canceled')) return '请求在返回前被取消 (context canceled)'
  }
  const status = detail.match(/http[ =]+(\d{3})/i)?.[1]
  const label = (status && explanations[status]) || reasonLabel(code) || (failedCall(call) ? '调用未完成' : '')
  return [label, detail !== code && detail !== label ? detail : ''].filter(Boolean).join('：')
}

export function eventDiagnostic(ev: ActivityEvent): CallDiagnostic {
  return { ...ev.evidence, stage: ev.summary || ev.function, outcome: ev.outcome, errorCode: ev.reason }
}
