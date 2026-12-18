/** Client view of the backend `CacheXRayReport` (`schema: "pcas.cache-xray/v1"`).
 *  Every field is normalized by `normalizeCacheXRay`, so a partial or older report
 *  never crashes the pane; missing numbers become 0 and missing lists become []. */

export type CacheBreakpointKey = 'bp1' | 'bp2' | 'bp3' | 'tail'

export interface CacheCallRef {
  callId: string
  at: string
  model: string
  provider: string
  role: string
  function: string
  label: string
  inputTokens: number
  cachedInputTokens: number
  cacheWriteTokens: number
  costUsd: number
}

export interface CacheSegment {
  id: string
  label: string
  bp: CacheBreakpointKey
  startByte: number
  endByte: number
}

export interface CacheBreakpoint {
  id: string
  label: string
  byte: number
  hit: boolean
}

export interface CacheDivergence {
  byteOffset: number
  charOffset: number
  target: string
  segmentId: string
  segmentLabel: string
  line: number
  column: number
  sectionLine: number
  window: { prev: string; curr: string }
}

export interface CacheCause {
  code: string
  confidence: number
  label: string
  detail: string
  fixHint: string
}

export type CacheVerdictTone = 'good' | 'warn' | 'bad' | 'neutral'

export interface CacheVerdict {
  tone: CacheVerdictTone
  hitRatio: number
  savedUsd: number
  wastedUsd: number
  deltaUsd: number
  text: string
}

export interface CacheRound {
  round: number
  label: string
  cachedReadTokens: number
  cacheWriteTokens: number
  uncachedTokens: number
  costUsd: number
}

export interface CacheXRayReport {
  schema: 'pcas.cache-xray/v1'
  status: string
  baselineMode: string
  current: CacheCallRef | null
  baseline: CacheCallRef | null
  candidates: CacheCallRef[]
  segments: { current: CacheSegment[]; baseline: CacheSegment[] }
  commonPrefixBytes: number
  rawMismatchByte: number | null
  toolsEqual: boolean
  instructionsEqual: boolean
  breakpoints: CacheBreakpoint[]
  divergence: CacheDivergence | null
  causes: CacheCause[]
  verdict: CacheVerdict
  rounds: CacheRound[]
}

export const BREAKPOINT_LABEL: Record<CacheBreakpointKey, string> = {
  bp1: 'BP1 (System+Tools)',
  bp2: 'BP2 (Static)',
  bp3: 'BP3 (History)',
  tail: 'Tail',
}

export const BASELINE_MODE_LABEL: Record<string, string> = {
  previous_turn: '上一轮',
  previous: '上一轮',
  same_role: '同角色上一次',
  manual: '手动指定',
}

type Raw = Record<string, unknown>

const obj = (v: unknown): Raw => (v && typeof v === 'object' && !Array.isArray(v) ? (v as Raw) : {})
const num = (v: unknown, fallback = 0): number => (typeof v === 'number' && Number.isFinite(v) ? v : fallback)
const str = (v: unknown, fallback = ''): string => (typeof v === 'string' ? v : fallback)
const list = (v: unknown): unknown[] => (Array.isArray(v) ? v : [])

function bpKey(v: unknown): CacheBreakpointKey {
  const s = str(v).toLowerCase()
  return s === 'bp1' || s === 'bp2' || s === 'bp3' ? s : 'tail'
}

function callRef(v: unknown): CacheCallRef | null {
  const r = obj(v)
  const callId = str(r.callId) || str(r.id)
  if (!callId) return null
  return {
    callId,
    at: str(r.at) || str(r.createdAt),
    model: str(r.model),
    provider: str(r.provider),
    role: str(r.role),
    function: str(r.function),
    label: str(r.label),
    inputTokens: num(r.inputTokens),
    cachedInputTokens: num(r.cachedInputTokens),
    cacheWriteTokens: num(r.cacheWriteTokens),
    costUsd: num(r.costUsd, num(r.cost)),
  }
}

function segments(v: unknown): CacheSegment[] {
  let cursor = 0
  return list(v).map((item, i) => {
    const r = obj(item)
    const start = num(r.startByte, cursor)
    const end = num(r.endByte, start + num(r.bytes))
    cursor = Math.max(end, start)
    const bp = bpKey(r.bp ?? r.breakpoint)
    return { id: str(r.id) || `seg-${i}`, label: str(r.label) || BREAKPOINT_LABEL[bp], bp, startByte: start, endByte: Math.max(end, start) }
  })
}

function tone(v: unknown): CacheVerdictTone {
  const s = str(v)
  return s === 'good' || s === 'warn' || s === 'bad' ? s : 'neutral'
}

/** Tolerant reader: returns null only when the payload is clearly not a cache X-ray report. */
export function normalizeCacheXRay(raw: unknown): CacheXRayReport | null {
  const r = obj(raw)
  if (r.schema !== undefined && r.schema !== 'pcas.cache-xray/v1') return null
  const seg = obj(r.segments)
  const div = obj(r.divergence)
  const win = obj(div.window)
  const verdict = obj(r.verdict)
  const mismatch = r.rawMismatchByte
  return {
    schema: 'pcas.cache-xray/v1',
    status: str(r.status, 'ok'),
    baselineMode: str(r.baselineMode),
    current: callRef(r.current),
    baseline: callRef(r.baseline),
    candidates: list(r.candidates).map(callRef).filter((c): c is CacheCallRef => c !== null),
    segments: { current: segments(seg.current), baseline: segments(seg.baseline) },
    commonPrefixBytes: Math.max(0, num(r.commonPrefixBytes)),
    rawMismatchByte: typeof mismatch === 'number' && Number.isFinite(mismatch) ? mismatch : null,
    toolsEqual: r.toolsEqual !== false,
    instructionsEqual: r.instructionsEqual !== false,
    breakpoints: list(r.breakpoints).map((b, i) => {
      const x = obj(b)
      return { id: str(x.id) || `bp-${i}`, label: str(x.label), byte: num(x.byte), hit: Boolean(x.hit) }
    }),
    divergence:
      r.divergence && typeof r.divergence === 'object'
        ? {
            byteOffset: num(div.byteOffset),
            charOffset: num(div.charOffset),
            target: str(div.target),
            segmentId: str(div.segmentId),
            segmentLabel: str(div.segmentLabel),
            line: num(div.line, 1),
            column: num(div.column, 1),
            sectionLine: num(div.sectionLine, 1),
            window: { prev: str(win.prev), curr: str(win.curr) },
          }
        : null,
    causes: list(r.causes).map((c) => {
      const x = obj(c)
      return { code: str(x.code), confidence: num(x.confidence), label: str(x.label) || str(x.code), detail: str(x.detail), fixHint: str(x.fixHint) }
    }),
    verdict: {
      tone: tone(verdict.tone),
      hitRatio: num(verdict.hitRatio),
      savedUsd: num(verdict.savedUsd),
      wastedUsd: num(verdict.wastedUsd),
      deltaUsd: num(verdict.deltaUsd),
      text: str(verdict.text),
    },
    rounds: list(r.rounds).map((x, i) => {
      const y = obj(x)
      return {
        round: num(y.round, i + 1),
        label: str(y.label),
        cachedReadTokens: num(y.cachedReadTokens),
        cacheWriteTokens: num(y.cacheWriteTokens),
        uncachedTokens: num(y.uncachedTokens),
        costUsd: num(y.costUsd),
      }
    }),
  }
}

export function formatUsd(v: number): string {
  const abs = Math.abs(v)
  // Per-call costs are fractions of a cent to a few cents: keep four decimals below $1.
  const digits = abs > 0 && abs < 1 ? 4 : 2
  return `${v < 0 ? '-' : ''}$${abs.toFixed(digits)}`
}

export function formatByteCount(v: number): string {
  return `${Math.round(v).toLocaleString('en-US')} B`
}

/** Converts `{bytes}` lists (replay assembly) into contiguous byte ranges. */
export function segmentsFromSizes(items: { id: string; label: string; bp: CacheBreakpointKey; bytes: number }[]): CacheSegment[] {
  let cursor = 0
  return items.map((s) => {
    const seg = { id: s.id, label: s.label || BREAKPOINT_LABEL[s.bp], bp: s.bp, startByte: cursor, endByte: cursor + s.bytes }
    cursor += s.bytes
    return seg
  })
}
