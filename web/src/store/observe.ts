import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { normalizeCacheXRay, type CacheXRayReport } from '../components/observe/cache/types'
import { civilDate } from '../domain/time'
import type { MemoryPolicySnapshot, MemoryPolicyUpdateInput } from '../domain/memoryPolicy'
import type { DeliveryOrder, OrdersResponse } from '../domain/team'
import type { BackgroundHealth, DayActivity, InputCoverage, ModelCallPayload, TidyDecisionItem, TidyDecisionKind, TidyDecisionsPage, UsageCall, UsageCallTrace, UsageCallsPage, UsageSummary } from '../domain/observe'
import { APIError, api } from './api'
import { readProblem } from './memories'

const DAY_PAGE_LIMIT = 500
const CALLS_PAGE_LIMIT = 50

export interface AsyncData<T> {
  phase: 'loading' | 'ready' | 'failed'
  data: T | null
  problem: string
  reload: () => void
}

export interface DayActivityState extends AsyncData<DayActivity> {
  more: 'idle' | 'loading' | 'failed'
  moreProblem: string
  loadMore: () => void
}

export function useDayActivity(date: string, enabled: boolean, hour: number | null = null): DayActivityState {
  const scopeKey = hour !== null && hour >= 0 ? `${date}:h${hour}` : date
  const [state, setState] = useState<{
    key: string
    phase: 'loading' | 'ready' | 'failed'
    data: DayActivity | null
    problem: string
    more: 'idle' | 'loading' | 'failed'
    moreProblem: string
  }>({ key: '', phase: 'loading', data: null, problem: '', more: 'idle', moreProblem: '' })
  const [tick, setTick] = useState(0)
  const loadingMore = useRef(false)

  const reload = useCallback(() => setTick((n) => n + 1), [])

  useEffect(() => {
    if (!enabled || !date) return
    let alive = true
    const hourQs = hour !== null && hour >= 0 ? `&hour=${hour}` : ''
    const path = `/v1/workspace/activity/day?date=${encodeURIComponent(date)}${hourQs}&limit=${DAY_PAGE_LIMIT}&offset=0`
    api<DayActivity>(path)
      .then((data) => {
        if (alive) setState({ key: scopeKey, phase: 'ready', data, problem: '', more: 'idle', moreProblem: '' })
      })
      .catch((e: unknown) => {
        if (alive) setState((prev) => ({ key: scopeKey, phase: 'failed', data: prev.key === scopeKey ? prev.data : null, problem: readProblem(e), more: 'idle', moreProblem: '' }))
      })
    return () => { alive = false }
  }, [date, enabled, hour, scopeKey, tick])

  const loadMore = useCallback(() => {
    const current = state.key === scopeKey ? state.data : null
    if (!current || current.omittedEvents <= 0 || loadingMore.current) return
    const offset = current.events.length
    loadingMore.current = true
    setState((prev) => (prev.key === scopeKey ? { ...prev, more: 'loading', moreProblem: '' } : prev))
    const hourQs = hour !== null && hour >= 0 ? `&hour=${hour}` : ''
    const path = `/v1/workspace/activity/day?date=${encodeURIComponent(date)}${hourQs}&limit=${DAY_PAGE_LIMIT}&offset=${offset}`
    api<DayActivity>(path)
      .then((page) => {
        setState((prev) => {
          if (prev.key !== scopeKey || !prev.data) return prev
          const seen = new Set(prev.data.events.map((e) => `${e.kind}:${e.eventId}`))
          const merged = [...prev.data.events, ...page.events.filter((e) => !seen.has(`${e.kind}:${e.eventId}`))]
          return {
            ...prev,
            data: { ...page, events: merged },
            more: 'idle',
            moreProblem: '',
          }
        })
      })
      .catch((e: unknown) => {
        setState((prev) => (prev.key === scopeKey ? { ...prev, more: 'failed', moreProblem: readProblem(e) } : prev))
      })
      .finally(() => { loadingMore.current = false })
  }, [date, hour, scopeKey, state.data, state.key])

  const current = state.key === scopeKey ? state : undefined
  return {
    phase: current ? current.phase : 'loading',
    data: current?.data ?? null,
    problem: current?.problem ?? '',
    more: current?.more ?? 'idle',
    moreProblem: current?.moreProblem ?? '',
    loadMore,
    reload,
  }
}

export interface UsageSummaryState extends AsyncData<UsageSummary> {
  from: string
  to: string
}

export function useUsageSummary(days: number, timezone: string, enabled: boolean): UsageSummaryState {
  const to = civilDate(0, timezone)
  const from = civilDate(-(days - 1), timezone)
  const key = `${from}:${to}`
  const [state, setState] = useState<{ key: string; phase: 'loading' | 'ready' | 'failed'; data: UsageSummary | null; problem: string }>({
    key: '',
    phase: 'loading',
    data: null,
    problem: '',
  })
  const [tick, setTick] = useState(0)
  const reload = useCallback(() => setTick((n) => n + 1), [])

  useEffect(() => {
    if (!enabled) return
    let alive = true
    api<UsageSummary>(`/v1/workspace/usage?from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}`)
      .then((data) => {
        if (alive) setState({ key, phase: 'ready', data, problem: '' })
      })
      .catch((e: unknown) => {
        if (alive) setState({ key, phase: 'failed', data: null, problem: readProblem(e) })
      })
    return () => { alive = false }
  }, [enabled, from, to, key, tick])

  const current = state.key === key ? state : undefined
  return {
    from,
    to,
    phase: current ? current.phase : 'loading',
    data: current?.data ?? null,
    problem: current?.problem ?? '',
    reload,
  }
}

export interface UsageCallLookupState extends AsyncData<UsageCall> {
  notFound: boolean
}

export function useUsageCallById(callId: string, enabled: boolean): UsageCallLookupState {
  const [state, setState] = useState<{ key: string; phase: 'loading' | 'ready' | 'failed'; data: UsageCall | null; notFound: boolean; problem: string }>({
    key: '',
    phase: 'loading',
    data: null,
    notFound: false,
    problem: '',
  })
  const [tick, setTick] = useState(0)
  const reload = useCallback(() => setTick((n) => n + 1), [])

  useEffect(() => {
    if (!enabled || !callId) return
    let alive = true
    api<UsageCall>(`/v1/workspace/usage/calls/${encodeURIComponent(callId)}`)
      .then((data) => {
        if (alive) setState({ key: callId, phase: 'ready', data, notFound: false, problem: '' })
      })
      .catch((e: unknown) => {
        if (!alive) return
        const isNotFound = e instanceof APIError && (e.status === 404 || e.status === 400)
        setState({ key: callId, phase: 'failed', data: null, notFound: isNotFound, problem: readProblem(e) })
      })
    return () => { alive = false }
  }, [callId, enabled, tick])

  const current = state.key === callId ? state : undefined
  return {
    phase: current ? current.phase : 'loading',
    data: current?.data ?? null,
    notFound: current?.notFound ?? false,
    problem: current?.problem ?? '',
    reload,
  }
}

export interface UsageCallsState {
  phase: 'loading' | 'ready' | 'failed'
  items: UsageCall[]
  hasMore: boolean
  problem: string
  more: 'idle' | 'loading' | 'failed'
  moreProblem: string
  loadMore: () => void
  reload: () => void
}

export function useUsageCalls(enabled: boolean): UsageCallsState {
  const [state, setState] = useState<{
    loaded: boolean
    phase: 'loading' | 'ready' | 'failed'
    items: UsageCall[]
    next: string
    problem: string
    more: 'idle' | 'loading' | 'failed'
    moreProblem: string
  }>({ loaded: false, phase: 'loading', items: [], next: '', problem: '', more: 'idle', moreProblem: '' })
  const [tick, setTick] = useState(0)
  const loadingMore = useRef(false)
  const reload = useCallback(() => setTick((n) => n + 1), [])

  useEffect(() => {
    if (!enabled) return
    let alive = true
    api<UsageCallsPage>(`/v1/workspace/usage/calls?limit=${CALLS_PAGE_LIMIT}`)
      .then((page) => {
        if (alive) setState({ loaded: true, phase: 'ready', items: page.items ?? [], next: page.next ?? '', problem: '', more: 'idle', moreProblem: '' })
      })
      .catch((e: unknown) => {
        if (alive) setState((prev) => ({ ...prev, loaded: true, phase: 'failed', problem: readProblem(e), more: 'idle', moreProblem: '' }))
      })
    return () => { alive = false }
  }, [enabled, tick])

  const loadMore = useCallback(() => {
    if (!state.next || loadingMore.current) return
    loadingMore.current = true
    setState((prev) => ({ ...prev, more: 'loading', moreProblem: '' }))
    api<UsageCallsPage>(`/v1/workspace/usage/calls?limit=${CALLS_PAGE_LIMIT}&before=${encodeURIComponent(state.next)}`)
      .then((page) => {
        setState((prev) => {
          const seen = new Set(prev.items.map((item) => item.id))
          return {
            ...prev,
            items: [...prev.items, ...(page.items ?? []).filter((item) => !seen.has(item.id))],
            next: page.next ?? '',
            more: 'idle',
            moreProblem: '',
          }
        })
      })
      .catch((e: unknown) => {
        setState((prev) => ({ ...prev, more: 'failed', moreProblem: readProblem(e) }))
      })
      .finally(() => { loadingMore.current = false })
  }, [state.next])

  return {
    phase: state.loaded ? state.phase : 'loading',
    items: state.items,
    hasMore: Boolean(state.next),
    problem: state.problem,
    more: state.more,
    moreProblem: state.moreProblem,
    loadMore,
    reload,
  }
}

export function useBackgroundHealth(enabled: boolean): AsyncData<BackgroundHealth> {
  const [state, setState] = useState<{ loaded: boolean; phase: 'loading' | 'ready' | 'failed'; data: BackgroundHealth | null; problem: string }>({
    loaded: false,
    phase: 'loading',
    data: null,
    problem: '',
  })
  const [tick, setTick] = useState(0)
  const reload = useCallback(() => setTick((n) => n + 1), [])

  useEffect(() => {
    if (!enabled) return
    let alive = true
    api<BackgroundHealth>('/v1/workspace/background')
      .then((data) => {
        if (alive) setState({ loaded: true, phase: 'ready', data, problem: '' })
      })
      .catch((e: unknown) => {
        if (alive) setState({ loaded: true, phase: 'failed', data: null, problem: readProblem(e) })
      })
    return () => { alive = false }
  }, [enabled, tick])

  return {
    phase: state.loaded ? state.phase : 'loading',
    data: state.data,
    problem: state.problem,
    reload,
  }
}

export function useUsageCallsByRun(runId: string, enabled: boolean): AsyncData<UsageCall[]> {
  const [state, setState] = useState<{ key: string; phase: 'loading' | 'ready' | 'failed'; data: UsageCall[] | null; problem: string }>({
    key: '',
    phase: 'loading',
    data: null,
    problem: '',
  })
  const [tick, setTick] = useState(0)
  const reload = useCallback(() => setTick((n) => n + 1), [])

  useEffect(() => {
    if (!enabled || !runId) return
    let alive = true
    api<UsageCallsPage>(`/v1/workspace/usage/calls?runId=${encodeURIComponent(runId)}`)
      .then((page) => {
        if (alive) setState({ key: runId, phase: 'ready', data: page.items ?? [], problem: '' })
      })
      .catch((e: unknown) => {
        if (alive) setState({ key: runId, phase: 'failed', data: null, problem: readProblem(e) })
      })
    return () => { alive = false }
  }, [enabled, runId, tick])

  const current = state.key === runId ? state : undefined
  return {
    phase: current ? current.phase : 'loading',
    data: current?.data ?? null,
    problem: current?.problem ?? '',
    reload,
  }
}

export function useUsageCallTrace(callId: string, enabled: boolean): AsyncData<UsageCallTrace> {
  const [state, setState] = useState<{ key: string; phase: 'loading' | 'ready' | 'failed'; data: UsageCallTrace | null; problem: string }>({
    key: '',
    phase: 'loading',
    data: null,
    problem: '',
  })
  const [tick, setTick] = useState(0)
  const reload = useCallback(() => setTick((n) => n + 1), [])

  useEffect(() => {
    if (!enabled || !callId) return
    let alive = true
    api<UsageCallTrace>(`/v1/workspace/usage/calls/${encodeURIComponent(callId)}/trace`)
      .then((data) => {
        if (alive) setState({ key: callId, phase: 'ready', data, problem: '' })
      })
      .catch((e: unknown) => {
        if (alive) setState({ key: callId, phase: 'failed', data: null, problem: readProblem(e) })
      })
    return () => { alive = false }
  }, [callId, enabled, tick])

  const current = state.key === callId ? state : undefined
  return {
    phase: current ? current.phase : 'loading',
    data: current?.data ?? null,
    problem: current?.problem ?? '',
    reload,
  }
}

export interface TidyDecisionsState {
  phase: 'loading' | 'ready' | 'failed'
  counts: TidyDecisionsPage['counts'] | null
  items: TidyDecisionItem[]
  total: number
  hasMore: boolean
  problem: string
  more: 'idle' | 'loading' | 'failed'
  moreProblem: string
  loadMore: () => void
  reload: () => void
}

const TIDY_PAGE_SIZE = 40

export function useTidyDecisions(decision: TidyDecisionKind | 'all', enabled: boolean): TidyDecisionsState {
  const filter = decision === 'all' ? '' : decision
  const [state, setState] = useState<{
    key: string
    phase: 'loading' | 'ready' | 'failed'
    counts: TidyDecisionsPage['counts'] | null
    items: TidyDecisionItem[]
    total: number
    hasMore: boolean
    problem: string
    more: 'idle' | 'loading' | 'failed'
    moreProblem: string
  }>({ key: '', phase: 'loading', counts: null, items: [], total: 0, hasMore: false, problem: '', more: 'idle', moreProblem: '' })
  const [tick, setTick] = useState(0)
  const loadingMore = useRef(false)
  const reload = useCallback(() => setTick((n) => n + 1), [])

  useEffect(() => {
    if (!enabled) return
    let alive = true
    const qs = filter ? `?decision=${encodeURIComponent(filter)}&limit=${TIDY_PAGE_SIZE}&offset=0` : `?limit=${TIDY_PAGE_SIZE}&offset=0`
    api<TidyDecisionsPage>(`/v1/workspace/tidy-decisions${qs}`)
      .then((page) => {
        if (alive) {
          setState({
            key: filter,
            phase: 'ready',
            counts: page.counts,
            items: page.items ?? [],
            total: page.total ?? 0,
            hasMore: Boolean(page.hasMore),
            problem: '',
            more: 'idle',
            moreProblem: '',
          })
        }
      })
      .catch((e: unknown) => {
        if (alive) {
          setState((prev) => ({
            ...prev,
            key: filter,
            phase: 'failed',
            problem: readProblem(e),
            more: 'idle',
            moreProblem: '',
          }))
        }
      })
    return () => { alive = false }
  }, [enabled, filter, tick])

  const loadMore = useCallback(() => {
    if (state.key !== filter || !state.hasMore || loadingMore.current) return
    loadingMore.current = true
    const offset = state.items.length
    setState((prev) => (prev.key === filter ? { ...prev, more: 'loading', moreProblem: '' } : prev))
    const qs = filter ? `?decision=${encodeURIComponent(filter)}&limit=${TIDY_PAGE_SIZE}&offset=${offset}` : `?limit=${TIDY_PAGE_SIZE}&offset=${offset}`
    api<TidyDecisionsPage>(`/v1/workspace/tidy-decisions${qs}`)
      .then((page) => {
        setState((prev) => {
          if (prev.key !== filter) return prev
          const seen = new Set(prev.items.map((x) => x.id))
          return {
            ...prev,
            counts: page.counts,
            items: [...prev.items, ...(page.items ?? []).filter((x) => !seen.has(x.id))],
            total: page.total ?? prev.total,
            hasMore: Boolean(page.hasMore),
            more: 'idle',
            moreProblem: '',
          }
        })
      })
      .catch((e: unknown) => {
        setState((prev) => (prev.key === filter ? { ...prev, more: 'failed', moreProblem: readProblem(e) } : prev))
      })
      .finally(() => { loadingMore.current = false })
  }, [filter, state.hasMore, state.items.length, state.key])

  const current = state.key === filter ? state : undefined
  return {
    phase: current ? current.phase : 'loading',
    counts: current?.counts ?? null,
    items: current?.items ?? [],
    total: current?.total ?? 0,
    hasMore: current?.hasMore ?? false,
    problem: current?.problem ?? '',
    more: current?.more ?? 'idle',
    moreProblem: current?.moreProblem ?? '',
    loadMore,
    reload,
  }
}

export function useInputCoverage(enabled: boolean): AsyncData<InputCoverage> {
  const [state, setState] = useState<{ loaded: boolean; phase: 'loading' | 'ready' | 'failed'; data: InputCoverage | null; problem: string }>({
    loaded: false,
    phase: 'loading',
    data: null,
    problem: '',
  })
  const [tick, setTick] = useState(0)
  const reload = useCallback(() => setTick((n) => n + 1), [])

  useEffect(() => {
    if (!enabled) return
    let alive = true
    api<InputCoverage>('/v1/workspace/input-coverage')
      .then((data) => {
        if (alive) setState({ loaded: true, phase: 'ready', data, problem: '' })
      })
      .catch((e: unknown) => {
        if (alive) setState({ loaded: true, phase: 'failed', data: null, problem: readProblem(e) })
      })
    return () => { alive = false }
  }, [enabled, tick])

  return {
    phase: state.loaded ? state.phase : 'loading',
    data: state.data,
    problem: state.problem,
    reload,
  }
}

export function useModelCallPayload(callId: string | null): AsyncData<ModelCallPayload> {
  const [state, setState] = useState<{ key: string; phase: 'loading' | 'ready' | 'failed'; data: ModelCallPayload | null; problem: string }>({
    key: '',
    phase: 'loading',
    data: null,
    problem: '',
  })
  const [tick, setTick] = useState(0)
  const reload = useCallback(() => setTick((n) => n + 1), [])

  useEffect(() => {
    if (!callId) return
    let alive = true
    api<ModelCallPayload>(`/v1/workspace/model-calls/${encodeURIComponent(callId)}/payload`)
      .then((data) => {
        if (alive) setState({ key: callId, phase: 'ready', data, problem: '' })
      })
      .catch((e: unknown) => {
        if (alive) setState({ key: callId, phase: 'failed', data: null, problem: readProblem(e) })
      })
    return () => { alive = false }
  }, [callId, tick])

  const current = callId && state.key === callId ? state : undefined
  return {
    phase: current ? current.phase : 'loading',
    data: current?.data ?? null,
    problem: current?.problem ?? '',
    reload,
  }
}

/** A read that may not exist yet on older servers: 404 is a quiet "no data", not an error. */
export interface OptionalData<T> extends AsyncData<T> {
  notFound: boolean
}

function useOptionalRead<T>(path: string | null): OptionalData<T> {
  const [state, setState] = useState<{ key: string; phase: 'loading' | 'ready' | 'failed'; data: T | null; problem: string; notFound: boolean }>({
    key: '',
    phase: 'loading',
    data: null,
    problem: '',
    notFound: false,
  })
  const [tick, setTick] = useState(0)
  const reload = useCallback(() => setTick((n) => n + 1), [])

  useEffect(() => {
    if (!path) return
    let alive = true
    api<T>(path)
      .then((data) => {
        if (alive) setState({ key: path, phase: 'ready', data, problem: '', notFound: false })
      })
      .catch((e: unknown) => {
        if (!alive) return
        const notFound = e instanceof APIError && (e.status === 404 || e.status === 405 || e.status === 501)
        setState({ key: path, phase: 'failed', data: null, problem: notFound ? '' : readProblem(e), notFound })
      })
    return () => { alive = false }
  }, [path, tick])

  const current = path && state.key === path ? state : undefined
  return {
    phase: path ? (current ? current.phase : 'loading') : 'failed',
    data: current?.data ?? null,
    problem: current?.problem ?? '',
    notFound: path ? (current?.notFound ?? false) : true,
    reload,
  }
}

/** Precision prompt-cache breakpoint X-ray for one model call, optionally against a chosen baseline call. */
export function useModelCallCacheXRay(callId: string | null, compareTo?: string | null): OptionalData<CacheXRayReport> {
  const path = callId
    ? `/v1/workspace/model-calls/${callId}/cache-xray${compareTo ? '?compareTo=' + encodeURIComponent(compareTo) : ''}`
    : null
  const raw = useOptionalRead<unknown>(path)
  const data = useMemo(() => (raw.data === null ? null : normalizeCacheXRay(raw.data)), [raw.data])
  if (raw.phase === 'ready' && raw.data === null) return { ...raw, data: null, notFound: true }
  const malformed = raw.phase === 'ready' && data === null
  return {
    ...raw,
    phase: malformed ? 'failed' : raw.phase,
    data,
    problem: malformed ? '缓存 X 光数据格式无法识别。' : raw.problem,
  }
}

/** Slow-motion replay bundle (`coyume.replay/v1`) for one usage record; validated by the replay pane. */
export function useUsageCallReplay(usageId: string | null): OptionalData<unknown> {
  return useOptionalRead<unknown>(usageId ? `/v1/workspace/usage/calls/${usageId}/replay?graph=1` : null)
}

export function useRecentOrders(enabled: boolean, revision = 0): AsyncData<DeliveryOrder[]> {
  const [state, setState] = useState<{ loaded: boolean; phase: 'loading' | 'ready' | 'failed'; data: DeliveryOrder[]; problem: string }>({
    loaded: false,
    phase: 'loading',
    data: [],
    problem: '',
  })
  const [tick, setTick] = useState(0)
  const reload = useCallback(() => setTick((n) => n + 1), [])

  useEffect(() => {
    if (!enabled) return
    let alive = true
    api<OrdersResponse>('/v1/workspace/orders?limit=60')
      .then((res) => {
        if (alive) setState({ loaded: true, phase: 'ready', data: Array.isArray(res?.orders) ? res.orders : [], problem: '' })
      })
      .catch((e: unknown) => {
        if (alive) setState((prev) => ({ ...prev, loaded: true, phase: 'failed', problem: readProblem(e) }))
      })
    return () => { alive = false }
  }, [enabled, revision, tick])

  return {
    phase: state.loaded ? state.phase : 'loading',
    data: state.data,
    problem: state.problem,
    reload,
  }
}

export interface MemoryPolicyState extends AsyncData<MemoryPolicySnapshot> {
  saving: boolean
  saveError: string
  save: (input: MemoryPolicyUpdateInput) => Promise<boolean>
}

export function useMemoryPolicy(enabled: boolean): MemoryPolicyState {
  const [state, setState] = useState<{
    loaded: boolean
    phase: 'loading' | 'ready' | 'failed'
    data: MemoryPolicySnapshot | null
    problem: string
  }>({ loaded: false, phase: 'loading', data: null, problem: '' })
  const [saving, setSaving] = useState(false)
  const [saveError, setSaveError] = useState('')
  const [tick, setTick] = useState(0)
  const reload = useCallback(() => setTick((n) => n + 1), [])

  useEffect(() => {
    if (!enabled) return
    let alive = true
    api<MemoryPolicySnapshot>('/v1/workspace/memory-policy')
      .then((data) => {
        if (alive) setState({ loaded: true, phase: 'ready', data, problem: '' })
      })
      .catch((e: unknown) => {
        if (alive) setState({ loaded: true, phase: 'failed', data: null, problem: readProblem(e) })
      })
    return () => { alive = false }
  }, [enabled, tick])

  const save = useCallback(async (input: MemoryPolicyUpdateInput) => {
    setSaving(true)
    setSaveError('')
    try {
      const updated = await api<MemoryPolicySnapshot>('/v1/workspace/memory-policy', input, 'PUT')
      setState({ loaded: true, phase: 'ready', data: updated, problem: '' })
      return true
    } catch (e: unknown) {
      setSaveError(readProblem(e))
      return false
    } finally {
      setSaving(false)
    }
  }, [])

  return {
    phase: state.loaded ? state.phase : 'loading',
    data: state.data,
    problem: state.problem,
    saving,
    saveError,
    save,
    reload,
  }
}
