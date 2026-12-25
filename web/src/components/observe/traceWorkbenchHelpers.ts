import {
  functionLabel,
  traceRoleLabel,
  type ToolTraceItem,
  type UsageCallRef,
  type UsageTraceChainCall,
} from '../../domain/observe'

export function tryPrettyJSON(raw: string): { isJSON: boolean; formatted: string } {
  const trimmed = raw.trim()
  if (!trimmed || (!trimmed.startsWith('{') && !trimmed.startsWith('['))) {
    return { isJSON: false, formatted: raw }
  }
  try {
    return { isJSON: true, formatted: JSON.stringify(JSON.parse(trimmed), null, 2) }
  } catch {
    return { isJSON: false, formatted: raw }
  }
}

export function countHits(haystack: string, needle: string): number {
  if (!needle || !haystack) return 0
  const low = haystack.toLowerCase()
  const q = needle.toLowerCase()
  let count = 0
  let pos = 0
  while ((pos = low.indexOf(q, pos)) !== -1) {
    count++
    pos += q.length
    if (count >= 999) break
  }
  return count
}

export function chainStepTitle(c: UsageTraceChainCall): string {
  if (c.function === 'vision') return '图片识图'
  if (c.function === 'transcription') return '语音转写'
  if (c.function === 'query_embedding' || c.function === 'embedding') return '检索向量化'
  if (c.stage === 'reader:jev' || c.stage === 'reader:jev:canary' || c.stage === 'reader:jev:shadow') return '证据快筛'
  if (c.stage === 'select_groups') return '筛选记忆分组'
  if (c.stage.startsWith('read_group')) return '深读记忆分组'
  if (c.function === 'specialist' || c.stage.startsWith('specialist:')) {
    const role = c.stage.replace(/^specialist:/, '')
    const name = traceRoleLabel(role)
    return name ? `${name} · 专家研判` : '团队专家会诊'
  }
  if (c.stage === 'selfcheck' || c.function === 'selfcheck') return '明察 · 事实自查'
  if (c.stage === 'revise') return `${functionLabel(c.function)} · 修订草稿`
  if (c.stage === 'answer') return `${functionLabel(c.function)} · 主回答`
  return functionLabel(c.function)
}

export function groupToolRounds(traces: ToolTraceItem[]) {
  const map = new Map<number, ToolTraceItem[]>()
  for (const tr of traces) {
    const r = tr.round && tr.round > 0 ? tr.round : 1
    const list = map.get(r)
    if (list) list.push(tr)
    else map.set(r, [tr])
  }
  return Array.from(map.entries())
    .sort((a, b) => a[0] - b[0])
    .map(([round, steps]) => ({
      round,
      steps,
      totalMs: steps.reduce((sum, s) => sum + (s.durationMs ?? 0), 0),
      hitCount: steps.reduce((sum, s) => sum + (s.count ?? 0), 0),
      errorCount: steps.filter((s) => Boolean(s.error)).length,
    }))
}

export function refKey(r: UsageCallRef): string {
  return `${r.kind}:${r.id}:${r.version}`
}
