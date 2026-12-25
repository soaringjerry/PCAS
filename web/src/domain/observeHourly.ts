import {
  failedCallReasonKeys,
  functionLabel,
  isEmbeddingFunction,
  isEventDeferred,
  isEventProblem,
  isRedundantStageFailure,
  type ActivityEvent,
  type DayActivity,
} from './observe'

export type DayPeriod = '晚上' | '下午' | '上午' | '凌晨'

export interface HourlyBackgroundBand {
  hour: number
  clockLabel: string
  period: DayPeriod
  sortAt: number
  workCount: number
  cost: number
  cacheSavings: number
  failures: number
  deferrals: number
  topFunctions: Array<{ label: string; count: number; cost: number }>
  events: ActivityEvent[]
  primaryCallId: string | null
  primaryUsageId: string | null
}

const INTERACTIVE_FUNCTIONS = new Set([
  'secretary',
  'desk',
  'deputy',
  'selfcheck',
  'specialist',
  'reader',
  'revise',
])

export function isInteractiveFunction(fn: string): boolean {
  const base = (fn || '').split(':')[0]
  return INTERACTIVE_FUNCTIONS.has(base)
}

export function isInteractiveEvent(ev: ActivityEvent): boolean {
  return isInteractiveFunction(ev.function) || ev.kind === 'run'
}

export function dayPeriodOfHour(clockHour: number): DayPeriod {
  if (clockHour >= 18) return '晚上'
  if (clockHour >= 12) return '下午'
  if (clockHour >= 6) return '上午'
  return '凌晨'
}

export function clockHourInTz(iso: string, tz: string): number {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return 0
  try {
    const h = Number(
      new Intl.DateTimeFormat('en-GB', {
        timeZone: tz || 'UTC',
        hour: '2-digit',
        hourCycle: 'h23',
      }).format(d),
    )
    return Number.isFinite(h) ? h : 0
  } catch {
    return d.getUTCHours()
  }
}

export function periodOfTimestamp(iso: string, tz: string): DayPeriod {
  return dayPeriodOfHour(clockHourInTz(iso, tz))
}

/** Counts background work items (calls + unlinked usage + actions) without double-counting stage receipts. */
export function countBackgroundWork(day: DayActivity | null | undefined, events: ActivityEvent[]): number {
  if (Array.isArray(day?.hourly) && day.hourly.length > 0) {
    let total = 0
    for (const row of day.hourly) {
      if (isInteractiveFunction(row.function) || row.kind === 'run' || row.kind === 'decision') continue
      if (row.kind === 'call' || row.kind === 'usage' || row.kind === 'action') {
        total += row.count
      }
    }
    return total
  }
  let total = 0
  for (const ev of events) {
    if (isInteractiveEvent(ev) || ev.kind === 'decision' || ev.kind === 'stage' || ev.kind === 'undo') continue
    total++
  }
  return total
}

/** Builds clean one-line-per-hour background rhythm bands so a 4,600-event day stays ~15 calm rows.
 *  Uses authoritative server-side `day.hourly` when available and falls back to client-side bucketing. */
export function buildHourlyBackgroundBands({
  day,
  events,
  timezone,
}: {
  day: DayActivity | null | undefined
  events: ActivityEvent[]
  timezone: string
}): HourlyBackgroundBand[] {
  const tz = day?.timezone || timezone || 'UTC'
  const dayStartMs = day?.dayStart ? Date.parse(day.dayStart) : Number.NaN

  const hourIndexOf = (iso: string): number => {
    if (Number.isFinite(dayStartMs)) {
      const ts = Date.parse(iso)
      if (Number.isFinite(ts) && ts >= dayStartMs) {
        return Math.floor((ts - dayStartMs) / 3_600_000)
      }
    }
    return clockHourInTz(iso, tz)
  }

  const labelOfHour = (h: number): { clockLabel: string; period: DayPeriod; sortAt: number } => {
    if (Number.isFinite(dayStartMs)) {
      const ms = dayStartMs + h * 3_600_000
      const ch = clockHourInTz(new Date(ms).toISOString(), tz)
      return {
        clockLabel: `${String(ch).padStart(2, '0')}:00`,
        period: dayPeriodOfHour(ch),
        sortAt: ms + 3_599_000,
      }
    }
    const ch = Math.max(0, Math.min(23, h))
    const baseDay = day?.date ? Date.parse(`${day.date}T00:00:00Z`) : Date.now()
    return {
      clockLabel: `${String(ch).padStart(2, '0')}:00`,
      period: dayPeriodOfHour(ch),
      sortAt: (Number.isFinite(baseDay) ? baseDay : 0) + ch * 3_600_000 + 3_599_000,
    }
  }

  const eventsByHour = new Map<number, ActivityEvent[]>()
  for (const ev of events) {
    if (isInteractiveEvent(ev) || ev.kind === 'decision') continue
    if (ev.kind === 'stage' && ev.outcome === 'overflow') continue
    const h = hourIndexOf(ev.at)
    const arr = eventsByHour.get(h)
    if (arr) arr.push(ev)
    else eventsByHour.set(h, [ev])
  }

  const map = new Map<
    number,
    {
      workCount: number
      stageCount: number
      cost: number
      cacheSavings: number
      failures: number
      deferrals: number
      fnMap: Map<string, { count: number; cost: number }>
    }
  >()

  const getBucket = (h: number) => {
    let b = map.get(h)
    if (!b) {
      b = { workCount: 0, stageCount: 0, cost: 0, cacheSavings: 0, failures: 0, deferrals: 0, fnMap: new Map() }
      map.set(h, b)
    }
    return b
  }

  if (Array.isArray(day?.hourly) && day.hourly.length > 0) {
    for (const row of day.hourly) {
      if (isInteractiveFunction(row.function) || row.kind === 'run' || row.kind === 'decision') continue
      const b = getBucket(row.hour)
      b.cost += row.cost || 0
      b.cacheSavings += row.cacheSavings || 0
      b.failures += row.failures || 0
      b.deferrals += row.deferrals || 0
      if (row.kind === 'call' || row.kind === 'usage' || row.kind === 'action') {
        b.workCount += row.count
        const lbl = isEmbeddingFunction(row.function) ? '向量索引' : functionLabel(row.function)
        const prev = b.fnMap.get(lbl) ?? { count: 0, cost: 0 }
        prev.count += row.count
        prev.cost += row.cost || 0
        b.fnMap.set(lbl, prev)
      } else if (row.kind === 'stage') {
        b.stageCount += row.count
      }
    }
  } else {
    const failedCallKeys = failedCallReasonKeys(events)
    for (const [h, evs] of eventsByHour.entries()) {
      const b = getBucket(h)
      for (const ev of evs) {
        if (ev.costKnown && ev.cost !== null) b.cost += ev.cost
        b.cacheSavings += ev.evidence.cacheSavings ?? 0
        if (isEventProblem(ev) && !isRedundantStageFailure(ev, failedCallKeys)) b.failures++
        if (isEventDeferred(ev)) b.deferrals++
        if (ev.kind === 'call' || ev.kind === 'usage' || ev.kind === 'action') {
          b.workCount++
          const lbl = isEmbeddingFunction(ev.function) ? '向量索引' : functionLabel(ev.function)
          const prev = b.fnMap.get(lbl) ?? { count: 0, cost: 0 }
          prev.count++
          prev.cost += ev.costKnown && ev.cost !== null ? ev.cost : 0
          b.fnMap.set(lbl, prev)
        } else if (ev.kind === 'stage') {
          b.stageCount += ev.evidence.count ?? 1
        }
      }
    }
  }

  const bands: HourlyBackgroundBand[] = []
  for (const [h, b] of map.entries()) {
    const evs = (eventsByHour.get(h) ?? []).sort((a, b2) => Date.parse(b2.at) - Date.parse(a.at))
    const workCount = b.workCount > 0 ? b.workCount : b.stageCount
    if (workCount === 0 && b.failures === 0 && b.deferrals === 0 && evs.length === 0) continue

    if (b.fnMap.size === 0 && evs.length > 0) {
      for (const ev of evs) {
        const lbl = functionLabel(ev.function)
        const prev = b.fnMap.get(lbl) ?? { count: 0, cost: 0 }
        prev.count += ev.evidence.count ?? 1
        b.fnMap.set(lbl, prev)
      }
    }

    const topFunctions = [...b.fnMap.entries()]
      .map(([label, v]) => ({ label, count: v.count, cost: v.cost }))
      .sort((x, y) => y.cost - x.cost || y.count - x.count)
    const primaryCall =
      evs.find((e) => e.kind === 'call' && !isEmbeddingFunction(e.function) && e.evidence.hasPayload) ??
      evs.find((e) => e.kind === 'call' && !isEmbeddingFunction(e.function)) ??
      evs.find((e) => e.kind === 'call' || e.kind === 'usage') ??
      null
    const meta = labelOfHour(h)
    const latestEvTs = evs[0] ? Date.parse(evs[0].at) : Number.NaN
    bands.push({
      hour: h,
      clockLabel: meta.clockLabel,
      period: meta.period,
      sortAt: Number.isFinite(latestEvTs) ? latestEvTs : meta.sortAt,
      workCount,
      cost: b.cost,
      cacheSavings: b.cacheSavings,
      failures: b.failures,
      deferrals: b.deferrals,
      topFunctions,
      events: evs,
      primaryCallId: primaryCall?.kind === 'call' ? primaryCall.eventId : null,
      primaryUsageId: primaryCall?.evidence.usageId ?? (primaryCall?.kind === 'usage' ? primaryCall.eventId : null),
    })
  }
  return bands.sort((a, b) => b.hour - a.hour)
}
