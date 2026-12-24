import { cacheBands, type CacheRound, type CacheXRayReport } from './types'

/** Keep the price in US cents even when it is smaller than one hundredth of a cent. */
export function cents(usd: number | null): string {
  if (usd == null) return '未估算'
  const amount = Math.abs(usd) * 100
  const value = amount > 0 && amount < 0.01 ? '<0.01' : amount.toFixed(2)
  return `${usd < 0 ? '−' : ''}${value}¢`
}

export function roundTokens(r: CacheRound): number {
  return r.cachedReadTokens + r.cacheWriteTokens + r.uncachedTokens
}

export function readRatio(r: CacheRound): number | null {
  const total = roundTokens(r)
  return total ? r.cachedReadTokens / total : null
}

export function rate(value: number | null): string {
  if (value === null) return '—'
  const pct = Math.min(100, Math.max(0, value * 100))
  if (pct > 0 && pct < 0.1) return '<0.1%'
  if (pct > 99.9 && pct < 100) return '>99.9%'
  return `${Number(pct.toFixed(1))}%`
}

/** A shared text prefix is measurable in bytes. Only the provider reports token hits. */
export function spectrum(report: CacheXRayReport) {
  const bands = cacheBands(report.segments.current)
  const end = bands.at(-1)?.endByte ?? 0
  const baseline = cacheBands(report.segments.baseline)
  const comparable = !!report.baseline && report.status !== 'payload_unavailable' && report.status !== 'no_baseline'
  const divergence = comparable ? report.divergence : null
  // Tool changes come from hashes and have no recorded byte span.
  const toolChange = divergence?.target === 'tools' || report.toolsEqual === false
  const text = toolChange ? null : divergence
  // Within a UTF-8 character the first differing byte can follow the start of the differing character.
  const raw = report.rawMismatchByte
  const sameCharacter = text && raw !== null && raw >= text.byteOffset && raw - text.byteOffset < 4
  const fracture = sameCharacter ? raw : text?.byteOffset ?? null
  const at = (byte: number) => bands.find((b) => b.startByte <= byte && (byte < b.endByte || byte === end && b.endByte === end))
  const band = fracture !== null ? at(fracture) : undefined
  const status = report.status === 'payload_unavailable' ? '缺少请求记录'
    : !comparable ? '无可比基线'
    : toolChange ? '工具清单变化'
    : report.status === 'partial' ? '仅有部分记录'
    : end && report.commonPrefixBytes === end && baseline.at(-1)?.endByte === end ? '前缀一致'
    : '未定位到分歧'
  return { bands, baseline, end, text, fracture, band, at, comparable, status }
}

export function shortBand(bp?: string) {
  return bp === 'tail' ? 'Tail' : bp?.toUpperCase()
}
