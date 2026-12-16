import { formatCost, formatDurationMs } from '../../domain/observe'
import type { ObserveStoryItem } from '../../domain/observeStory'

export function storySecondaryLine(item: ObserveStoryItem): string {
  const parts: string[] = []
  if (item.verdictLabel === '已让行合并') parts.push(item.verdictLabel)
  if (item.order) {
    const roles = [...new Set(item.order.hops.map((h) => h.role?.name).filter(Boolean))]
    if (roles.length > 0) parts.push(roles.join(' → '))
    const toolCalls = item.order.hops.reduce((sum, h) => sum + (h.toolCalls ?? 0), 0)
    const maxRounds = item.order.hops.reduce((m, h) => Math.max(m, h.toolRounds ?? 0), 0)
    if (toolCalls > 0) parts.push(`查证 ${maxRounds || 1} 轮·${toolCalls} 步`)
  } else if (item.subtitle && !item.diagnosticDetail && item.kind !== 'turn') {
    parts.push(item.subtitle)
  } else if (item.events[0]?.evidence.model) {
    parts.push(item.events[0].evidence.model)
  }
  if (item.durationMs) parts.push(formatDurationMs(item.durationMs))
  if (item.cacheHitPct > 0) parts.push(`缓存命中 ${Math.round(item.cacheHitPct)}%`)
  if (item.cacheSavings > 0.0001) parts.push(`省 ${formatCost(item.cacheSavings)}`)
  if (item.hasIssue && !item.diagnosticDetail && item.subtitle && !parts.includes(item.subtitle)) {
    parts.push(item.subtitle)
  }
  return parts.join(' · ')
}
