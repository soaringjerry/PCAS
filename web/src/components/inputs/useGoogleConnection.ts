import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'
import type {
  ChannelSourcePage,
  GmailBackfillOptions,
  GmailSyncProgress,
  GoogleAccountSummary,
  GoogleCalendarInfo,
  GoogleStatusView,
  GoogleSyncResponse,
} from '../../domain/inputs'
import { api } from '../../store/api'
import { useToast } from '../../store/toast'

export const GMAIL_QUERY_PRESETS: { label: string; query: string }[] = [
  { label: '近 30 天重要', query: 'newer_than:30d -in:spam -in:trash' },
  { label: '近 90 天重要', query: 'newer_than:90d -in:spam -in:trash' },
  { label: '近 1 年收件箱', query: 'in:inbox newer_than:365d -in:spam -in:trash' },
  { label: '全部收件箱', query: 'in:inbox' },
  { label: '仅未读', query: 'is:unread' },
  { label: '课程与作业', query: '(assignment OR homework OR deadline OR syllabus OR 作业 OR 论文) newer_than:180d' },
  { label: '含已发送', query: '(in:inbox OR in:sent) newer_than:90d -in:spam -in:trash' },
]

export const MAX_RESULT_OPTIONS = [
  { value: '50', label: '每次最多 50 封' },
  { value: '100', label: '每次最多 100 封（推荐）' },
  { value: '200', label: '每次最多 200 封' },
  { value: '500', label: '每次最多 500 封' },
  { value: '1000', label: '每次最多 1000 封（深度全量）' },
]

export const INTERVAL_OPTIONS = [
  { value: '15', label: '每 15 分钟' },
  { value: '30', label: '每 30 分钟' },
  { value: '60', label: '每 1 小时' },
  { value: '360', label: '每 6 小时' },
]

export const EMAIL_STATUS_FILTERS: { value: string; label: string }[] = [
  { value: '', label: '全部' },
  { value: 'extracted', label: '已提炼记忆' },
  { value: 'done', label: '已完成' },
  { value: 'processing', label: '处理中' },
  { value: 'failed', label: '异常' },
]

/** Shared Google OAuth, Gmail sync, progress polling, multi-calendar & inbox hook. */
export function useGoogleConnection(onSynced?: () => void) {
  const toast = useToast()
  const [params, setParams] = useSearchParams()

  const [google, setGoogle] = useState<GoogleStatusView | null>(null)
  const [loading, setLoading] = useState(true)
  const [gClientId, setGClientId] = useState('')
  const [gClientSecret, setGClientSecret] = useState('')
  const [gQuery, setGQuery] = useState(GMAIL_QUERY_PRESETS[0].query)
  const gQueryDirty = useRef(false)
  const [gMaxResults, setGMaxResults] = useState('100')
  const [gAutoSync, setGAutoSync] = useState(true)
  const [gSyncInterval, setGSyncInterval] = useState('15')
  const [gSyncAttachments, setGSyncAttachments] = useState(true)
  const [gSyncCal, setGSyncCal] = useState(false)
  const [gAutoStudio, setGAutoStudio] = useState(true)
  const [gBusy, setGBusy] = useState(false)
  const [gSyncSummary, setGSyncSummary] = useState('')
  const [gSyncNextToken, setGSyncNextToken] = useState('')
  const [gSyncAccount, setGSyncAccount] = useState('')
  const [gSyncGaps, setGSyncGaps] = useState<string[]>([])
  const [gProgress, setGProgress] = useState<GmailSyncProgress | null>(null)

  const [gCalendars, setGCalendars] = useState<GoogleCalendarInfo[] | null>(null)
  const [gCalLoading, setGCalLoading] = useState(false)
  const [gSelectedCalIds, setGSelectedCalIds] = useState<string[]>([])

  const [gmailPage, setGmailPage] = useState<ChannelSourcePage>({
    total: 0,
    extractedCount: 0,
    processingCount: 0,
    failedCount: 0,
    items: [],
  })
  const [gmailLoading, setGmailLoading] = useState(false)
  const [gmailLoadingMore, setGmailLoadingMore] = useState(false)
  const [gmailSearch, setGmailSearch] = useState('')
  const [gmailStatusFilter, setGmailStatusFilter] = useState('')
  const [gmailAccountFilter, setGmailAccountFilter] = useState('')

  const applyGoogleStatus = useCallback((gv: GoogleStatusView) => {
    setGoogle(gv)
    if (!gQueryDirty.current && gv.gmailQuery) setGQuery(gv.gmailQuery)
    if (gv.maxResults) setGMaxResults(String(gv.maxResults))
    if (gv.autoSync !== undefined) setGAutoSync(Boolean(gv.autoSync))
    if (gv.syncIntervalMinutes) setGSyncInterval(String(gv.syncIntervalMinutes))
    if (gv.syncAttachments !== undefined) setGSyncAttachments(Boolean(gv.syncAttachments))
    setGSyncCal(Boolean(gv.syncCalendar))
    setGAutoStudio(Boolean(gv.autoCreateStudio))
    if (Array.isArray(gv.calendarIds)) setGSelectedCalIds(gv.calendarIds)
  }, [])

  const loadGmailMessages = useCallback(
    async (opts?: { append?: boolean; cursor?: string; q?: string; status?: string; account?: string }) => {
      const append = Boolean(opts?.append)
      if (append) setGmailLoadingMore(true)
      else setGmailLoading(true)
      try {
        const sp = new URLSearchParams()
        sp.set('limit', '20')
        const qVal = opts?.q !== undefined ? opts.q : gmailSearch
        const sVal = opts?.status !== undefined ? opts.status : gmailStatusFilter
        const aVal = opts?.account !== undefined ? opts.account : gmailAccountFilter
        if (qVal.trim()) sp.set('q', qVal.trim())
        if (sVal) sp.set('status', sVal)
        if (aVal) sp.set('account', aVal)
        if (opts?.cursor) sp.set('cursor', opts.cursor)
        const res = await api<ChannelSourcePage>(`/v1/connectors/google/messages?${sp.toString()}`)
        setGmailPage((prev) => ({
          total: res.total ?? 0,
          extractedCount: res.extractedCount ?? 0,
          processingCount: res.processingCount ?? 0,
          failedCount: res.failedCount ?? 0,
          items: append ? [...prev.items, ...(res.items ?? [])] : (res.items ?? []),
          next: res.next ?? '',
        }))
      } catch {
        // Keep existing state on lightweight mocks.
      } finally {
        setGmailLoading(false)
        setGmailLoadingMore(false)
      }
    },
    [gmailSearch, gmailStatusFilter, gmailAccountFilter],
  )

  const reloadStatus = useCallback(async () => {
    try {
      const gv = await api<GoogleStatusView>('/v1/connectors/google/status')
      if (gv) {
        applyGoogleStatus(gv)
        if (gv.connected) void loadGmailMessages()
      }
    } catch {
      // Handled gracefully by card empty state.
    } finally {
      setLoading(false)
    }
  }, [applyGoogleStatus, loadGmailMessages])

  useEffect(() => {
    let alive = true
    api<GoogleStatusView>('/v1/connectors/google/status')
      .then((gv) => {
        if (!alive || !gv) return
        applyGoogleStatus(gv)
        if (gv.connected) {
          void api<ChannelSourcePage>('/v1/connectors/google/messages?limit=20')
            .then((res) => {
              if (!alive) return
              setGmailPage({
                total: res.total ?? 0,
                extractedCount: res.extractedCount ?? 0,
                processingCount: res.processingCount ?? 0,
                failedCount: res.failedCount ?? 0,
                items: res.items ?? [],
                next: res.next ?? '',
              })
            })
            .catch(() => undefined)
        }
      })
      .catch(() => undefined)
      .finally(() => {
        if (alive) setLoading(false)
      })
    return () => {
      alive = false
    }
  }, [applyGoogleStatus])

  // Poll live sync progress while syncing.
  useEffect(() => {
    if (!gBusy) return
    let alive = true
    const poll = () => {
      void api<GmailSyncProgress>('/v1/connectors/google/sync-progress')
        .then((p) => {
          if (alive && p && (p.running || p.phase)) setGProgress(p)
        })
        .catch(() => undefined)
    }
    poll()
    const id = window.setInterval(poll, 900)
    return () => {
      alive = false
      window.clearInterval(id)
    }
  }, [gBusy])

  // Handle Google OAuth redirect callback once (?google=connected|error).
  useEffect(() => {
    const gResult = params.get('google')
    if (!gResult) return
    let openSettingsOnConnect = false
    if (gResult === 'connected') {
      toast.show('Google 账号已成功授权连接！可先确认同步规则或立即拉取')
      openSettingsOnConnect = true
      api<GoogleStatusView>('/v1/connectors/google/status')
        .then((gv) => {
          if (!gv) return
          applyGoogleStatus(gv)
          if (gv.connected) void loadGmailMessages()
        })
        .catch(() => undefined)
    } else if (gResult === 'error') {
      const reason = params.get('reason') || '授权未完成'
      toast.show(`Google 授权失败：${reason}`)
    }
    setParams(
      (cur) => {
        const next = new URLSearchParams(cur)
        next.delete('google')
        next.delete('reason')
        if (openSettingsOnConnect && !next.get('panel')) next.set('panel', 'gmail-settings')
        return next
      },
      { replace: true },
    )
  }, [params, setParams, toast, applyGoogleStatus, loadGmailMessages])

  const connectedAccounts = useMemo<GoogleAccountSummary[]>(() => {
    if (google?.accounts && google.accounts.length > 0) return google.accounts
    if (google?.connected) {
      return [
        {
          ...google,
          email: google.email || '',
          connected: true,
          primary: true,
          scopes: google.scopes,
          lastSyncAt: google.lastSyncAt,
          nextSyncAt: google.nextSyncAt,
          lastSyncFetched: google.lastSyncFetched ?? 0,
          lastSyncImported: google.lastSyncImported ?? 0,
          lastSyncDuplicates: google.lastSyncDuplicates ?? 0,
          lastSyncFailed: google.lastSyncFailed ?? 0,
          lastSyncDurationMs: google.lastSyncDurationMs ?? 0,
          lastError: google.lastError,
        },
      ]
    }
    return []
  }, [google])

  const saveGoogleConfig = async () => {
    setGBusy(true)
    try {
      const updated = await api<GoogleStatusView>(
        '/v1/connectors/google/config',
        {
          clientId: gClientId.trim(),
          clientSecret: gClientSecret.trim(),
          gmailQuery: gQuery.trim(),
          maxResults: Number(gMaxResults) || 100,
          autoSync: gAutoSync,
          syncIntervalMinutes: Number(gSyncInterval) || 15,
          syncAttachments: gSyncAttachments,
          syncCalendar: gSyncCal,
          autoCreateStudio: gAutoStudio,
        },
        'PUT',
      )
      setGoogle(updated)
      setGClientId('')
      setGClientSecret('')
      gQueryDirty.current = false
      toast.show('Google OAuth 配置与同步规则已保存')
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '保存 Google 配置失败')
    } finally {
      setGBusy(false)
    }
  }

  const updateGooglePref = async (patch: Partial<GmailBackfillOptions> & {
    account?: string
    fullBackfill?: boolean
    syncCalendar?: boolean
    autoCreateStudio?: boolean
    autoSync?: boolean
    syncAttachments?: boolean
    maxResults?: number
    syncIntervalMinutes?: number
    calendarIds?: string[]
  }) => {
    const prev = {
      cal: gSyncCal,
      studio: gAutoStudio,
      auto: gAutoSync,
      att: gSyncAttachments,
      max: gMaxResults,
      interval: gSyncInterval,
    }
    if (patch.fullBackfill !== undefined) setGBusy(true)
    if (patch.syncCalendar !== undefined) setGSyncCal(patch.syncCalendar)
    if (patch.autoCreateStudio !== undefined) setGAutoStudio(patch.autoCreateStudio)
    if (patch.autoSync !== undefined) setGAutoSync(patch.autoSync)
    if (patch.syncAttachments !== undefined) setGSyncAttachments(patch.syncAttachments)
    if (patch.maxResults !== undefined) setGMaxResults(String(patch.maxResults))
    if (patch.syncIntervalMinutes !== undefined) setGSyncInterval(String(patch.syncIntervalMinutes))
    try {
      const updated = await api<GoogleStatusView>('/v1/connectors/google/config', patch, 'PUT')
      setGoogle(updated)
      if (Array.isArray(updated.calendarIds)) setGSelectedCalIds(updated.calendarIds)
      if (patch.fullBackfill !== undefined) setGSyncNextToken('')
      toast.show('同步偏好已保存')
    } catch (e) {
      setGSyncCal(prev.cal)
      setGAutoStudio(prev.studio)
      setGAutoSync(prev.auto)
      setGSyncAttachments(prev.att)
      setGMaxResults(prev.max)
      setGSyncInterval(prev.interval)
      toast.show(e instanceof Error ? e.message : '更新同步偏好失败')
    } finally {
      if (patch.fullBackfill !== undefined) setGBusy(false)
    }
  }

  const startGoogleSignIn = async (addAccount = false) => {
    setGBusy(true)
    try {
      const res = await api<{ authUrl: string }>('/v1/connectors/google/auth-url', {
        includeCalendar: gSyncCal,
        addAccount,
      })
      if (res.authUrl) window.location.href = res.authUrl
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '无法发起 Google 授权登录')
      setGBusy(false)
    }
  }

  const syncGoogleNow = async (opts?: Partial<GmailBackfillOptions> & {
    account?: string
    pageToken?: string
    backfill?: boolean
    resetBackfill?: boolean
  }) => {
    setGBusy(true)
    setGSyncSummary('')
    setGSyncGaps([])
    setGProgress({
      running: true,
      accountEmail: opts?.account || google?.email || '',
      phase: 'listing',
      listed: 0,
      skipped: 0,
      fetched: 0,
      imported: 0,
      duplicates: 0,
      attachments: 0,
      errors: 0,
      totalEstimate: 0,
      message: '正在连接 Gmail 并扫描邮件列表…',
    })
    try {
      const res = await api<GoogleSyncResponse>('/v1/connectors/google/sync', {
        account: opts?.account || undefined,
        backfill: opts?.backfill,
        resetBackfill: opts?.resetBackfill,
        backfillWindowDays: opts?.backfillWindowDays,
        backfillMaxImports: opts?.backfillMaxImports,
        backfillAttachments: opts?.backfillAttachments,
        query: gQuery.trim(),
        maxResults: Number(gMaxResults) || 100,
        pageToken: opts?.pageToken || undefined,
        syncCalendar: gSyncCal,
        calendarIds: gSelectedCalIds.length > 0 ? gSelectedCalIds : undefined,
        syncAttachments: gSyncAttachments,
        autoCreateStudio: gAutoStudio,
      })
      if (res.status) setGoogle(res.status)
      const parts = [`扫描 ${res.fetched} 封`, `新增 ${res.imported} 封`, `跳过重复 ${res.duplicates} 封`]
      if (res.filteredNoise) parts.push(`过滤营销噪音 ${res.filteredNoise} 封`)
      if (res.attachmentsImported && res.attachmentsImported > 0) parts.push(`解析附件 ${res.attachmentsImported} 份`)
      if (res.failed && res.failed > 0) parts.push(`失败 ${res.failed} 封`)
      if (res.studiosCreated > 0) parts.push(`自动建项目 ${res.studiosCreated} 个`)
      if (res.calendarEvents > 0) parts.push(`同步日历 ${res.calendarEvents} 条`)
      if (res.calendarWarning) parts.push(res.calendarWarning)
      const summary = parts.join(' · ')
      setGSyncSummary(summary)
      setGSyncNextToken(!res.backfill && res.hasMore && res.nextPageToken ? res.nextPageToken : '')
      setGSyncAccount(opts?.account || res.account || '')
      setGSyncGaps(res.gaps ?? [])
      toast.show(`Gmail 同步完成：${summary}`)
      await loadGmailMessages()
      onSynced?.()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : 'Gmail 同步失败')
      if (opts?.backfill) await reloadStatus()
    } finally {
      setGBusy(false)
      setGProgress(null)
    }
  }

  const disconnectAccount = async (targetEmail: string) => {
    setGBusy(true)
    try {
      const qs = targetEmail && targetEmail !== '__ALL__' ? `?email=${encodeURIComponent(targetEmail)}` : ''
      const updated = await api<GoogleStatusView>(`/v1/connectors/google/connection${qs}`, undefined, 'DELETE')
      setGoogle(updated)
      setGSyncSummary('')
      setGSyncNextToken('')
      toast.show('已安全断开 Google 账号（已导入的邮件与记忆 100% 保留）')
      onSynced?.()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '断开 Google 账号失败')
    } finally {
      setGBusy(false)
    }
  }

  const loadGoogleCalendars = useCallback(async () => {
    if (gCalendars !== null) return
    setGCalLoading(true)
    try {
      const res = await api<{ items: GoogleCalendarInfo[] }>('/v1/connectors/google/calendars')
      const list = res.items ?? []
      setGCalendars(list)
      setGSelectedCalIds(list.filter((c) => c.selected).map((c) => c.id))
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '读取 Google 日历列表失败')
    } finally {
      setGCalLoading(false)
    }
  }, [gCalendars, toast])

  const toggleCalendarChoice = (calId: string) => {
    setGSelectedCalIds((prev) => (prev.includes(calId) ? prev.filter((x) => x !== calId) : [...prev, calId]))
  }

  const progressPct = (() => {
    if (!gProgress) return 0
    if (gProgress.phase === 'done') return 100
    if (gProgress.phase === 'listing') return 15
    if (gProgress.phase === 'deduping') return 30
    const toFetch = Math.max(1, gProgress.listed - gProgress.skipped)
    if (gProgress.phase === 'fetching') return Math.min(75, 30 + Math.round((gProgress.fetched / toFetch) * 45))
    if (gProgress.phase === 'ingesting') return Math.min(92, 75 + Math.round(((gProgress.imported + gProgress.errors) / toFetch) * 17))
    if (gProgress.phase === 'calendar') return 95
    return 10
  })()

  return {
    google,
    loading,
    connectedAccounts,
    gClientId,
    setGClientId,
    gClientSecret,
    setGClientSecret,
    gQuery,
    setGQuery: (v: string) => {
      gQueryDirty.current = true
      setGQuery(v)
    },
    gMaxResults,
    gAutoSync,
    gSyncInterval,
    gSyncAttachments,
    gSyncCal,
    gAutoStudio,
    gBusy,
    gSyncSummary,
    gSyncNextToken,
    gSyncAccount,
    gSyncGaps,
    gProgress,
    progressPct,
    gCalendars,
    gCalLoading,
    gSelectedCalIds,
    gmailPage,
    gmailLoading,
    gmailLoadingMore,
    gmailSearch,
    setGmailSearch,
    gmailStatusFilter,
    setGmailStatusFilter,
    gmailAccountFilter,
    setGmailAccountFilter,
    reloadStatus,
    loadGmailMessages,
    saveGoogleConfig,
    updateGooglePref,
    startGoogleSignIn,
    syncGoogleNow,
    disconnectAccount,
    loadGoogleCalendars,
    toggleCalendarChoice,
  }
}

export type GoogleConnectionState = ReturnType<typeof useGoogleConnection>
