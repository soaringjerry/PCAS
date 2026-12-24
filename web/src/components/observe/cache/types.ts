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

export interface CacheDiffLine {
  no?: number
  text: string
  mark?: [number, number]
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
  window: { prev: CacheDiffLine[]; curr: CacheDiffLine[] }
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
  wastedUsd: number | null
  deltaUsd: number
  text: string
}

export interface CacheRound {
  round: number
  label: string
  cachedReadTokens: number
  movingBreakpoint?: boolean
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
  toolsEqual: boolean | null
  instructionsEqual: boolean | null
  breakpoints: CacheBreakpoint[]
  divergence: CacheDivergence | null
  causes: CacheCause[]
  verdict: CacheVerdict
  rounds: CacheRound[]
}

export const BREAKPOINT_LABEL: Record<CacheBreakpointKey, string> = {
  bp1: 'BP1 系统与工具',
  bp2: 'BP2 静态底本',
  bp3: 'BP3 对话历史',
  tail: 'Tail 本轮动态',
}

export const BASELINE_MODE_LABEL: Record<string, string> = {
  previous_turn: '上一轮',
  prev_turn: '上一轮',
  previous: '上一轮',
  selfcheck_answer: '自查对照答复',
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
    const bp = bpKey(r.bp ?? r.breakpoint ?? r.role)
    return { id: str(r.id) || `seg-${i}`, label: str(r.label) || BREAKPOINT_LABEL[bp], bp, startByte: start, endByte: Math.max(end, start) }
  })
}

// Older reports restart input offsets after the system segment. Keep the
// measured lengths and any gaps within each coordinate space.
export function cacheBands(segments: CacheSegment[]): CacheSegment[] {
  const bands: CacheSegment[] = []
  let shift = 0
  let cursor = 0
  for (const s of segments) {
    if (s.endByte <= s.startByte) continue
    if (s.startByte + shift < cursor) shift = cursor - s.startByte
    const startByte = s.startByte + shift
    cursor = s.endByte + shift
    const previous = bands.at(-1)
    if (previous?.bp === s.bp && previous.endByte === startByte) previous.endByte = cursor
    else bands.push({ id: s.id, bp: s.bp, label: BREAKPOINT_LABEL[s.bp], startByte, endByte: cursor })
  }
  return bands
}

function tone(v: unknown): CacheVerdictTone {
  const s = str(v)
  if (s === 'ok' || s === 'good') return 'good'
  return s === 'warn' || s === 'bad' ? s : 'neutral'
}

function windowLines(v: unknown): CacheDiffLine[] {
  if (typeof v === 'string') return v.split('\n').map((text) => ({ text }))
  return list(v).map((line) => {
    const { n, no, text, mark } = obj(line)
    const row: CacheDiffLine = { no: num(n, num(no)) || undefined, text: str(text) }
    if (Array.isArray(mark) && mark.length === 2) {
      // The service marks Unicode code points. JS string slices use UTF-16.
      const chars = Array.from(row.text)
      const index = (pos: unknown) => chars.slice(0, Math.max(0, num(pos))).join('').length
      row.mark = [index(mark[0]), index(mark[1])]
    }
    return row
  })
}

function confidenceNum(v: unknown): number {
  if (typeof v === 'number' && Number.isFinite(v)) return v
  const s = str(v).toLowerCase()
  if (s === 'certain' || s === 'high') return 1
  if (s === 'likely' || s === 'medium') return 0.65
  if (s === 'possible' || s === 'low') return 0.4
  return 0
}

function normalizeBreakpoints(v: unknown, commonPrefix: number): CacheBreakpoint[] {
  if (Array.isArray(v)) {
    return v.map((b, i) => {
      const x = obj(b)
      return {
        id: str(x.id) || str(x.key) || `bp-${i}`,
        label: str(x.label) || str(x.key),
        byte: num(x.byte, num(x.offset, num(x.end))),
        hit: Boolean(x.hit),
      }
    })
  }
  const bpObj = obj(v)
  const emitted = list(bpObj.emitted)
  const staticReusable = Boolean(bpObj.staticReusable)
  const historyReusable = Boolean(bpObj.historyReusable)
  if (emitted.length > 0) {
    return emitted.map((b, i) => {
      const x = obj(b)
      const role = str(x.role || x.key || x.id).toLowerCase()
      const byte = num(x.byte, num(x.offset, num(x.end)))
      const hit =
        typeof x.hit === 'boolean'
          ? x.hit
          : role === 'bp2' || role === 'static'
            ? staticReusable
            : role === 'bp3' || role === 'history'
              ? historyReusable
              : byte > 0 && byte <= commonPrefix
      return {
        id: str(x.id) || str(x.key) || `bp-${i}`,
        label: /^bp[123]$/.test(role) ? role.toUpperCase() : str(x.label) || str(x.key) || role.toUpperCase(),
        byte,
        hit,
      }
    })
  }
  const out: CacheBreakpoint[] = []
  const staticOff = num(bpObj.staticOffset)
  if (staticOff > 0) out.push({ id: 'bp2', label: 'BP2', byte: staticOff, hit: staticReusable })
  const historyOff = num(bpObj.historyOffset)
  if (historyOff > 0) out.push({ id: 'bp3', label: 'BP3', byte: historyOff, hit: historyReusable })
  return out
}

/** Tolerant reader: returns null only when the payload is clearly not a cache X-ray report. */
export function normalizeCacheXRay(raw: unknown): CacheXRayReport | null {
  const r = obj(raw)
  if (r.schema !== undefined && r.schema !== 'pcas.cache-xray/v1') return null
  const seg = obj(r.segments)
  const div = obj(r.divergence)
  const win = obj(div.window)
  const verdict = obj(r.verdict)
  const current = segments(seg.current)
  const inputStart = current.findIndex((s) => s.bp !== 'bp1')
  const systemEnd = current[inputStart - 1]?.endByte ?? 0
  // Legacy Go model_input coordinates (including the common prefix) exclude BP1.
  const legacy = inputStart > 0 && current[inputStart].startByte < systemEnd
  const offset = legacy && (div.target === 'model_input' || div.target === 'input' || !r.divergence)
    ? systemEnd - current[inputStart].startByte : 0
  const commonPrefixBytes = legacy && (div.target === 'instructions' || div.target === 'tools')
      ? num(div.byteOffset) : Math.max(0, num(r.commonPrefixBytes)) + (r.baseline ? offset : 0)
  const mismatch = r.rawMismatchByte
  return {
    schema: 'pcas.cache-xray/v1',
    status: str(r.status, 'ok'),
    baselineMode: str(r.baselineMode),
    current: callRef(r.current),
    baseline: callRef(r.baseline),
    candidates: list(r.candidates).map(callRef).filter((c): c is CacheCallRef => c !== null),
    segments: { current, baseline: segments(seg.baseline) },
    commonPrefixBytes,
    rawMismatchByte: typeof mismatch === 'number' && Number.isFinite(mismatch) ? mismatch + offset : null,
    toolsEqual: typeof r.toolsEqual === 'boolean' ? r.toolsEqual : null,
    instructionsEqual: typeof r.instructionsEqual === 'boolean' ? r.instructionsEqual : null,
    breakpoints: normalizeBreakpoints(r.breakpoints, commonPrefixBytes),
    divergence:
      r.divergence && typeof r.divergence === 'object'
        ? {
            byteOffset: num(div.byteOffset) + offset,
            charOffset: num(div.charOffset),
            target: str(div.target),
            segmentId: str(div.segmentId),
            segmentLabel: str(div.segmentLabel),
            line: num(div.line, 1),
            column: num(div.column, 1),
            sectionLine: num(div.sectionLine, 1),
            window: { prev: windowLines(win.prev), curr: windowLines(win.curr) },
          }
        : null,
    causes: list(r.causes).map((c) => {
      const x = obj(c)
      return { code: str(x.code), confidence: confidenceNum(x.confidence), label: str(x.label) || str(x.code), detail: str(x.detail), fixHint: str(x.fixHint) }
    }),
    verdict: {
      tone: tone(verdict.tone),
      hitRatio: num(verdict.hitRatio),
      savedUsd: num(verdict.savedUsd),
      wastedUsd: typeof verdict.wastedUsd === 'number' && Number.isFinite(verdict.wastedUsd) ? verdict.wastedUsd : null,
      deltaUsd: num(verdict.deltaUsd),
      text: str(verdict.text),
    },
    rounds: list(r.rounds).map((x, i) => {
      const y = obj(x)
      const cachedReadTokens = num(y.cachedReadTokens, num(y.cachedInputTokens))
      const cacheWriteTokens = num(y.cacheWriteTokens)
      return {
        round: num(y.round, num(y.index, i + 1)),
        label: str(y.label),
        cachedReadTokens,
        movingBreakpoint: typeof y.movingBreakpoint === 'boolean' ? y.movingBreakpoint : undefined,
        cacheWriteTokens,
        uncachedTokens: num(y.uncachedTokens, Math.max(0, num(y.inputTokens) - cachedReadTokens - cacheWriteTokens)),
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
