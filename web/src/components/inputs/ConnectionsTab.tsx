import { useCallback, useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'
import {
  CalendarDays,
  CheckCircle2,
  Clock,
  Copy,
  Eye,
  FileText,
  FlaskConical,
  LogOut,
  Mail,
  Paperclip,
  Pencil,
  Plus,
  Radio,
  RefreshCw,
  Search,
  ShieldCheck,
  Sparkles,
  Trash2,
  UserPlus,
} from 'lucide-react'
import type {
  ChannelSourceItem,
  ChannelSourcePage,
  ConnectionItem,
  ConnectorTestResult,
  GmailSyncProgress,
  GoogleAccountSummary,
  GoogleCalendarInfo,
  GoogleStatusView,
  GoogleSyncResponse,
} from '../../domain/inputs'
import { formatTimestamp } from '../../domain/time'
import { api } from '../../store/api'
import { useStore } from '../../store/context'
import { useToast } from '../../store/toast'
import { Select, Stepper } from '../controls'
import { ConfirmModal, Modal } from '../Overlay'
import { SourceSheet } from '../SourceSheet'
import { Button, Fold, Spinner, Switch, Tag } from '../ui'
import { ChannelItemsSheet } from './ChannelItemsSheet'

const KIND_LABELS: Record<string, string> = {
  email_imap: '邮箱 IMAP',
  calendar_ics: '日历 ICS',
  yufolo: 'Yufolo 转录',
  im: 'IM 聊天',
  phone: '随身设备',
  webhook: 'Webhook 推送',
  poll: 'HTTP 定时轮询',
  folder: '本地收件目录',
}

const STATUS_LABELS: Record<string, string> = {
  idle: '等待同步',
  syncing: '同步中',
  queued: '待同步',
  error: '同步异常',
}

const GMAIL_QUERY_PRESETS: { label: string; query: string }[] = [
  { label: '近 30 天重要', query: 'newer_than:30d -category:promotions -category:social' },
  { label: '近 90 天重要', query: 'newer_than:90d -category:promotions -category:social' },
  { label: '近 1 年收件箱', query: 'in:inbox newer_than:365d -category:promotions -category:social' },
  { label: '全部收件箱', query: 'in:inbox' },
  { label: '仅未读', query: 'is:unread' },
  { label: '课程与作业', query: '(assignment OR homework OR deadline OR syllabus OR 作业 OR 论文) newer_than:180d' },
  { label: '含已发送', query: '(in:inbox OR in:sent) newer_than:90d -category:promotions' },
]

const MAX_RESULT_OPTIONS = [
  { value: '50', label: '每次最多 50 封' },
  { value: '100', label: '每次最多 100 封（推荐）' },
  { value: '200', label: '每次最多 200 封' },
  { value: '500', label: '每次最多 500 封' },
  { value: '1000', label: '每次最多 1000 封（深度全量）' },
]

const INTERVAL_OPTIONS = [
  { value: '15', label: '每 15 分钟' },
  { value: '30', label: '每 30 分钟' },
  { value: '60', label: '每 1 小时' },
  { value: '360', label: '每 6 小时' },
]

const EMAIL_STATUS_FILTERS: { value: string; label: string }[] = [
  { value: '', label: '全部' },
  { value: 'extracted', label: '已提炼记忆' },
  { value: 'done', label: '已完成' },
  { value: 'processing', label: '处理中' },
  { value: 'failed', label: '异常' },
]

export function ConnectionsTab({ onSynced }: { onSynced?: () => void }) {
  const { state } = useStore()
  const toast = useToast()
  const [params, setParams] = useSearchParams()
  const tz = state.settings.timezone ?? 'UTC'

  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState('')
  const [connections, setConnections] = useState<ConnectionItem[]>([])
  const [google, setGoogle] = useState<GoogleStatusView | null>(null)

  // Google OAuth & sync preference state
  const [gClientId, setGClientId] = useState('')
  const [gClientSecret, setGClientSecret] = useState('')
  const [gQuery, setGQuery] = useState('newer_than:30d -category:promotions -category:social')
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
  const [gConfigOpen, setGConfigOpen] = useState(false)
  const [disconnectTarget, setDisconnectTarget] = useState<string | null>(null)

  // Multi-calendar picker state
  const [gCalendars, setGCalendars] = useState<GoogleCalendarInfo[] | null>(null)
  const [gCalLoading, setGCalLoading] = useState(false)
  const [gCalPickerOpen, setGCalPickerOpen] = useState(false)
  const [gSelectedCalIds, setGSelectedCalIds] = useState<string[]>([])

  // Synced Gmail inbox viewer state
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
  const [openSource, setOpenSource] = useState<{ id: string; version?: number } | null>(null)

  // Add connector form state
  const [connKind, setConnKind] = useState<'email_imap' | 'calendar_ics' | 'webhook' | 'poll' | 'folder'>('calendar_ics')
  const [connName, setConnName] = useState('')
  const [connUrl, setConnUrl] = useState('')
  const [connHost, setConnHost] = useState('')
  const [connUser, setConnUser] = useState('')
  const [connPort, setConnPort] = useState('993')
  const [connMailbox, setConnMailbox] = useState('INBOX')
  const [connTokenEnv, setConnTokenEnv] = useState('')
  const [connInterval, setConnInterval] = useState(600)
  const [connBusy, setConnBusy] = useState(false)
  const [connTestBusy, setConnTestBusy] = useState(false)
  const [connTestRes, setConnTestRes] = useState<ConnectorTestResult | null>(null)
  const [webhookCred, setWebhookCred] = useState<{ id: string; token: string } | null>(null)

  // Inspect / Edit / Delete connector modals
  const [inspectConn, setInspectConn] = useState<ConnectionItem | null>(null)
  const [deleteConn, setDeleteConn] = useState<ConnectionItem | null>(null)
  const [editConn, setEditConn] = useState<ConnectionItem | null>(null)
  const [editName, setEditName] = useState('')
  const [editUrl, setEditUrl] = useState('')
  const [editTokenEnv, setEditTokenEnv] = useState('')
  const [editInterval, setEditInterval] = useState(600)
  const [editHost, setEditHost] = useState('')
  const [editUser, setEditUser] = useState('')
  const [editPort, setEditPort] = useState('993')
  const [editMailbox, setEditMailbox] = useState('INBOX')
  const [editTestRes, setEditTestRes] = useState<ConnectorTestResult | null>(null)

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
        // Non-fatal: keep existing Gmail inbox state if endpoint is unavailable in lightweight mocks.
      } finally {
        setGmailLoading(false)
        setGmailLoadingMore(false)
      }
    },
    [gmailSearch, gmailStatusFilter, gmailAccountFilter],
  )

  const applyLoadedData = useCallback(
    (
      connRes: PromiseSettledResult<ConnectionItem[]>,
      googleRes: PromiseSettledResult<GoogleStatusView>,
    ) => {
      const errors: string[] = []
      if (connRes.status === 'fulfilled' && Array.isArray(connRes.value)) {
        setConnections(connRes.value)
      } else if (connRes.status === 'rejected') {
        errors.push((connRes.reason as Error)?.message || '读取连接器列表失败')
      }
      if (googleRes.status === 'fulfilled' && googleRes.value) {
        const gv = googleRes.value
        setGoogle(gv)
        if (!gQueryDirty.current && gv.gmailQuery) {
          setGQuery(gv.gmailQuery)
        }
        if (gv.maxResults) setGMaxResults(String(gv.maxResults))
        if (gv.autoSync !== undefined) setGAutoSync(Boolean(gv.autoSync))
        if (gv.syncIntervalMinutes) setGSyncInterval(String(gv.syncIntervalMinutes))
        if (gv.syncAttachments !== undefined) setGSyncAttachments(Boolean(gv.syncAttachments))
        setGSyncCal(Boolean(gv.syncCalendar))
        setGAutoStudio(Boolean(gv.autoCreateStudio))
        if (Array.isArray(gv.calendarIds)) setGSelectedCalIds(gv.calendarIds)
        if (!gv.configured) setGConfigOpen(true)
      } else if (googleRes.status === 'rejected') {
        errors.push((googleRes.reason as Error)?.message || '读取 Google 状态失败')
      }
      setLoadError(errors.length === 2 ? errors.join('；') : '')
      setLoading(false)
    },
    [],
  )

  const loadData = useCallback(async () => {
    const [connRes, googleRes] = await Promise.allSettled([
      api<ConnectionItem[]>('/v1/connectors'),
      api<GoogleStatusView>('/v1/connectors/google/status'),
    ])
    applyLoadedData(connRes, googleRes)
  }, [applyLoadedData])

  useEffect(() => {
    let alive = true
    Promise.allSettled([
      api<ConnectionItem[]>('/v1/connectors'),
      api<GoogleStatusView>('/v1/connectors/google/status'),
    ]).then(([connRes, googleRes]) => {
      if (!alive) return
      applyLoadedData(connRes, googleRes)
      if (googleRes.status === 'fulfilled' && googleRes.value?.connected) {
        void loadGmailMessages()
      }
    })
    return () => {
      alive = false
    }
  }, [applyLoadedData, loadGmailMessages])

  // Auto-poll connectors list while any connector is actively queued or syncing.
  const hasActiveSync = connections.some((c) => c.enabled && (c.status === 'queued' || c.status === 'syncing'))
  useEffect(() => {
    if (!hasActiveSync) return
    const id = window.setInterval(() => {
      void api<ConnectionItem[]>('/v1/connectors')
        .then((list) => {
          if (Array.isArray(list)) setConnections(list)
        })
        .catch(() => undefined)
    }, 2500)
    return () => window.clearInterval(id)
  }, [hasActiveSync])

  // Poll live Gmail sync progress while syncing.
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

  // Handle Google OAuth redirect feedback once.
  useEffect(() => {
    const gResult = params.get('google')
    if (!gResult) return
    if (gResult === 'connected') {
      toast.show('Google 账号已成功授权连接！点击「立即同步」即可拉取邮件与日程')
      Promise.allSettled([
        api<ConnectionItem[]>('/v1/connectors'),
        api<GoogleStatusView>('/v1/connectors/google/status'),
      ]).then(([connRes, googleRes]) => {
        applyLoadedData(connRes, googleRes)
        void loadGmailMessages()
      })
    } else if (gResult === 'error') {
      const reason = params.get('reason') || '授权未完成'
      toast.show(`Google 授权失败：${reason}`)
    }
    setParams(
      (cur) => {
        const next = new URLSearchParams(cur)
        next.delete('google')
        next.delete('reason')
        return next
      },
      { replace: true },
    )
  }, [params, setParams, toast, applyLoadedData, loadGmailMessages])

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
      if (updated.configured) setGConfigOpen(false)
      toast.show('Google OAuth 配置与同步规则已保存')
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '保存 Google 配置失败')
    } finally {
      setGBusy(false)
    }
  }

  const updateGooglePref = async (patch: {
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
      toast.show('同步偏好已保存')
    } catch (e) {
      setGSyncCal(prev.cal)
      setGAutoStudio(prev.studio)
      setGAutoSync(prev.auto)
      setGSyncAttachments(prev.att)
      setGMaxResults(prev.max)
      setGSyncInterval(prev.interval)
      toast.show(e instanceof Error ? e.message : '更新同步偏好失败')
    }
  }

  const startGoogleSignIn = async (addAccount = false) => {
    setGBusy(true)
    try {
      const res = await api<{ authUrl: string }>('/v1/connectors/google/auth-url', {
        includeCalendar: gSyncCal,
        addAccount,
      })
      if (res.authUrl) {
        window.location.href = res.authUrl
      }
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '无法发起 Google 授权登录')
      setGBusy(false)
    }
  }

  const syncGoogleNow = async (opts?: { account?: string; pageToken?: string }) => {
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
      if (res.attachmentsImported && res.attachmentsImported > 0) parts.push(`解析附件 ${res.attachmentsImported} 份`)
      if (res.failed && res.failed > 0) parts.push(`失败 ${res.failed} 封`)
      if (res.studiosCreated > 0) parts.push(`自动建工作室 ${res.studiosCreated} 个`)
      if (res.calendarEvents > 0) parts.push(`同步日历 ${res.calendarEvents} 条`)
      if (res.calendarWarning) parts.push(res.calendarWarning)
      const summary = parts.join(' · ')
      setGSyncSummary(summary)
      setGSyncNextToken(res.hasMore && res.nextPageToken ? res.nextPageToken : '')
      setGSyncAccount(opts?.account || res.account || '')
      setGSyncGaps(res.gaps ?? [])
      toast.show(`Gmail 同步完成：${summary}`)
      await loadGmailMessages()
      onSynced?.()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : 'Gmail 同步失败')
    } finally {
      setGBusy(false)
      setGProgress(null)
    }
  }

  const confirmDisconnectGoogle = async () => {
    const targetEmail = disconnectTarget
    setDisconnectTarget(null)
    setGBusy(true)
    try {
      const qs = targetEmail && targetEmail !== '__ALL__' ? `?email=${encodeURIComponent(targetEmail)}` : ''
      const updated = await api<GoogleStatusView>(`/v1/connectors/google/connection${qs}`, undefined, 'DELETE')
      setGoogle(updated)
      setGSyncSummary('')
      setGSyncNextToken('')
      toast.show('已安全断开 Google 账号（已导入的邮件与记忆 100% 保留）')
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '断开 Google 账号失败')
    } finally {
      setGBusy(false)
    }
  }

  const openGoogleCalendarPicker = async () => {
    setGCalPickerOpen((v) => !v)
    if (gCalendars !== null) return
    setGCalLoading(true)
    try {
      const res = await api<{ items: GoogleCalendarInfo[] }>('/v1/connectors/google/calendars')
      const list = res.items ?? []
      setGCalendars(list)
      setGSelectedCalIds(list.filter((c) => c.selected).map((c) => c.id))
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '读取 Google 日历列表失败')
      setGCalPickerOpen(false)
    } finally {
      setGCalLoading(false)
    }
  }

  const toggleCalendarChoice = (calId: string) => {
    setGSelectedCalIds((prev) => (prev.includes(calId) ? prev.filter((x) => x !== calId) : [...prev, calId]))
  }

  const buildNewConnectorPayload = () => {
    const body: Record<string, unknown> = {
      name: connName.trim() || 'connectivity-test',
      kind: connKind,
      enabled: true,
      expected_version: 0,
      interval_seconds: connInterval,
    }
    if (connKind === 'calendar_ics' || connKind === 'poll') {
      body.url = connUrl.trim()
      if (connTokenEnv.trim()) body.token_env = connTokenEnv.trim()
    } else if (connKind === 'email_imap') {
      body.token_env = connTokenEnv.trim()
      body.config = {
        host: connHost.trim(),
        username: connUser.trim(),
        port: Number(connPort) || 993,
        mailbox: connMailbox.trim() || 'INBOX',
      }
    }
    return body
  }

  const testNewConnector = async () => {
    setConnTestBusy(true)
    setConnTestRes(null)
    try {
      const res = await api<ConnectorTestResult>('/v1/connectors/test', buildNewConnectorPayload())
      setConnTestRes(res)
    } catch (e) {
      setConnTestRes({
        ok: false,
        kind: connKind,
        latencyMs: 0,
        message: e instanceof Error ? e.message : '测试连接失败',
      })
    } finally {
      setConnTestBusy(false)
    }
  }

  const createConnector = async () => {
    if (!connName.trim()) {
      toast.show('请填写接入名称')
      return
    }
    setConnBusy(true)
    try {
      const body = buildNewConnectorPayload()
      body.name = connName.trim()
      const res = await api<{ connection: ConnectionItem; webhook_token?: string }>('/v1/connectors', body)
      if (res.webhook_token) {
        setWebhookCred({ id: res.connection.id, token: res.webhook_token })
      }
      setConnName('')
      setConnUrl('')
      setConnHost('')
      setConnUser('')
      setConnMailbox('INBOX')
      setConnTokenEnv('')
      setConnTestRes(null)
      toast.show('实时连接已保存')
      await loadData()
      onSynced?.()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '保存连接失败，请检查地址与必填项')
    } finally {
      setConnBusy(false)
    }
  }

  const openEditConnector = (c: ConnectionItem) => {
    setEditConn(c)
    setEditName(c.name)
    setEditUrl(c.url ?? '')
    setEditTokenEnv(c.token_env ?? '')
    setEditInterval(c.interval_seconds || 600)
    const cfg = c.config ?? {}
    setEditHost(typeof cfg.host === 'string' ? cfg.host : '')
    setEditUser(typeof cfg.username === 'string' ? cfg.username : '')
    setEditPort(cfg.port !== undefined && cfg.port !== null ? String(cfg.port) : '993')
    setEditMailbox(typeof cfg.mailbox === 'string' && cfg.mailbox ? cfg.mailbox : 'INBOX')
    setEditTestRes(null)
  }

  const buildEditPayload = (c: ConnectionItem) => {
    const body: Record<string, unknown> = {
      id: c.id,
      expected_version: c.version,
      name: editName.trim(),
      kind: c.kind,
      enabled: c.enabled,
      interval_seconds: editInterval,
      url: '',
      token_env: '',
      config: c.config ?? {},
    }
    if (c.kind === 'calendar_ics' || c.kind === 'poll' || c.kind === 'yufolo') {
      body.url = editUrl.trim()
      body.token_env = editTokenEnv.trim()
    } else if (c.kind === 'email_imap') {
      body.token_env = editTokenEnv.trim()
      body.config = {
        ...(c.config ?? {}),
        host: editHost.trim(),
        username: editUser.trim(),
        port: Number(editPort) || 993,
        mailbox: editMailbox.trim() || 'INBOX',
      }
    }
    return body
  }

  const testEditConnector = async () => {
    if (!editConn) return
    setConnTestBusy(true)
    setEditTestRes(null)
    try {
      const res = await api<ConnectorTestResult>('/v1/connectors/test', buildEditPayload(editConn))
      setEditTestRes(res)
    } catch (e) {
      setEditTestRes({
        ok: false,
        kind: editConn.kind,
        latencyMs: 0,
        message: e instanceof Error ? e.message : '测试连通失败',
      })
    } finally {
      setConnTestBusy(false)
    }
  }

  const saveEditConnector = async () => {
    if (!editConn || !editName.trim()) return
    setConnBusy(true)
    try {
      await api('/v1/connectors', buildEditPayload(editConn))
      toast.show(`已更新「${editName.trim()}」`)
      setEditConn(null)
      await loadData()
      onSynced?.()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '更新连接配置失败')
    } finally {
      setConnBusy(false)
    }
  }

  const confirmDeleteConnector = async () => {
    if (!deleteConn) return
    const target = deleteConn
    setDeleteConn(null)
    setConnBusy(true)
    try {
      await api(`/v1/connectors/${encodeURIComponent(target.id)}`, undefined, 'DELETE')
      toast.show(`已删除通道「${target.name}」（已导入记忆不受影响）`)
      await loadData()
      onSynced?.()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '删除连接失败')
    } finally {
      setConnBusy(false)
    }
  }

  const syncConnector = async (c: ConnectionItem) => {
    setConnBusy(true)
    try {
      await api(`/v1/connectors/${c.id}/sync`, { expected_version: c.version })
      toast.show(`已触发「${c.name}」立即同步，进度将自动刷新`)
      await loadData()
      onSynced?.()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : `同步「${c.name}」失败`)
    } finally {
      setConnBusy(false)
    }
  }

  const toggleConnector = async (c: ConnectionItem) => {
    setConnBusy(true)
    try {
      await api('/v1/connectors', {
        id: c.id,
        expected_version: c.version,
        name: c.name,
        kind: c.kind,
        url: c.url ?? '',
        token_env: c.token_env ?? '',
        interval_seconds: c.interval_seconds,
        config: c.config ?? {},
        enabled: !c.enabled,
      })
      toast.show(c.enabled ? `已暂停「${c.name}」` : `已恢复「${c.name}」`)
      await loadData()
      onSynced?.()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '切换连接状态失败')
    } finally {
      setConnBusy(false)
    }
  }

  if (loading && !google && connections.length === 0) {
    return (
      <div className="mem-state" role="status">
        <Spinner /> 正在加载实时连接状态…
      </div>
    )
  }

  const connectedAccounts: GoogleAccountSummary[] =
    google?.accounts && google.accounts.length > 0
      ? google.accounts
      : google?.connected
        ? [
            {
              email: google.email || 'Google 账号已授权',
              connected: true,
              primary: true,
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
        : []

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

  return (
    <div className="stack">
      {loadError && (
        <div className="callout" role="alert">
          <span>部分连接状态读取失败：{loadError}</span>{' '}
          <Button size="sm" onClick={() => void loadData()}>重试</Button>
        </div>
      )}

      {/* 1. Primary Featured Card: Sign in with Google (Gmail + Multi-Account + Calendar + Live Inbox) */}
      <section className="in-card in-card-featured">
        <div className="in-card-head">
          <div className="in-card-title">
            <span className="in-icon-badge google"><Mail size={17} /></span>
            <div>
              <h2>Gmail 一键授权接入（Sign in with Google）</h2>
              <p className="small muted">
                官方 OAuth 2.0 + PKCE 只读直连：支持多账号、分页拉取最多 1000 封、增量跳过已同步、后台定时自动同步、附件解析与多日历同步。
              </p>
            </div>
          </div>
          <Tag tone={google?.connected ? 'success' : google?.configured ? 'info' : 'neutral'}>
            {google?.connected
              ? connectedAccounts.length > 1
                ? `已连接 ${connectedAccounts.length} 个账号`
                : '已连接'
              : google?.configured
                ? '待授权登录'
                : '未配置凭据'}
          </Tag>
        </div>

        <div className="in-google-body">
          {google?.connected ? (
            <div className="stack-sm">
              {connectedAccounts.map((acc) => (
                <div key={acc.email} className="in-connected-bar">
                  <div className="grow" style={{ minWidth: 0 }}>
                    <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
                      <CheckCircle2 size={16} className="in-ok-icon" />
                      <strong>{acc.email || 'Google 账号已授权'}</strong>
                      {acc.primary && connectedAccounts.length > 1 && <Tag tone="info">主账号</Tag>}
                      {gAutoSync && acc.nextSyncAt && (
                        <span className="tiny muted in-inline-meta">
                          <Clock size={11} /> 下次自动同步 {formatTimestamp(acc.nextSyncAt, tz)}
                        </span>
                      )}
                    </div>
                    {acc.lastSyncAt && (
                      <div className="tiny muted" style={{ marginTop: 4 }}>
                        最近同步 {formatTimestamp(acc.lastSyncAt, tz)} · 扫描 {acc.lastSyncFetched || acc.lastSyncImported} 封 · 新增 {acc.lastSyncImported} 封
                        {acc.lastSyncDuplicates > 0 ? ` · 跳过重复 ${acc.lastSyncDuplicates} 封` : ''}
                        {acc.lastSyncFailed > 0 ? ` · 失败 ${acc.lastSyncFailed} 封` : ''}
                      </div>
                    )}
                    {acc.lastError && (
                      <p className="form-error" role="alert" style={{ marginTop: 4 }}>
                        上次同步异常：{acc.lastError}
                      </p>
                    )}
                  </div>
                  <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                    <Button size="sm" variant="primary" disabled={gBusy} onClick={() => void syncGoogleNow({ account: acc.email })}>
                      <RefreshCw size={13} /> 立即同步 Gmail
                    </Button>
                    <Button size="sm" variant="quiet" disabled={gBusy} onClick={() => setDisconnectTarget(acc.email || '__ALL__')}>
                      <LogOut size={13} /> 断开
                    </Button>
                  </div>
                </div>
              ))}
              <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
                <Button size="sm" variant="quiet" disabled={gBusy} onClick={() => void startGoogleSignIn(true)}>
                  <UserPlus size={13} /> 添加另一个 Google 账号
                </Button>
              </div>
            </div>
          ) : (
            <div className="in-action-strip">
              <Button variant="primary" disabled={gBusy || !google?.configured} onClick={() => void startGoogleSignIn(false)}>
                <ShieldCheck size={15} /> 使用 Google 登录并连接 Gmail
              </Button>
              {!google?.configured && (
                <span className="tiny muted">先在下方填好 Google OAuth Client ID 与 Secret 即可解锁一键登录。</span>
              )}
            </div>
          )}

          {/* Live Sync Progress Bar */}
          {gBusy && gProgress && (
            <div className="in-progress-box" role="status" aria-live="polite">
              <div className="row" style={{ justifyContent: 'space-between', gap: 8 }}>
                <span className="small"><strong>{gProgress.message || '正在同步 Gmail…'}</strong></span>
                <span className="tiny muted">{progressPct}%</span>
              </div>
              <div className="in-progress-track">
                <div className="in-progress-fill" style={{ width: `${progressPct}%` }} />
              </div>
              <div className="tiny muted">
                发现 {gProgress.listed} 封 · 跳过旧邮件 {gProgress.skipped} 封 · 已拉取 {gProgress.fetched} 封 · 已入库 {gProgress.imported} 封
                {gProgress.attachments > 0 ? ` · 附件 ${gProgress.attachments} 份` : ''}
                {gProgress.errors > 0 ? ` · 异常 ${gProgress.errors} 封` : ''}
              </div>
            </div>
          )}

          {gSyncSummary && (
            <div className="in-status-note" role="status">
              <div className="row" style={{ justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
                <span>{gSyncSummary}</span>
                {gSyncNextToken && (
                  <Button
                    size="sm"
                    variant="primary"
                    disabled={gBusy}
                    onClick={() => void syncGoogleNow({ account: gSyncAccount, pageToken: gSyncNextToken })}
                  >
                    继续同步下一页
                  </Button>
                )}
              </div>
              {gSyncGaps.length > 0 && (
                <div className="tiny" style={{ marginTop: 6, opacity: 0.9 }}>
                  部分跳过/异常明细：{gSyncGaps.slice(0, 5).join('；')}
                </div>
              )}
            </div>
          )}
          {google?.lastError && connectedAccounts.length === 0 && (
            <p className="form-error" role="alert">上次同步异常：{google.lastError}</p>
          )}

          {/* Sync Rule Presets + Search Query + Batch Scale */}
          <div className="stack-sm">
            <div className="in-chip-row" role="group" aria-label="Gmail 快捷筛选模板">
              {GMAIL_QUERY_PRESETS.map((p) => (
                <button
                  key={p.label}
                  type="button"
                  className={`in-chip${gQuery.trim() === p.query ? ' active' : ''}`}
                  onClick={() => {
                    gQueryDirty.current = true
                    setGQuery(p.query)
                  }}
                >
                  {p.label}
                </button>
              ))}
            </div>
            <div className="in-query-row">
              <label className="field grow">
                <span className="tiny muted">Gmail 同步过滤词（支持标准 Gmail 搜索语法）</span>
                <input
                  className="input"
                  value={gQuery}
                  onChange={(e) => {
                    gQueryDirty.current = true
                    setGQuery(e.target.value)
                  }}
                  placeholder="newer_than:30d -category:promotions -category:social"
                />
              </label>
              <label className="field" style={{ minWidth: 190 }}>
                <span className="tiny muted">单次同步上限（分页拉取）</span>
                <Select
                  label="单次同步上限"
                  value={gMaxResults}
                  onChange={(v) => {
                    setGMaxResults(v)
                    void updateGooglePref({ maxResults: Number(v) })
                  }}
                  options={MAX_RESULT_OPTIONS}
                />
              </label>
              <Button size="sm" disabled={gBusy} onClick={() => void saveGoogleConfig()}>
                保存过滤规则
              </Button>
            </div>
          </div>

          {/* 4 Clear Preference Toggles */}
          <div className="in-pref-grid">
            <div className="in-pref-toggle">
              <Switch
                label="后台定时自动同步"
                checked={gAutoSync}
                onChange={(v) => void updateGooglePref({ autoSync: v })}
              />
              <div className="grow">
                <div className="small"><strong>后台定时自动同步</strong></div>
                <div className="tiny muted">无需手动点击，后台自动增量拉取新邮件与日程</div>
                {gAutoSync && (
                  <div style={{ marginTop: 6, maxWidth: 160 }}>
                    <Select
                      label="自动同步频率"
                      value={gSyncInterval}
                      onChange={(v) => void updateGooglePref({ syncIntervalMinutes: Number(v) })}
                      options={INTERVAL_OPTIONS}
                    />
                  </div>
                )}
              </div>
            </div>

            <div className="in-pref-toggle">
              <Switch
                label="自动解析邮件附件"
                checked={gSyncAttachments}
                onChange={(v) => void updateGooglePref({ syncAttachments: v })}
              />
              <div>
                <div className="small"><strong>自动解析邮件附件</strong></div>
                <div className="tiny muted">自动下载邮件里的 PDF / 图片 / 音频 / .ics / 文本并关联入库</div>
              </div>
            </div>

            <div className="in-pref-toggle">
              <Switch
                label="同步 Google 日历"
                checked={gSyncCal}
                onChange={(v) => void updateGooglePref({ syncCalendar: v })}
              />
              <div className="grow">
                <div className="small"><strong>同步 Google 日历</strong></div>
                <div className="tiny muted">拉取未来 60 天所选日历（支持多日历与分页）进入冲突雷达</div>
                {google?.connected && gSyncCal && (
                  <div style={{ marginTop: 6 }}>
                    <Button size="sm" variant="quiet" onClick={() => void openGoogleCalendarPicker()}>
                      <CalendarDays size={12} /> {gCalPickerOpen ? '收起日历选择' : '选择同步哪些日历'}
                    </Button>
                  </div>
                )}
              </div>
            </div>

            <div className="in-pref-toggle">
              <Switch
                label="作业邮件自动建工作室"
                checked={gAutoStudio}
                onChange={(v) => void updateGooglePref({ autoCreateStudio: v })}
              />
              <div>
                <div className="small"><strong>作业邮件自动建工作室</strong></div>
                <div className="tiny muted">精准识别课程作业/明确交付截止（自动过滤账单与营销简报）</div>
              </div>
            </div>
          </div>

          {/* Multi-Calendar Picker */}
          {gCalPickerOpen && (
            <div className="in-subpanel stack-sm">
              <div className="row" style={{ justifyContent: 'space-between' }}>
                <strong className="small">选择要同步的 Google 日历</strong>
                <Button
                  size="sm"
                  variant="primary"
                  disabled={gCalLoading}
                  onClick={() => {
                    void updateGooglePref({ calendarIds: gSelectedCalIds })
                    setGCalPickerOpen(false)
                  }}
                >
                  保存日历选择
                </Button>
              </div>
              {gCalLoading ? (
                <div className="row muted tiny"><Spinner /> 正在获取日历列表…</div>
              ) : gCalendars && gCalendars.length > 0 ? (
                <div className="in-cal-grid">
                  {gCalendars.map((cal) => (
                    <label key={cal.id} className="in-cal-check">
                      <input
                        type="checkbox"
                        checked={gSelectedCalIds.includes(cal.id)}
                        onChange={() => toggleCalendarChoice(cal.id)}
                      />
                      <span className="small grow">
                        {cal.summary}
                        {cal.primary ? '（主日历）' : ''}
                      </span>
                    </label>
                  ))}
                </div>
              ) : (
                <p className="tiny muted" style={{ margin: 0 }}>未读取到可选日历，请确认已授予 Google Calendar 只读权限。</p>
              )}
            </div>
          )}

          {/* Integrated Synced Gmail Inbox Viewer (NO MORE BLACK BOX!) */}
          {(google?.connected || gmailPage.total > 0) && (
            <div className="in-inbox-panel">
              <div className="in-inbox-head">
                <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
                  <strong className="small">已同步的 Gmail 邮件（共 {gmailPage.total} 封）</strong>
                  {gmailPage.extractedCount > 0 && <Tag tone="success">已提炼记忆 {gmailPage.extractedCount}</Tag>}
                  {gmailPage.processingCount > 0 && <Tag tone="info">处理中 {gmailPage.processingCount}</Tag>}
                  {gmailPage.failedCount > 0 && <Tag tone="danger">异常 {gmailPage.failedCount}</Tag>}
                </div>
                <Button size="sm" variant="quiet" disabled={gmailLoading} onClick={() => void loadGmailMessages()}>
                  <RefreshCw size={12} /> 刷新列表
                </Button>
              </div>

              <div className="in-inbox-toolbar">
                <div className="in-search-wrap grow">
                  <Search size={14} className="muted" />
                  <input
                    className="input"
                    placeholder="搜索已同步邮件的主题、发件人或正文…"
                    value={gmailSearch}
                    onChange={(e) => setGmailSearch(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter') void loadGmailMessages({ q: gmailSearch })
                    }}
                  />
                </div>
                {connectedAccounts.length > 1 && (
                  <div style={{ minWidth: 180 }}>
                    <Select
                      label="按账号筛选"
                      value={gmailAccountFilter}
                      onChange={(v) => {
                        setGmailAccountFilter(v)
                        void loadGmailMessages({ account: v })
                      }}
                      options={[
                        { value: '', label: '全部 Google 账号' },
                        ...connectedAccounts.map((a) => ({ value: a.email, label: a.email })),
                      ]}
                    />
                  </div>
                )}
                <Button size="sm" onClick={() => void loadGmailMessages({ q: gmailSearch })}>搜索</Button>
              </div>

              <div className="in-chip-row" role="group" aria-label="邮件处理状态筛选">
                {EMAIL_STATUS_FILTERS.map((f) => (
                  <button
                    key={f.value || 'all'}
                    type="button"
                    className={`in-chip${gmailStatusFilter === f.value ? ' active' : ''}`}
                    onClick={() => {
                      setGmailStatusFilter(f.value)
                      void loadGmailMessages({ status: f.value })
                    }}
                  >
                    {f.label}
                  </button>
                ))}
              </div>

              {gmailLoading ? (
                <div className="row muted small" style={{ padding: '12px 0' }}>
                  <Spinner /> 正在读取已同步邮件…
                </div>
              ) : gmailPage.items.length === 0 ? (
                <p className="small muted" style={{ margin: '6px 0 0' }}>
                  {gmailSearch || gmailStatusFilter
                    ? '当前筛选条件下没有匹配的邮件，试试清空关键词或切换状态。'
                    : '还没有同步下来的 Gmail 邮件。点击上方「立即同步 Gmail」即可拉取并查看每封邮件的入库与提炼状态。'}
                </p>
              ) : (
                <div className="in-email-list">
                  {gmailPage.items.map((em: ChannelSourceItem) => (
                    <button
                      key={em.id}
                      type="button"
                      className="in-email-row"
                      onClick={() => setOpenSource({ id: em.id, version: em.version })}
                    >
                      <div className="in-email-head">
                        <strong className="in-email-subject">{em.title || '(无主题邮件)'}</strong>
                        <span className="tiny muted">{formatTimestamp(em.expressedAt, tz)}</span>
                      </div>
                      <div className="tiny muted in-email-from">
                        {em.from ? `发件人：${em.from}` : '发件人未知'}
                        {em.account && connectedAccounts.length > 1 ? ` · 账号：${em.account}` : ''}
                      </div>
                      {em.excerpt && <p className="tiny muted in-email-excerpt">{em.excerpt}</p>}
                      <div className="in-email-meta">
                        {em.memoryCount > 0 ? (
                          <Tag tone="success"><Sparkles size={11} /> 已提炼 {em.memoryCount} 条记忆</Tag>
                        ) : em.jobState === 'processing' ? (
                          <Tag tone="info">后台提炼中</Tag>
                        ) : em.jobState === 'failed' ? (
                          <Tag tone="danger">异常：{em.jobError || '处理未完成'}</Tag>
                        ) : (
                          <Tag tone="neutral"><FileText size={11} /> 原文已入库</Tag>
                        )}
                        {em.attachments && em.attachments.length > 0 && (
                          <Tag tone="neutral">
                            <Paperclip size={11} /> {em.attachments.length} 个附件
                            {em.derivedCount > 0 ? `（已解析 ${em.derivedCount}）` : ''}
                          </Tag>
                        )}
                        {em.gaps && em.gaps.length > 0 && (
                          <Tag tone="warning">部分附件未解析</Tag>
                        )}
                      </div>
                    </button>
                  ))}
                  {gmailPage.next && (
                    <div style={{ textAlign: 'center', marginTop: 6 }}>
                      <Button
                        size="sm"
                        disabled={gmailLoadingMore}
                        onClick={() => void loadGmailMessages({ append: true, cursor: gmailPage.next })}
                      >
                        {gmailLoadingMore ? '加载中…' : '加载更多邮件'}
                      </Button>
                    </div>
                  )}
                </div>
              )}
            </div>
          )}

          {/* Collapsible OAuth client credential setup */}
          <div className="in-subfold">
            <button
              type="button"
              className="btn btn-quiet btn-sm"
              onClick={() => setGConfigOpen((v) => !v)}
            >
              {gConfigOpen ? '收起 OAuth 凭据配置' : google?.configured ? '修改 OAuth 凭据 / 查看回调地址' : '展开配置 Google OAuth 凭据'}
            </button>
            {gConfigOpen && (
              <div className="stack-sm" style={{ marginTop: 10 }}>
                {google?.redirectUri && (
                  <div className="in-redirect-box">
                    <span className="tiny muted">回调地址（复制到 Google Cloud Console → 授权重定向 URI）：</span>
                    <div className="row" style={{ gap: 6, marginTop: 4 }}>
                      <code className="tiny grow" style={{ overflowWrap: 'anywhere' }}>{google.redirectUri}</code>
                      <Button
                        size="sm"
                        variant="quiet"
                        onClick={() => {
                          void navigator.clipboard?.writeText(google.redirectUri)
                          toast.show('已复制回调地址')
                        }}
                      >
                        <Copy size={12} /> 复制
                      </Button>
                    </div>
                  </div>
                )}
                <div className="hub-form-grid">
                  <label className="field">
                    <span className="tiny muted">Google Client ID</span>
                    <input
                      className="input"
                      placeholder="xxx.apps.googleusercontent.com"
                      value={gClientId}
                      onChange={(e) => setGClientId(e.target.value)}
                    />
                  </label>
                  <label className="field">
                    <span className="tiny muted">Google Client Secret（服务端 0600 加密权限存储）</span>
                    <input
                      className="input"
                      type="password"
                      placeholder="GOCSPX-..."
                      value={gClientSecret}
                      onChange={(e) => setGClientSecret(e.target.value)}
                    />
                  </label>
                </div>
                <div>
                  <Button size="sm" variant="primary" disabled={gBusy} onClick={() => void saveGoogleConfig()}>
                    保存 Google 配置
                  </Button>
                </div>
              </div>
            )}
          </div>
        </div>
      </section>

      {/* 2. Active Connectors List (Full CRUD + Inspect + Test + Live Polling) */}
      <section className="in-card">
        <div className="in-card-head">
          <div className="in-card-title">
            <span className="in-icon-badge"><Radio size={17} /></span>
            <div>
              <h2>已配置的持续接入通道（{connections.length}）</h2>
              <p className="small muted">支持查看已同步明细、在线测试连通、编辑参数、暂停/恢复与删除，同步状态自动实时刷新。</p>
            </div>
          </div>
        </div>

        {connections.length === 0 ? (
          <p className="small muted" style={{ margin: '4px 0 0' }}>还没有配置持续同步通道。在下方添加一个日历订阅、IMAP 邮箱或外部应用推送即可开始。</p>
        ) : (
          <div className="in-conn-list">
            {connections.map((c) => {
              const imapMailbox = typeof c.config?.mailbox === 'string' && c.config.mailbox ? c.config.mailbox : ''
              const isPullable = c.kind === 'poll' || c.kind === 'folder' || c.kind === 'email_imap' || c.kind === 'calendar_ics' || (c.kind === 'yufolo' && Boolean(c.url))
              return (
                <div key={c.id} className="in-conn-row">
                  <div className="grow" style={{ minWidth: 0 }}>
                    <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                      <strong>{c.name}</strong>
                      <Tag tone="info">{KIND_LABELS[c.kind] ?? c.kind}</Tag>
                      <Tag tone={c.error ? 'danger' : c.status === 'syncing' || c.status === 'queued' ? 'info' : c.enabled ? 'success' : 'neutral'}>
                        {c.enabled ? (STATUS_LABELS[c.status] ?? c.status) : '已暂停'}
                      </Tag>
                    </div>
                    <div className="tiny muted" style={{ marginTop: 4, overflowWrap: 'anywhere' }}>
                      已导入 {c.imported} 条
                      {c.last_sync ? ` · 最近同步 ${formatTimestamp(c.last_sync, tz)}` : ''}
                      {c.url ? ` · ${c.url}` : ''}
                      {imapMailbox ? ` · 文件夹 ${imapMailbox}` : ''}
                      {c.folder ? ` · 目录 PCAS_INBOX_DIR/${c.folder}` : ''}
                    </div>
                    {c.error && <p className="form-error" role="alert" style={{ marginTop: 4 }}>同步异常：{c.error}</p>}
                    {c.gaps?.length > 0 && <p className="tiny muted" style={{ marginTop: 2 }}>{c.gaps.join('；')}</p>}
                  </div>
                  <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                    <Button size="sm" variant="quiet" onClick={() => setInspectConn(c)}>
                      <Eye size={13} /> 查看已同步
                    </Button>
                    {isPullable && c.enabled && (
                      <Button size="sm" disabled={connBusy || c.status === 'syncing'} onClick={() => void syncConnector(c)}>
                        <RefreshCw size={13} /> 同步
                      </Button>
                    )}
                    <Button size="sm" variant="quiet" disabled={connBusy} onClick={() => openEditConnector(c)}>
                      <Pencil size={13} /> 编辑
                    </Button>
                    <Button size="sm" variant="quiet" disabled={connBusy} onClick={() => void toggleConnector(c)}>
                      {c.enabled ? '暂停' : '恢复'}
                    </Button>
                    <Button size="sm" variant="quiet" disabled={connBusy} onClick={() => setDeleteConn(c)} aria-label={`删除 ${c.name}`}>
                      <Trash2 size={13} /> 删除
                    </Button>
                  </div>
                </div>
              )
            })}
          </div>
        )}

        {/* Unified Add Connector Fold */}
        <div style={{ marginTop: 12 }}>
          <Fold title="新增实时接入通道（日历订阅 / 邮箱 IMAP / Webhook / 轮询 / 目录）" summary="支持学校课表 webcal://（含周期重复展开）、任意 IMAP 文件夹、实时测试连通">
            <div className="stack-sm" style={{ paddingTop: 8 }}>
              <div className="hub-form-grid">
                <label className="field">
                  <span className="tiny muted">接入方式</span>
                  <Select
                    label="接入方式"
                    value={connKind}
                    onChange={(v) => {
                      setConnKind(v)
                      setConnTestRes(null)
                    }}
                    options={[
                      { value: 'calendar_ics', label: '日历订阅（ICS / webcal://）', hint: '0 Token 定时同步课表与周期重复日程进冲突雷达' },
                      { value: 'email_imap', label: '邮箱直连（TLS IMAP）', hint: '支持自定义文件夹，按 UID 增量拉取邮件' },
                      { value: 'webhook', label: '外部应用推送（Webhook）', hint: '签发只写 Bearer Token，由对方主动推送' },
                      { value: 'poll', label: '定时读取 HTTP 数据源', hint: '定时按游标拉取标准 JSON 记录（SSRF 防护）' },
                      { value: 'folder', label: '服务器本地收件目录', hint: '自动扫描 PCAS_INBOX_DIR 下的新文件' },
                    ]}
                  />
                </label>
                <label className="field">
                  <span className="tiny muted">通道名称</span>
                  <input className="input" placeholder="例如：学校课表 ICS / 导师邮箱" value={connName} onChange={(e) => setConnName(e.target.value)} maxLength={200} />
                </label>

                {(connKind === 'calendar_ics' || connKind === 'poll') && (
                  <>
                    <label className="field">
                      <span className="tiny muted">{connKind === 'calendar_ics' ? 'ICS / webcal 订阅地址' : '数据源 HTTP 地址'}</span>
                      <input className="input" placeholder="https://... 或 webcal://..." value={connUrl} onChange={(e) => setConnUrl(e.target.value)} />
                    </label>
                    <label className="field">
                      <span className="tiny muted">凭据环境变量名（可选，须以 PCAS_CONNECTOR_ 开头）</span>
                      <input className="input" placeholder="PCAS_CONNECTOR_CAL_TOKEN" value={connTokenEnv} onChange={(e) => setConnTokenEnv(e.target.value)} />
                    </label>
                  </>
                )}

                {connKind === 'email_imap' && (
                  <>
                    <label className="field">
                      <span className="tiny muted">IMAP 主机</span>
                      <input className="input" placeholder="imap.gmail.com" value={connHost} onChange={(e) => setConnHost(e.target.value)} />
                    </label>
                    <label className="field">
                      <span className="tiny muted">登录邮箱账号</span>
                      <input className="input" placeholder="me@university.edu" value={connUser} onChange={(e) => setConnUser(e.target.value)} />
                    </label>
                    <label className="field">
                      <span className="tiny muted">TLS 端口</span>
                      <input className="input" value={connPort} onChange={(e) => setConnPort(e.target.value)} />
                    </label>
                    <label className="field">
                      <span className="tiny muted">同步文件夹（Mailbox）</span>
                      <input className="input" placeholder="INBOX" value={connMailbox} onChange={(e) => setConnMailbox(e.target.value)} />
                    </label>
                    <label className="field">
                      <span className="tiny muted">密码环境变量名（必填，PCAS_CONNECTOR_*）</span>
                      <input className="input" placeholder="PCAS_CONNECTOR_IMAP_PASS" value={connTokenEnv} onChange={(e) => setConnTokenEnv(e.target.value)} />
                    </label>
                  </>
                )}

                {connKind !== 'webhook' && (
                  <label className="field">
                    <span className="tiny muted">同步间隔（秒）</span>
                    <Stepper label="同步间隔" min={15} max={86400} value={connInterval} onChange={setConnInterval} />
                  </label>
                )}
              </div>

              {connTestRes && (
                <div className={connTestRes.ok ? 'in-status-note' : 'callout callout-danger'} role="status">
                  <div>
                    <strong>{connTestRes.ok ? '连通测试通过' : '连通测试未通过'}</strong>
                    {connTestRes.latencyMs > 0 ? `（${connTestRes.latencyMs} ms）` : ''}：{connTestRes.message}
                  </div>
                  {connTestRes.samples && connTestRes.samples.length > 0 && (
                    <div className="tiny" style={{ marginTop: 4 }}>示例内容：{connTestRes.samples.join(' / ')}</div>
                  )}
                </div>
              )}

              <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
                <Button size="sm" variant="quiet" disabled={connTestBusy || connBusy} onClick={() => void testNewConnector()}>
                  <FlaskConical size={14} /> {connTestBusy ? '测试中…' : '测试连通'}
                </Button>
                <Button size="sm" variant="primary" disabled={connBusy || !connName.trim()} onClick={() => void createConnector()}>
                  <Plus size={14} /> 添加实时接入
                </Button>
              </div>

              {webhookCred && (
                <div className="callout stack-sm">
                  <strong>Webhook 密钥仅显示这一次，请立即保存到发送端：</strong>
                  <code className="tiny" style={{ overflowWrap: 'anywhere' }}>{window.location.origin}/v1/connectors/{webhookCred.id}/records</code>
                  <code className="tiny" style={{ overflowWrap: 'anywhere' }}>Authorization: Bearer {webhookCred.token}</code>
                  <div>
                    <Button size="sm" onClick={() => setWebhookCred(null)}>已保存，隐藏密钥</Button>
                  </div>
                </div>
              )}
            </div>
          </Fold>
        </div>
      </section>

      {/* Subtle shortcut reminder for Telegram */}
      <div className="in-tip-banner">
        <CalendarDays size={15} />
        <span className="small muted">想把 Telegram 变成随身 0-Token 助手（直接发定位打卡、丢 `.ics`/`.eml` 文件、一句话记待办）？去 <a href="/settings?tab=general">设置 → 通知与 Telegram</a> 绑定机器人即可。</span>
      </div>

      {/* Modals & Drawers */}
      {openSource && (
        <SourceSheet
          id={openSource.id}
          version={openSource.version}
          onClose={() => setOpenSource(null)}
        />
      )}

      {inspectConn && (
        <ChannelItemsSheet
          connection={inspectConn}
          onClose={() => setInspectConn(null)}
        />
      )}

      {editConn && (
        <Modal
          title={`编辑接入通道 · ${editConn.name}`}
          onClose={() => setEditConn(null)}
          onSubmit={() => void saveEditConnector()}
          actions={
            <>
              <Button variant="quiet" type="button" disabled={connTestBusy || connBusy} onClick={() => void testEditConnector()}>
                <FlaskConical size={13} /> {connTestBusy ? '测试中…' : '测试连通'}
              </Button>
              <Button variant="quiet" type="button" onClick={() => setEditConn(null)}>取消</Button>
              <Button variant="primary" type="submit" disabled={connBusy || !editName.trim()}>保存修改</Button>
            </>
          }
        >
          <div className="hub-form-grid">
            <label className="field">
              <span className="tiny muted">通道名称</span>
              <input className="input" value={editName} onChange={(e) => setEditName(e.target.value)} maxLength={200} />
            </label>
            {editConn.kind !== 'webhook' && (
              <label className="field">
                <span className="tiny muted">同步间隔（秒）</span>
                <Stepper label="同步间隔" min={15} max={86400} value={editInterval} onChange={setEditInterval} />
              </label>
            )}
            {(editConn.kind === 'calendar_ics' || editConn.kind === 'poll' || editConn.kind === 'yufolo') && (
              <>
                <label className="field">
                  <span className="tiny muted">地址 URL</span>
                  <input className="input" value={editUrl} onChange={(e) => setEditUrl(e.target.value)} />
                </label>
                <label className="field">
                  <span className="tiny muted">凭据环境变量名（可选）</span>
                  <input className="input" value={editTokenEnv} onChange={(e) => setEditTokenEnv(e.target.value)} />
                </label>
              </>
            )}
            {editConn.kind === 'email_imap' && (
              <>
                <label className="field">
                  <span className="tiny muted">IMAP 主机</span>
                  <input className="input" value={editHost} onChange={(e) => setEditHost(e.target.value)} />
                </label>
                <label className="field">
                  <span className="tiny muted">邮箱账号</span>
                  <input className="input" value={editUser} onChange={(e) => setEditUser(e.target.value)} />
                </label>
                <label className="field">
                  <span className="tiny muted">TLS 端口</span>
                  <input className="input" value={editPort} onChange={(e) => setEditPort(e.target.value)} />
                </label>
                <label className="field">
                  <span className="tiny muted">同步文件夹（Mailbox）</span>
                  <input className="input" value={editMailbox} onChange={(e) => setEditMailbox(e.target.value)} />
                </label>
                <label className="field">
                  <span className="tiny muted">密码环境变量名</span>
                  <input className="input" value={editTokenEnv} onChange={(e) => setEditTokenEnv(e.target.value)} />
                </label>
              </>
            )}
          </div>
          {editTestRes && (
            <div className={editTestRes.ok ? 'in-status-note' : 'callout callout-danger'} role="status">
              <strong>{editTestRes.ok ? '连通测试通过' : '连通测试未通过'}</strong>：{editTestRes.message}
            </div>
          )}
        </Modal>
      )}

      {deleteConn && (
        <ConfirmModal
          title={`删除「${deleteConn.name}」？`}
          confirm="确认删除"
          cancel="保留"
          onConfirm={confirmDeleteConnector}
          onClose={() => setDeleteConn(null)}
        >
          <p className="small muted" style={{ margin: 0 }}>
            将停止该通道的定时同步并删除其配置；此前已经导入的邮件原文和提炼出的记忆会 100% 保留。
          </p>
        </ConfirmModal>
      )}

      {disconnectTarget && (
        <ConfirmModal
          title={disconnectTarget === '__ALL__' ? '断开 Google 账号？' : `断开 ${disconnectTarget}？`}
          confirm="确认断开"
          cancel="留着"
          onConfirm={confirmDisconnectGoogle}
          onClose={() => setDisconnectTarget(null)}
        >
          <p className="small muted" style={{ margin: 0 }}>
            将吊销服务端保存的 Google 授权令牌并停止自动同步；已经同步下来的邮件原文和记忆会 100% 保留。
          </p>
        </ConfirmModal>
      )}
    </div>
  )
}
