import { useEffect, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import {
  Activity,
  AlertTriangle,
  ArrowUpRight,
  CalendarDays,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Copy,
  Cpu,
  FolderKanban,
  Headphones,
  LogOut,
  Mail,
  MapPin,
  MessageSquare,
  Mic,
  MicOff,
  Plus,
  Radio,
  RefreshCw,
  Settings2,
  ShieldCheck,
  Smartphone,
  Sparkles,
  Trash2,
  Zap,
} from 'lucide-react'
import { Button, Switch, Tag } from '../components/ui'
import { formatTimestamp } from '../domain/time'
import { api } from '../store/api'
import { useStore } from '../store/context'
import { useShell } from '../store/shell'
import { useToast } from '../store/toast'
import '../styles/inputs.css'

type InputsTab = 'connectors' | 'sensors' | 'calendar' | 'models'

interface ConnectionItem {
  id: string
  name: string
  kind: string
  url?: string
  token_env?: string
  enabled: boolean
  version: number
  interval_seconds: number
  status: string
  imported: number
  error?: string
  gaps: string[]
  last_sync?: string
  config?: Record<string, unknown>
}

interface SignalRecord {
  id: string
  kind: string
  occurredAt: string
  endedAt?: string
  placeId?: string
  placeName?: string
  payload: Record<string, unknown>
}

interface SignalTimeline {
  counts: Record<string, number>
  total: number
  items: SignalRecord[]
}

interface GeofenceEntry {
  entityId: string
  name: string
  lat: number
  lng: number
  radiusM: number
  address?: string
}

interface ProactiveSuggestion {
  id: string
  kind: string
  title: string
  reason: string
  placeName?: string
  projectId?: string
  taskId?: string
  status: string
  createdAt: string
}

interface CalendarEventView {
  id: string
  uid: string
  title: string
  location?: string
  description?: string
  startsAt: string
  endsAt: string
  allDay: boolean
  status: string
}

interface CalendarConflict {
  id: string
  leftTitle: string
  leftKind: string
  rightTitle: string
  rightKind: string
  overlapStart: string
  overlapEnd: string
  overlapMinutes: number
  summary: string
}

interface CalendarView {
  from: string
  to: string
  events: CalendarEventView[]
  conflicts: CalendarConflict[]
}

interface PoolProviderView {
  id: string
  name: string
  protocol: string
  base_url?: string
  model: string
  tier: string
  local: boolean
  uncensored: boolean
  vision: boolean
  search: boolean
  input_cny_per_million: number
  output_cny_per_million: number
  cost_mode: string
  enabled: boolean
  available: boolean
  key_configured: boolean
  managed: boolean
}

interface RoutingPolicy {
  auto_enabled: boolean
  budget_downgrade_pct: number
  prefer_local_background: boolean
  secretary_provider?: string
  deputy_provider?: string
  background_provider?: string
  private_provider?: string
}

interface SelectionDecision {
  role: string
  provider_id: string
  provider_name: string
  model: string
  tier: string
  local: boolean
  reason: string
  fallback_used: boolean
  candidates_count: number
}

interface PoolStatus {
  editable: boolean
  providers: PoolProviderView[]
  routing: RoutingPolicy
  previews: SelectionDecision[]
}

interface EmailImportResult {
  email: { subject: string; from: string; date: string; attachments?: string[] }
  proposal: {
    detected: boolean
    projectTitle: string
    taskTitle: string
    dueAt?: string
    startDate?: string
    estimatedHours?: number
    effortReason?: string
    materials?: string[]
    reason: string
  }
  projectId?: string
  taskId?: string
}

interface GoogleStatusView {
  configured: boolean
  envConfigured: boolean
  clientId?: string
  secretConfigured: boolean
  connected: boolean
  email?: string
  scopes?: string[]
  gmailQuery: string
  syncCalendar: boolean
  autoCreateStudio: boolean
  lastSyncAt?: string
  lastSyncImported: number
  lastError?: string
  redirectUri: string
}

interface GoogleSyncResult {
  fetched: number
  imported: number
  duplicates: number
  studiosCreated: number
  calendarEvents: number
  calendarWarning?: string
  proposals?: Array<{ detected: boolean; projectTitle: string; dueAt?: string; startDate?: string }>
  status: GoogleStatusView
}

function GoogleLogoIcon() {
  return (
    <svg width="18" height="18" viewBox="0 0 18 18" aria-hidden="true" style={{ flexShrink: 0 }}>
      <path fill="#4285F4" d="M17.64 9.2c0-.637-.057-1.251-.164-1.84H9v3.481h4.844a4.14 4.14 0 0 1-1.796 2.716v2.259h2.908c1.702-1.567 2.684-3.875 2.684-6.615Z" />
      <path fill="#34A853" d="M9 18c2.43 0 4.467-.806 5.956-2.18l-2.908-2.259c-.806.54-1.837.86-3.048.86-2.344 0-4.328-1.584-5.036-3.711H.957v2.332A8.997 8.997 0 0 0 9 18Z" />
      <path fill="#FBBC05" d="M3.964 10.71A5.41 5.41 0 0 1 3.682 9c0-.593.102-1.17.282-1.71V4.958H.957A8.996 8.996 0 0 0 0 9c0 1.452.348 2.827.957 4.042l3.007-2.332Z" />
      <path fill="#EA4335" d="M9 3.58c1.321 0 2.508.454 3.44 1.345l2.582-2.58C13.463.891 11.426 0 9 0A8.997 8.997 0 0 0 .957 4.958L3.964 7.29C4.672 5.163 6.656 3.58 9 3.58Z" />
    </svg>
  )
}

const connectorKindMeta: Record<string, { label: string; tone: 'blue' | 'purple' | 'green' | 'orange' }> = {
  email_imap: { label: '邮件 IMAP', tone: 'blue' },
  calendar_ics: { label: '日历 ICS', tone: 'orange' },
  yufolo: { label: 'Yufolo 转录', tone: 'purple' },
  im: { label: 'IM 桥接', tone: 'green' },
  phone: { label: '手机/屏幕信号', tone: 'blue' },
  webhook: { label: 'Webhook', tone: 'purple' },
  poll: { label: 'HTTP 轮询', tone: 'blue' },
  folder: { label: '收件文件夹', tone: 'green' },
}

const signalKindLabels: Record<string, { label: string; tone: 'blue' | 'purple' | 'green' | 'orange' }> = {
  location: { label: '位置', tone: 'blue' },
  calendar: { label: '日历', tone: 'orange' },
  audio_session: { label: '语音/转录', tone: 'purple' },
  screen: { label: '屏幕专注', tone: 'green' },
  mood: { label: '心情', tone: 'purple' },
  spend: { label: '消费', tone: 'orange' },
  activity: { label: '日常活动', tone: 'green' },
}

const tierLabels: Record<string, string> = {
  local: '本地隐私',
  fast: '轻量快',
  balanced: '均衡主力',
  reasoning: '强推理',
}

const roleLabels: Record<string, string> = {
  secretary: '日常秘书对话',
  deputy: '副手深度工作',
  background: '后台记忆整理',
  private: '隐私/本地任务',
}

const MODEL_PRESETS = [
  { label: 'Ollama 本地免费', id: 'ollama-local', name: 'Ollama 本地模型', protocol: 'openai', base_url: 'http://host.docker.internal:11434/v1', model: 'qwen2.5:14b', tier: 'local', local: true, uncensored: true, input: 0, output: 0, cost_mode: 'free' },
  { label: 'DeepSeek 轻量', id: 'deepseek-chat', name: 'DeepSeek Chat', protocol: 'openai', base_url: 'https://api.deepseek.com/v1', model: 'deepseek-chat', tier: 'fast', local: false, uncensored: false, input: 1, output: 2, cost_mode: 'paid' },
  { label: 'DeepSeek 强推理', id: 'deepseek-reasoner', name: 'DeepSeek R1', protocol: 'openai', base_url: 'https://api.deepseek.com/v1', model: 'deepseek-reasoner', tier: 'reasoning', local: false, uncensored: false, input: 4, output: 16, cost_mode: 'paid' },
  { label: 'OpenRouter 无审查', id: 'openrouter-uncensored', name: 'OpenRouter Uncensored', protocol: 'openai', base_url: 'https://openrouter.ai/api/v1', model: 'cognitivecomputations/dolphin-mistral-24b-venice-edition:free', tier: 'balanced', local: false, uncensored: true, input: 0, output: 0, cost_mode: 'free' },
] as const

export function InputsPage() {
  const { state, refresh } = useStore()
  const { prefill } = useShell()
  const toast = useToast()
  const [params, setParams] = useSearchParams()
  const tz = state.settings.timezone ?? 'UTC'

  const rawTab = params.get('tab')
  const tab: InputsTab = rawTab === 'sensors' || rawTab === 'calendar' || rawTab === 'models' ? rawTab : 'connectors'
  const setTab = (next: InputsTab) => setParams({ tab: next }, { replace: true })

  // Shared loaded state
  const [connections, setConnections] = useState<ConnectionItem[]>([])
  const [signals, setSignals] = useState<SignalTimeline>({ counts: {}, total: 0, items: [] })
  const [geofences, setGeofences] = useState<GeofenceEntry[]>([])
  const [suggestions, setSuggestions] = useState<ProactiveSuggestion[]>([])
  const [calendar, setCalendar] = useState<CalendarView>({ from: '', to: '', events: [], conflicts: [] })
  const [pool, setPool] = useState<PoolStatus | null>(null)
  const [googleStatus, setGoogleStatus] = useState<GoogleStatusView | null>(null)
  const [gClientId, setGClientId] = useState('')
  const [gClientSecret, setGClientSecret] = useState('')
  const [gQuery, setGQuery] = useState('newer_than:30d -category:promotions -category:social')
  const [gSyncCal, setGSyncCal] = useState(false)
  const [gAutoStudio, setGAutoStudio] = useState(true)
  const [gSetupOpen, setGSetupOpen] = useState<boolean | null>(null)
  const [gBusy, setGBusy] = useState(false)
  const [gSyncBusy, setGSyncBusy] = useState(false)
  const [gSyncResult, setGSyncResult] = useState<GoogleSyncResult | null>(null)
  const [reloadTick, setReloadTick] = useState(0)
  const triggerReload = () => setReloadTick((n) => n + 1)

  useEffect(() => {
    const googleFlag = params.get('google')
    if (!googleFlag) return
    if (googleFlag === 'connected') {
      toast.show('Google 账号已连接！现在可以一键同步 Gmail 邮件。')
    } else if (googleFlag === 'error') {
      const reason = params.get('reason') ?? 'oauth_failed'
      toast.show(`Google 授权未完成（${reason}），请检查重定向 URI 与凭据后重试`)
    }
    setParams({ tab: 'connectors' }, { replace: true })
  }, [params, setParams, toast])

  useEffect(() => {
    let alive = true
    Promise.allSettled([
      api<ConnectionItem[]>('/v1/connectors'),
      api<SignalTimeline>('/v1/signals?limit=40'),
      api<{ items: GeofenceEntry[] }>('/v1/places/geofences'),
      api<{ items: ProactiveSuggestion[] }>('/v1/workspace/suggestions?status=active'),
      api<CalendarView>('/v1/workspace/calendar?days=14'),
      api<PoolStatus>('/v1/models/pool'),
      api<GoogleStatusView>('/v1/connectors/google/status'),
    ]).then(([cRes, sRes, gRes, sugRes, calRes, pRes, goRes]) => {
      if (!alive) return
      if (cRes.status === 'fulfilled') setConnections(cRes.value ?? [])
      if (sRes.status === 'fulfilled') setSignals(sRes.value)
      if (gRes.status === 'fulfilled') setGeofences(gRes.value.items ?? [])
      if (sugRes.status === 'fulfilled') setSuggestions(sugRes.value.items ?? [])
      if (calRes.status === 'fulfilled') setCalendar(calRes.value)
      if (pRes.status === 'fulfilled') setPool(pRes.value)
      if (goRes.status === 'fulfilled') {
        const gv = goRes.value
        setGoogleStatus(gv)
        setGClientId((prev) => prev || gv.clientId || '')
        setGQuery(gv.gmailQuery || 'newer_than:30d -category:promotions -category:social')
        setGSyncCal(gv.syncCalendar)
        setGAutoStudio(gv.autoCreateStudio)
      }
    })
    return () => {
      alive = false
    }
  }, [reloadTick])

  // Connector creation state
  const [connKind, setConnKind] = useState<'email_imap' | 'calendar_ics' | 'yufolo' | 'im' | 'phone'>('email_imap')
  const [connName, setConnName] = useState('')
  const [connURL, setConnURL] = useState('')
  const [connTokenEnv, setConnTokenEnv] = useState('')
  const [imapHost, setImapHost] = useState('imap.gmail.com')
  const [imapPort, setImapPort] = useState('993')
  const [imapUser, setImapUser] = useState('')
  const [imapBox, setImapBox] = useState('INBOX')
  const [issuedCred, setIssuedCred] = useState<{ id: string; kind: string; token: string } | null>(null)
  const [connBusy, setConnBusy] = useState(false)

  // Email auto-studio import state
  const [emailFrom, setEmailFrom] = useState('')
  const [emailSubject, setEmailSubject] = useState('')
  const [emailBody, setEmailBody] = useState('')
  const [emailAtts, setEmailAtts] = useState('')
  const [emailAutoStudio, setEmailAutoStudio] = useState(true)
  const [emailResult, setEmailResult] = useState<EmailImportResult | null>(null)
  const [emailBusy, setEmailBusy] = useState(false)

  // Sensors / Geofence / Voice state
  const [sigFilter, setSigFilter] = useState<string>('')
  const [gfName, setGfName] = useState('')
  const [gfLat, setGfLat] = useState('')
  const [gfLng, setGfLng] = useState('')
  const [gfRadius, setGfRadius] = useState('180')
  const [gfAddress, setGfAddress] = useState('')
  const [recording, setRecording] = useState(false)
  const recorderRef = useRef<MediaRecorder | null>(null)
  const [quickSignalKind, setQuickSignalKind] = useState<'mood' | 'screen' | 'spend' | 'activity'>('mood')
  const [quickSignalNote, setQuickSignalNote] = useState('')

  // Calendar .ics direct import
  const [icsDraft, setIcsDraft] = useState('')
  const [icsBusy, setIcsBusy] = useState(false)

  // Multi-model pool & routing state
  const [simBudgetHigh, setSimBudgetHigh] = useState(false)
  const [simPreviews, setSimPreviews] = useState<SelectionDecision[] | null>(null)
  const [mpId, setMpId] = useState('')
  const [mpName, setMpName] = useState('')
  const [mpProtocol, setMpProtocol] = useState<'openai' | 'responses' | 'anthropic'>('openai')
  const [mpBase, setMpBase] = useState('')
  const [mpModel, setMpModel] = useState('')
  const [mpKey, setMpKey] = useState('')
  const [mpTier, setMpTier] = useState<'local' | 'fast' | 'balanced' | 'reasoning'>('balanced')
  const [mpLocal, setMpLocal] = useState(false)
  const [mpUncensored, setMpUncensored] = useState(false)
  const [mpInPrice, setMpInPrice] = useState('1')
  const [mpOutPrice, setMpOutPrice] = useState('4')
  const [mpBusy, setMpBusy] = useState(false)

  useEffect(() => {
    if (!simBudgetHigh) {
      return
    }
    let alive = true
    Promise.all([
      api<SelectionDecision>('/v1/models/routing/preview', { role: 'secretary', budget_utilization: 0.88 }),
      api<SelectionDecision>('/v1/models/routing/preview', { role: 'deputy', budget_utilization: 0.88 }),
      api<SelectionDecision>('/v1/models/routing/preview', { role: 'background', budget_utilization: 0.88 }),
      api<SelectionDecision>('/v1/models/routing/preview', { role: 'private', budget_utilization: 0.88, prefer_local: true }),
    ]).then((list) => {
      if (alive) setSimPreviews(list)
    }).catch(() => {})
    return () => {
      alive = false
    }
  }, [simBudgetHigh, pool])

  const saveGoogleConfig = async (e: React.FormEvent) => {
    e.preventDefault()
    setGBusy(true)
    try {
      const updated = await api<GoogleStatusView>(
        '/v1/connectors/google/config',
        {
          clientId: gClientId.trim(),
          clientSecret: gClientSecret.trim() || undefined,
          gmailQuery: gQuery.trim(),
          syncCalendar: gSyncCal,
          autoCreateStudio: gAutoStudio,
        },
        'PUT',
      )
      setGoogleStatus(updated)
      setGClientSecret('')
      if (updated.configured) setGSetupOpen(false)
      toast.show('Google OAuth 与 Gmail 同步配置已保存（密钥仅存服务端 0600 文件）')
    } catch (err) {
      toast.show((err as Error).message)
    } finally {
      setGBusy(false)
    }
  }

  const updateGooglePref = async (patch: { syncCalendar?: boolean; autoCreateStudio?: boolean }) => {
    if (patch.syncCalendar !== undefined) setGSyncCal(patch.syncCalendar)
    if (patch.autoCreateStudio !== undefined) setGAutoStudio(patch.autoCreateStudio)
    try {
      const updated = await api<GoogleStatusView>('/v1/connectors/google/config', patch, 'PUT')
      setGoogleStatus(updated)
    } catch (err) {
      toast.show((err as Error).message)
    }
  }

  const startGoogleSignIn = async () => {
    setGBusy(true)
    try {
      const res = await api<{ authUrl: string; redirectUri: string }>('/v1/connectors/google/auth-url', {
        includeCalendar: gSyncCal,
      })
      window.location.assign(res.authUrl)
    } catch (err) {
      toast.show((err as Error).message)
      setGSetupOpen(true)
    } finally {
      setGBusy(false)
    }
  }

  const syncGoogleNow = async () => {
    setGSyncBusy(true)
    try {
      const res = await api<GoogleSyncResult>('/v1/connectors/google/sync', {
        query: gQuery.trim() || undefined,
        syncCalendar: gSyncCal,
        autoCreateStudio: gAutoStudio,
      })
      setGSyncResult(res)
      if (res.status) setGoogleStatus(res.status)
      toast.show(
        `Gmail 同步完成：拉取 ${res.fetched} 封，新入库 ${res.imported} 封${res.studiosCreated > 0 ? `，自动建好 ${res.studiosCreated} 个工作室` : ''}${res.calendarEvents > 0 ? `，更新 ${res.calendarEvents} 条日历` : ''}`,
      )
      await refresh()
      triggerReload()
    } catch (err) {
      toast.show((err as Error).message)
    } finally {
      setGSyncBusy(false)
    }
  }

  const disconnectGoogle = async () => {
    setGBusy(true)
    try {
      const updated = await api<GoogleStatusView>('/v1/connectors/google/connection', undefined, 'DELETE')
      setGoogleStatus(updated)
      setGSyncResult(null)
      toast.show('已断开 Google 授权并吊销令牌（已入库的记忆不受影响）')
    } catch (err) {
      toast.show((err as Error).message)
    } finally {
      setGBusy(false)
    }
  }

  const copyRedirectURI = async () => {
    const uri = googleStatus?.redirectUri || `${window.location.origin}/v1/connectors/google/callback`
    try {
      await navigator.clipboard.writeText(uri)
      toast.show('已复制 Redirect URI')
    } catch {
      toast.show('请手动复制输入框中的 Redirect URI')
    }
  }

  const createNativeConnector = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!connName.trim()) return
    setConnBusy(true)
    try {
      const payload: Record<string, unknown> = {
        name: connName.trim(),
        kind: connKind,
        enabled: true,
        expected_version: 0,
        interval_seconds: connKind === 'email_imap' || connKind === 'calendar_ics' ? 600 : 300,
      }
      if (connKind === 'calendar_ics' || (connKind === 'yufolo' && connURL.trim())) {
        payload.url = connURL.trim()
        if (connTokenEnv.trim()) payload.token_env = connTokenEnv.trim()
      }
      if (connKind === 'email_imap') {
        payload.token_env = connTokenEnv.trim()
        payload.config = { host: imapHost.trim(), port: Number(imapPort) || 993, username: imapUser.trim(), mailbox: imapBox.trim() || 'INBOX' }
      }
      const res = await api<{ connection: ConnectionItem; webhook_token?: string }>('/v1/connectors', payload)
      if (res.webhook_token) {
        setIssuedCred({ id: res.connection.id, kind: res.connection.kind, token: res.webhook_token })
      }
      setConnName('')
      setConnURL('')
      toast.show(`已添加接入通道：${res.connection.name}`)
      triggerReload()
    } catch (err) {
      toast.show((err as Error).message)
    } finally {
      setConnBusy(false)
    }
  }

  const runEmailImport = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!emailSubject.trim() && !emailBody.trim()) return
    setEmailBusy(true)
    try {
      const atts = emailAtts.split(/[,，\n]/).map((s) => s.trim()).filter(Boolean)
      const res = await api<EmailImportResult>('/v1/connectors/email/import', {
        from: emailFrom.trim() || 'course@university.edu',
        subject: emailSubject.trim(),
        body: emailBody.trim(),
        attachments: atts,
        autoCreateStudio: emailAutoStudio,
      })
      setEmailResult(res)
      toast.show(res.projectId ? '邮件已归档并自动准备好工作室！' : '邮件已归档进记忆核心')
      await refresh()
      triggerReload()
    } catch (err) {
      toast.show((err as Error).message)
    } finally {
      setEmailBusy(false)
    }
  }

  const uploadEmlFile = async (file: File) => {
    setEmailBusy(true)
    try {
      const fd = new FormData()
      fd.append('file', file)
      fd.append('autoCreateStudio', emailAutoStudio ? 'true' : 'false')
      const r = await fetch('/v1/connectors/email/import', { method: 'POST', credentials: 'same-origin', body: fd })
      if (!r.ok) throw new Error('邮件文件解析失败')
      const res = (await r.json()) as EmailImportResult
      setEmailResult(res)
      toast.show(res.projectId ? '已解析 .eml 并自动创建工作室！' : '已导入 .eml 邮件')
      await refresh()
      triggerReload()
    } catch (err) {
      toast.show((err as Error).message)
    } finally {
      setEmailBusy(false)
    }
  }

  const saveGeofence = async (e: React.FormEvent) => {
    e.preventDefault()
    const lat = Number(gfLat)
    const lng = Number(gfLng)
    if (!gfName.trim() || Number.isNaN(lat) || Number.isNaN(lng)) {
      toast.show('请填写地点名称和有效经纬度')
      return
    }
    try {
      const created = await api<GeofenceEntry>('/v1/places/geofences', {
        name: gfName.trim(),
        lat,
        lng,
        radiusM: Number(gfRadius) || 180,
        address: gfAddress.trim(),
      })
      setGfName('')
      setGfAddress('')
      toast.show(`地理围栏已保存：${created.name}（半径 ${created.radiusM}m）`)
      triggerReload()
    } catch (err) {
      toast.show((err as Error).message)
    }
  }

  const pushLocationSignal = async (lat: number, lng: number, label?: string) => {
    try {
      const res = await api<{ matchedPlaces: GeofenceEntry[]; newSuggestions: ProactiveSuggestion[] }>('/v1/signals', {
        kind: 'location',
        payload: { lat, lng, source: label ?? 'web-companion' },
      })
      if (res.newSuggestions?.length) {
        toast.show(res.newSuggestions[0].title)
      } else if (res.matchedPlaces?.length) {
        toast.show(`已定位签到：${res.matchedPlaces[0].name}`)
      } else {
        toast.show('已记录 0-LLM 位置信号（未命中已配置围栏）')
      }
      triggerReload()
    } catch (err) {
      toast.show((err as Error).message)
    }
  }

  const checkinBrowserGPS = () => {
    if (!navigator.geolocation) {
      toast.show('当前浏览器不支持 GPS 定位，可使用下方围栏模拟测试')
      return
    }
    navigator.geolocation.getCurrentPosition(
      (pos) => {
        setGfLat(pos.coords.latitude.toFixed(6))
        setGfLng(pos.coords.longitude.toFixed(6))
        void pushLocationSignal(pos.coords.latitude, pos.coords.longitude, 'browser-gps')
      },
      () => toast.show('未获取到定位权限，可先在下方保存围栏并用「模拟到达」测试'),
      { timeout: 8000 },
    )
  }

  const toggleVoiceCapture = async () => {
    if (recording && recorderRef.current) {
      recorderRef.current.stop()
      setRecording(false)
      return
    }
    if (!navigator.mediaDevices?.getUserMedia) {
      toast.show('当前环境不支持麦克风录音')
      return
    }
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true })
      const mr = new MediaRecorder(stream)
      const chunks: Blob[] = []
      mr.ondataavailable = (ev) => {
        if (ev.data.size > 0) chunks.push(ev.data)
      }
      mr.onstop = async () => {
        stream.getTracks().forEach((t) => t.stop())
        const blob = new Blob(chunks, { type: mr.mimeType || 'audio/webm' })
        await api('/v1/signals', {
          kind: 'audio_session',
          payload: { bytes: blob.size, mimeType: blob.type, source: 'web-mic' },
        })
        try {
          const fd = new FormData()
          fd.append('audio', blob, 'voice-note.webm')
          const tr = await fetch('/v1/workspace/transcribe', { method: 'POST', credentials: 'same-origin', body: fd })
          if (tr.ok) {
            const data = (await tr.json()) as { text?: string }
            if (data.text) {
              prefill('desk', data.text)
              toast.show('语音已转写并填入首页秘书输入框')
              triggerReload()
              return
            }
          }
        } catch {
          // Transcription provider may not be configured; signal is already saved.
        }
        toast.show('已记录语音会话信号（如需自动转文字，请在模型配置中连接转写模型）')
        triggerReload()
      }
      recorderRef.current = mr
      mr.start()
      setRecording(true)
    } catch {
      toast.show('麦克风权限被拒绝或设备不可用')
    }
  }

  const recordQuickSignal = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!quickSignalNote.trim()) return
    try {
      await api('/v1/signals', {
        kind: quickSignalKind,
        payload: { note: quickSignalNote.trim(), source: 'quick-log' },
      })
      setQuickSignalNote('')
      toast.show('已写入 0-LLM 多模态信号')
      triggerReload()
    } catch (err) {
      toast.show((err as Error).message)
    }
  }

  const importICS = async (icsText: string) => {
    if (!icsText.trim()) return
    setIcsBusy(true)
    try {
      const res = await api<{ imported: number; events: CalendarEventView[]; conflicts: CalendarConflict[] }>('/v1/connectors/calendar/import', {
        ics: icsText,
        timezone: tz,
      })
      setCalendar((prev) => ({ ...prev, events: res.events, conflicts: res.conflicts }))
      setIcsDraft('')
      toast.show(`已同步 ${res.imported} 条日历日程${res.conflicts.length ? `，发现 ${res.conflicts.length} 处时间冲突！` : '，暂无时间冲突'}`)
      triggerReload()
    } catch (err) {
      toast.show((err as Error).message)
    } finally {
      setIcsBusy(false)
    }
  }

  const saveRouting = async (next: RoutingPolicy) => {
    try {
      const updated = await api<PoolStatus>('/v1/models/routing', next, 'PUT')
      setPool(updated)
      toast.show('智能调度策略已生效')
    } catch (err) {
      toast.show((err as Error).message)
    }
  }

  const savePoolProvider = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!mpId.trim() || !mpName.trim() || !mpBase.trim() || !mpModel.trim()) return
    setMpBusy(true)
    try {
      const updated = await api<PoolStatus>('/v1/models/pool', {
        id: mpId.trim().toLowerCase(),
        name: mpName.trim(),
        protocol: mpProtocol,
        base_url: mpBase.trim(),
        api_key: mpKey.trim(),
        model: mpModel.trim(),
        tier: mpTier,
        local: mpLocal,
        uncensored: mpUncensored,
        input_cny_per_million: Number(mpInPrice) || 0,
        output_cny_per_million: Number(mpOutPrice) || 0,
        cost_mode: mpLocal || (Number(mpInPrice) === 0 && Number(mpOutPrice) === 0) ? 'free' : 'paid',
        enabled: true,
      })
      setPool(updated)
      setMpId('')
      setMpName('')
      setMpKey('')
      toast.show('模型已加入多模型池')
    } catch (err) {
      toast.show((err as Error).message)
    } finally {
      setMpBusy(false)
    }
  }

  const deletePoolProvider = async (id: string) => {
    try {
      const updated = await api<PoolStatus>(`/v1/models/pool/${encodeURIComponent(id)}`, undefined, 'DELETE')
      setPool(updated)
      toast.show(`已从模型池移除 ${id}`)
    } catch (err) {
      toast.show((err as Error).message)
    }
  }

  const dismissSuggestion = async (id: string) => {
    await api(`/v1/workspace/suggestions/${id}/dismiss`, {})
    setSuggestions((list) => list.filter((s) => s.id !== id))
  }

  const availableModelsCount = pool?.providers.filter((p) => p.available && p.enabled).length ?? 0
  const displayedPreviews = simBudgetHigh && simPreviews ? simPreviews : (pool?.previews ?? [])
  const filteredSignals = sigFilter ? signals.items.filter((s) => s.kind === sigFilter) : signals.items

  return (
    <div className="p5-page">
      {/* Hero */}
      <section className="p5-hero">
        <div className="p5-hero-head">
          <div>
            <h1 className="p5-hero-title">
              <Radio size={22} />
              多模态接入与智能调度
            </h1>
            <p className="p5-hero-sub">
              统一接入邮件、日历、Yufolo 转录、IM 与手机定位/语音——低频高价值自动建工作室，高频传感 0 Token 直入结构化时序库，多模型按场景与预算自动切换。
            </p>
          </div>
          <Button size="sm" onClick={triggerReload}>
            <RefreshCw size={14} /> 刷新状态
          </Button>
        </div>

        <div className="p5-kpi-grid">
          <button type="button" className="p5-kpi" onClick={() => setTab('connectors')}>
            <span className="p5-kpi-val blue">{connections.filter((c) => c.enabled).length + (googleStatus?.connected ? 1 : 0)}</span>
            <span className="p5-kpi-label"><Zap size={13} /> 活跃接入通道{googleStatus?.connected ? ' · Gmail 已连' : ''}</span>
          </button>
          <button type="button" className="p5-kpi" onClick={() => setTab('sensors')}>
            <span className="p5-kpi-val purple">{signals.total}</span>
            <span className="p5-kpi-label"><Activity size={13} /> 0-LLM 感知信号 · {geofences.length} 围栏</span>
          </button>
          <button type="button" className="p5-kpi" onClick={() => setTab('calendar')}>
            <span className={`p5-kpi-val ${calendar.conflicts.length > 0 ? 'orange' : 'green'}`}>
              {calendar.conflicts.length > 0 ? `${calendar.conflicts.length} 冲突` : `${calendar.events.length} 日程`}
            </span>
            <span className="p5-kpi-label"><CalendarDays size={13} /> 未来 14 天日历雷达</span>
          </button>
          <button type="button" className="p5-kpi" onClick={() => setTab('models')}>
            <span className="p5-kpi-val green">{availableModelsCount}</span>
            <span className="p5-kpi-label">
              <Cpu size={13} /> 模型池可用 · {pool?.routing.auto_enabled ? '自动调度开' : '手动模式'}
            </span>
          </button>
        </div>
      </section>

      {/* Segmented Tabs */}
      <div className="p5-tabs" role="tablist" aria-label="多模态接入功能分页">
        <button type="button" role="tab" aria-selected={tab === 'connectors'} className={`p5-tab${tab === 'connectors' ? ' active' : ''}`} onClick={() => setTab('connectors')}>
          <Mail size={15} /> 多模态接入
          <span className="p5-tab-badge">{connections.length}</span>
        </button>
        <button type="button" role="tab" aria-selected={tab === 'sensors'} className={`p5-tab${tab === 'sensors' ? ' active' : ''}`} onClick={() => setTab('sensors')}>
          <Smartphone size={15} /> 随身感知与围栏
          <span className="p5-tab-badge">{geofences.length}</span>
        </button>
        <button type="button" role="tab" aria-selected={tab === 'calendar'} className={`p5-tab${tab === 'calendar' ? ' active' : ''}`} onClick={() => setTab('calendar')}>
          <CalendarDays size={15} /> 日历与冲突雷达
          {calendar.conflicts.length > 0 && <span className="p5-tab-badge warn">{calendar.conflicts.length} 冲突</span>}
        </button>
        <button type="button" role="tab" aria-selected={tab === 'models'} className={`p5-tab${tab === 'models' ? ' active' : ''}`} onClick={() => setTab('models')}>
          <Cpu size={15} /> 多模型池与智能调度
          <span className="p5-tab-badge">{pool?.providers.length ?? 0}</span>
        </button>
      </div>

      {/* TAB 1: MULTIMODAL CONNECTORS & EMAIL AUTO-STUDIO */}
      {tab === 'connectors' && (
        <div className="stack">
          {/* Sign in with Google · Gmail & Calendar OAuth 2.0 Direct Connect */}
          <section className="p5-google-card" aria-label="Sign in with Google Gmail 接入">
            <div className="p5-card-head">
              <h2 className="p5-card-title">
                <span className="p5-google-badge"><GoogleLogoIcon /></span>
                Gmail 一键授权接入（Sign in with Google）
              </h2>
              <div className="p5-row">
                {googleStatus?.connected ? (
                  <Tag tone="success">已连接 · {googleStatus.email || 'Google 账号'}</Tag>
                ) : googleStatus?.configured ? (
                  <Tag tone="info">OAuth 已就绪 · 待登录</Tag>
                ) : (
                  <Tag tone="neutral">首次需配置 OAuth 凭据</Tag>
                )}
                <Button
                  size="sm"
                  onClick={() => setGSetupOpen((v) => !(v ?? !(googleStatus?.configured ?? false)))}
                  aria-expanded={gSetupOpen ?? !(googleStatus?.configured ?? false)}
                >
                  <Settings2 size={14} /> 凭据与过滤设置
                  {(gSetupOpen ?? !(googleStatus?.configured ?? false)) ? <ChevronUp size={13} /> : <ChevronDown size={13} />}
                </Button>
              </div>
            </div>

            <p className="p5-muted">
              采用标准 OAuth 2.0 + PKCE 只读授权（<code>gmail.readonly</code>），免应用密码、免手配 IMAP：登录 Google 后直接拉取近期重要邮件进记忆库，自动跳过广告/社交邮件，并可选同步 Google 日历与识别课程作业自动建工作室。
            </p>

            <div className="p5-google-actions">
              {googleStatus?.connected ? (
                <>
                  <Button variant="primary" size="sm" onClick={() => void syncGoogleNow()} disabled={gSyncBusy}>
                    <RefreshCw size={14} className={gSyncBusy ? 'spin' : undefined} />
                    {gSyncBusy ? '正在同步 Gmail…' : '立即同步 Gmail'}
                  </Button>
                  <button type="button" className="p5-google-btn" onClick={() => void startGoogleSignIn()} disabled={gBusy}>
                    <GoogleLogoIcon />
                    <span>重新授权 / 切换账号</span>
                  </button>
                  <Button size="sm" onClick={() => void disconnectGoogle()} disabled={gBusy}>
                    <LogOut size={14} /> 断开授权
                  </Button>
                </>
              ) : (
                <button
                  type="button"
                  className="p5-google-btn primary"
                  onClick={() => void startGoogleSignIn()}
                  disabled={gBusy || !googleStatus?.configured}
                  title={!googleStatus?.configured ? '请先在下方填写并保存 Google OAuth Client ID 与 Client Secret' : undefined}
                >
                  <GoogleLogoIcon />
                  <span>{gBusy ? '正在跳转 Google 授权…' : '使用 Google 登录并连接 Gmail'}</span>
                </button>
              )}

              <div className="p5-google-prefs">
                <span className="p5-google-toggle">
                  <Switch
                    checked={gSyncCal}
                    onChange={(next) => void updateGooglePref({ syncCalendar: next })}
                    label="同步 Google 日历"
                  />
                  <span>同步 Google 日历</span>
                </span>
                <span className="p5-google-toggle">
                  <Switch
                    checked={gAutoStudio}
                    onChange={(next) => void updateGooglePref({ autoCreateStudio: next })}
                    label="作业邮件自动建工作室"
                  />
                  <span>作业邮件自动建工作室</span>
                </span>
              </div>
            </div>

            {googleStatus?.connected && (
              <div className="p5-pill-row">
                <span className="p5-pill green"><CheckCircle2 size={12} /> {googleStatus.email || 'Gmail 已授权'}</span>
                <span className="p5-pill blue">筛选：{googleStatus.gmailQuery}</span>
                {googleStatus.lastSyncAt && (
                  <span className="p5-pill">
                    上次同步 {formatTimestamp(googleStatus.lastSyncAt, tz)} · 新入库 {googleStatus.lastSyncImported} 封
                  </span>
                )}
                {googleStatus.lastError && (
                  <span className="p5-pill orange"><AlertTriangle size={12} /> 上次异常：{googleStatus.lastError}</span>
                )}
              </div>
            )}

            {gSyncResult && (
              <div className="p5-callout green">
                <div className="p5-item-title">
                  <Sparkles size={14} />
                  本次 Gmail 同步结果：拉取 {gSyncResult.fetched} 封 · 新入库 {gSyncResult.imported} 封 · 跳过重复 {gSyncResult.duplicates} 封
                </div>
                <div className="p5-pill-row">
                  {gSyncResult.studiosCreated > 0 && (
                    <span className="p5-pill purple">自动建好 {gSyncResult.studiosCreated} 个工作室</span>
                  )}
                  {gSyncResult.calendarEvents > 0 && (
                    <span className="p5-pill blue">同步 {gSyncResult.calendarEvents} 条 Google 日历日程</span>
                  )}
                  {gSyncResult.calendarWarning && (
                    <span className="p5-pill orange">{gSyncResult.calendarWarning}</span>
                  )}
                </div>
              </div>
            )}

            {(gSetupOpen ?? !(googleStatus?.configured ?? false)) && (
              <form className="p5-google-setup" onSubmit={saveGoogleConfig}>
                <div className="p5-google-steps">
                  <div className="p5-item-title"><ShieldCheck size={14} /> 自部署 3 步开启 Sign in with Google（所有开源用户通用）</div>
                  <ol className="p5-ol">
                    <li>打开 Google Cloud Console → 启用 <strong>Gmail API</strong>（若需同步日历，同时启用 <strong>Google Calendar API</strong>）。</li>
                    <li>在「凭据」新建 <strong>OAuth 客户端 ID（Web 应用）</strong>，把下方重定向 URI 原样添加到「已获授权的重定向 URI」：</li>
                    <li>将生成的 <strong>Client ID</strong> 与 <strong>Client Secret</strong> 填到下方保存（或写入服务器 <code>.env</code> 的 <code>PCAS_GOOGLE_CLIENT_ID</code> / <code>PCAS_GOOGLE_CLIENT_SECRET</code>）。</li>
                  </ol>
                  <div className="p5-copy-uri">
                    <code>{googleStatus?.redirectUri || `${window.location.origin}/v1/connectors/google/callback`}</code>
                    <Button type="button" size="sm" onClick={() => void copyRedirectURI()}>
                      <Copy size={13} /> 复制 URI
                    </Button>
                  </div>
                </div>

                {googleStatus?.envConfigured && (
                  <p className="p5-tiny">
                    当前检测到服务端环境变量 <code>PCAS_GOOGLE_CLIENT_ID / SECRET</code> 已生效（环境变量优先于页面配置）。
                  </p>
                )}

                <div className="p5-row-2">
                  <label className="p5-field">
                    <span>Google OAuth Client ID</span>
                    <input
                      value={gClientId}
                      onChange={(e) => setGClientId(e.target.value)}
                      placeholder="1234567890-xxxx.apps.googleusercontent.com"
                      disabled={googleStatus?.envConfigured}
                    />
                  </label>
                  <label className="p5-field">
                    <span>Google OAuth Client Secret</span>
                    <input
                      type="password"
                      value={gClientSecret}
                      onChange={(e) => setGClientSecret(e.target.value)}
                      placeholder={googleStatus?.secretConfigured ? '已安全保存在服务端（留空保持不变）' : 'GOCSPX-...'}
                      disabled={googleStatus?.envConfigured}
                    />
                  </label>
                </div>

                <div className="p5-row-2">
                  <label className="p5-field">
                    <span>Gmail 筛选条件（标准 Gmail 搜索语法）</span>
                    <input
                      value={gQuery}
                      onChange={(e) => setGQuery(e.target.value)}
                      placeholder="newer_than:30d -category:promotions -category:social"
                    />
                  </label>
                  <div className="p5-field" style={{ justifyContent: 'flex-end' }}>
                    <span>&nbsp;</span>
                    <div className="p5-row" style={{ justifyContent: 'flex-end' }}>
                      <Button type="submit" variant="primary" size="sm" disabled={gBusy}>
                        {gBusy ? '保存中…' : '保存 Google 配置'}
                      </Button>
                    </div>
                  </div>
                </div>
              </form>
            )}
          </section>

          <div className="p5-grid-2">
            {/* Email Auto-Studio Card */}
            <section className="p5-channel-card">
              <div className="p5-card-head">
                <h2 className="p5-card-title">
                  <span className="p5-icon-badge blue"><Mail size={16} /></span>
                  邮件导入与作业自动建工作室
                </h2>
                <Tag tone="info">支持 .eml / 作业检测</Tag>
              </div>
              <p className="p5-muted">
                上传 <code>.eml</code> 或粘贴学校/项目邮件：PCAS 自动入库原文、提取截止日期与工作量、计算建议开始日期，并一键建好工作室与参考资料清单。
              </p>
              <form className="p5-form" onSubmit={runEmailImport}>
                <div className="p5-row-2">
                  <label className="p5-field">
                    <span>发件人</span>
                    <input value={emailFrom} onChange={(e) => setEmailFrom(e.target.value)} placeholder="prof@university.edu" />
                  </label>
                  <label className="p5-field">
                    <span>附件资料（逗号分隔，可选）</span>
                    <input value={emailAtts} onChange={(e) => setEmailAtts(e.target.value)} placeholder="Assignment2_Spec.pdf, Lecture5.pdf" />
                  </label>
                </div>
                <label className="p5-field">
                  <span>邮件主题</span>
                  <input value={emailSubject} onChange={(e) => setEmailSubject(e.target.value)} placeholder="例如：COMP3121 Assignment 2 — due in 7 days" required />
                </label>
                <label className="p5-field">
                  <span>邮件正文</span>
                  <textarea value={emailBody} onChange={(e) => setEmailBody(e.target.value)} placeholder="粘贴课程作业或项目通知内容（含截止日期或字数要求效果最佳）…" required />
                </label>
                <div className="p5-row" style={{ justifyContent: 'space-between' }}>
                  <label className="p5-row" style={{ fontSize: 13, cursor: 'pointer' }}>
                    <input type="checkbox" checked={emailAutoStudio} onChange={(e) => setEmailAutoStudio(e.target.checked)} />
                    检测到作业/项目时自动建好工作室
                  </label>
                  <div className="p5-row">
                    <label className="btn btn-sm" style={{ cursor: 'pointer' }}>
                      上传 .eml 文件
                      <input type="file" accept=".eml,message/rfc822" hidden onChange={(e) => { const f = e.target.files?.[0]; if (f) void uploadEmlFile(f); e.target.value = '' }} />
                    </label>
                    <Button type="submit" variant="primary" size="sm" disabled={emailBusy}>
                      {emailBusy ? '处理中…' : '导入并自动准备'}
                    </Button>
                  </div>
                </div>
              </form>

              {emailResult && (
                <div className={`p5-callout ${emailResult.projectId ? 'green' : ''}`}>
                  <div className="p5-item-title">
                    <Sparkles size={14} />
                    {emailResult.proposal.detected ? `已识别：${emailResult.proposal.projectTitle}` : '已作为普通邮件归档'}
                  </div>
                  <p className="p5-muted">{emailResult.proposal.reason}</p>
                  {emailResult.proposal.detected && (
                    <div className="p5-pill-row">
                      {emailResult.proposal.estimatedHours ? <span className="p5-pill purple">估算工时 {emailResult.proposal.estimatedHours}h</span> : null}
                      {emailResult.proposal.startDate ? <span className="p5-pill blue">建议最晚 {emailResult.proposal.startDate} 开始</span> : null}
                      {emailResult.proposal.dueAt ? <span className="p5-pill orange">截止 {emailResult.proposal.dueAt.slice(0, 10)}</span> : null}
                    </div>
                  )}
                  {emailResult.projectId && (
                    <div className="p5-row">
                      <Link className="btn btn-primary btn-sm" to={`/t/${emailResult.projectId}`}>
                        <FolderKanban size={14} /> 打开自动建好的工作室 <ArrowUpRight size={13} />
                      </Link>
                      {emailResult.taskId && (
                        <Link className="btn btn-sm" to={`/t/${emailResult.taskId}`}>查看作业待办</Link>
                      )}
                    </div>
                  )}
                </div>
              )}
            </section>

            {/* Native Multimodal Channel Builder */}
            <section className="p5-channel-card">
              <div className="p5-card-head">
                <h2 className="p5-card-title">
                  <span className="p5-icon-badge purple"><Plus size={16} /></span>
                  配置持续同步通道
                </h2>
                <Tag tone="neutral">IMAP / ICS / Yufolo / IM / 手机</Tag>
              </div>
              <p className="p5-muted">
                创建后台自动拉取或实时推送通道。所有密码/密钥只读取服务端 <code>PCAS_CONNECTOR_*</code> 环境变量，绝不明文落库。
              </p>
              <form className="p5-form" onSubmit={createNativeConnector}>
                <div className="p5-row-2">
                  <label className="p5-field">
                    <span>通道类型</span>
                    <select value={connKind} onChange={(e) => setConnKind(e.target.value as typeof connKind)}>
                      <option value="email_imap">邮箱 IMAP 定时拉取</option>
                      <option value="calendar_ics">日历 ICS 订阅（学校课表/Apple/Google）</option>
                      <option value="yufolo">Yufolo 持续语音转录流</option>
                      <option value="im">IM 聊天实时桥接（Webhook）</option>
                      <option value="phone">手机 App / 桌面屏幕传感通道</option>
                    </select>
                  </label>
                  <label className="p5-field">
                    <span>通道名称</span>
                    <input value={connName} onChange={(e) => setConnName(e.target.value)} placeholder="例如：学校邮箱 / Yufolo 录音" required />
                  </label>
                </div>

                {connKind === 'email_imap' && (
                  <>
                    <div className="p5-row-2">
                      <label className="p5-field">
                        <span>IMAP 服务器</span>
                        <input value={imapHost} onChange={(e) => setImapHost(e.target.value)} placeholder="imap.gmail.com" required />
                      </label>
                      <label className="p5-field">
                        <span>端口 & 文件夹</span>
                        <div className="p5-row-2">
                          <input value={imapPort} onChange={(e) => setImapPort(e.target.value)} placeholder="993" />
                          <input value={imapBox} onChange={(e) => setImapBox(e.target.value)} placeholder="INBOX" />
                        </div>
                      </label>
                    </div>
                    <div className="p5-row-2">
                      <label className="p5-field">
                        <span>邮箱账号</span>
                        <input value={imapUser} onChange={(e) => setImapUser(e.target.value)} placeholder="you@university.edu" required />
                      </label>
                      <label className="p5-field">
                        <span>应用密码环境变量名</span>
                        <input value={connTokenEnv} onChange={(e) => setConnTokenEnv(e.target.value)} placeholder="PCAS_CONNECTOR_IMAP_PASS" required />
                      </label>
                    </div>
                  </>
                )}

                {(connKind === 'calendar_ics' || connKind === 'yufolo') && (
                  <div className="p5-row-2">
                    <label className="p5-field">
                      <span>{connKind === 'calendar_ics' ? 'ICS 订阅链接（https:// 或 webcal://）' : 'HTTP 拉取地址（留空则生成 Webhook 推流密钥）'}</span>
                      <input value={connURL} onChange={(e) => setConnURL(e.target.value)} placeholder={connKind === 'calendar_ics' ? 'https://calendar.google.com/calendar/ical/.../basic.ics' : '留空启用 Yufolo Webhook 推送'} required={connKind === 'calendar_ics'} />
                    </label>
                    <label className="p5-field">
                      <span>凭据环境变量名（可选）</span>
                      <input value={connTokenEnv} onChange={(e) => setConnTokenEnv(e.target.value)} placeholder="PCAS_CONNECTOR_YUFOLO_TOKEN" />
                    </label>
                  </div>
                )}

                {(connKind === 'im' || connKind === 'phone') && (
                  <p className="p5-tiny">
                    {connKind === 'im'
                      ? '创建后将生成一次性只写 Webhook 密钥，供 Telegram / 微信 / Discord 桥接脚本持续推送消息。历史导出（Telegram result.json / WhatsApp _chat.txt）也可在设置 → 资料中直接上传。'
                      : '创建后将生成手机/桌面端只写凭证，携带 X-Connector-Id 与 Bearer 密钥即可向 /v1/signals 0 Token 持续上报定位、屏幕专注和麦克风会话。'}
                  </p>
                )}

                <div>
                  <Button type="submit" variant="primary" size="sm" disabled={connBusy || !connName.trim()}>
                    {connBusy ? '创建中…' : '创建接入通道'}
                  </Button>
                </div>
              </form>

              {issuedCred && (
                <div className="p5-callout purple">
                  <div className="p5-item-title"><ShieldCheck size={14} /> 一次性写入凭证（请妥善保存）</div>
                  <code className="p5-code">
                    {issuedCred.kind === 'phone'
                      ? `POST ${window.location.origin}/v1/signals`
                      : `POST ${window.location.origin}/v1/connectors/${issuedCred.id}/records`}
                  </code>
                  <code className="p5-code">X-Connector-Id: {issuedCred.id}</code>
                  <code className="p5-code">Authorization: Bearer {issuedCred.token}</code>
                  <div>
                    <Button size="sm" onClick={() => setIssuedCred(null)}>已保存，隐藏密钥</Button>
                  </div>
                </div>
              )}
            </section>
          </div>

          {/* Active Connectors List */}
          <section className="p5-card">
            <div className="p5-card-head">
              <h2 className="p5-card-title">
                <span className="p5-icon-badge green"><Headphones size={16} /></span>
                已接入的数据通道（{connections.length}）
              </h2>
              <Link className="btn btn-sm" to="/settings#settings-material">
                <MessageSquare size={14} /> 导入 ChatGPT / Telegram / WhatsApp 历史归档
              </Link>
            </div>
            {connections.length === 0 ? (
              <p className="p5-muted">还没有配置持续同步通道。上方可一键新建邮箱 IMAP、日历 ICS、Yufolo 转录流或手机感知通道。</p>
            ) : (
              <div className="p5-list">
                {connections.map((c) => {
                  const meta = connectorKindMeta[c.kind] ?? { label: c.kind, tone: 'blue' as const }
                  const canSync = ['poll', 'folder', 'email_imap', 'calendar_ics'].includes(c.kind) || (c.kind === 'yufolo' && !!c.url)
                  return (
                    <div key={c.id} className="p5-item">
                      <div className="p5-item-main">
                        <div className="p5-item-title">
                          {c.name}
                          <span className={`p5-pill ${meta.tone}`}>{meta.label}</span>
                          <Tag tone={c.error ? 'danger' : c.enabled ? 'success' : 'neutral'}>
                            {c.error ? '异常' : c.enabled ? '运行中' : '已暂停'}
                          </Tag>
                        </div>
                        <p className="p5-tiny">
                          已导入 {c.imported} 条{c.last_sync ? ` · 最近同步 ${formatTimestamp(c.last_sync, tz)}` : ' · 尚未同步'}
                          {c.error ? ` · 错误：${c.error}` : ''}
                        </p>
                      </div>
                      <div className="p5-row">
                        {canSync && c.enabled && (
                          <Button size="sm" onClick={async () => { await api(`/v1/connectors/${c.id}/sync`, { expected_version: c.version }); toast.show('已加入立即同步队列'); triggerReload() }}>
                            立即同步
                          </Button>
                        )}
                        <Button
                          size="sm"
                          onClick={async () => {
                            await api('/v1/connectors', {
                              id: c.id,
                              expected_version: c.version,
                              name: c.name,
                              kind: c.kind,
                              url: c.url ?? '',
                              token_env: c.token_env ?? '',
                              interval_seconds: c.interval_seconds,
                              enabled: !c.enabled,
                              config: c.config ?? {},
                            })
                            triggerReload()
                          }}
                        >
                          {c.enabled ? '暂停' : '启用'}
                        </Button>
                      </div>
                    </div>
                  )
                })}
              </div>
            )}
          </section>
        </div>
      )}

      {/* TAB 2: PHONE COMPANION, GEOFENCES & 0-LLM SIGNALS */}
      {tab === 'sensors' && (
        <div className="stack">
          {/* Active proactive suggestions */}
          {suggestions.length > 0 && (
            <section className="p5-card">
              <div className="p5-card-head">
                <h2 className="p5-card-title">
                  <span className="p5-icon-badge purple"><Sparkles size={16} /></span>
                  已触发的场景建议（{suggestions.length}）
                </h2>
              </div>
              <div className="p5-list">
                {suggestions.map((sug) => (
                  <div key={sug.id} className={`p5-callout ${sug.kind === 'arrival' ? '' : 'purple'}`}>
                    <div className="p5-item-title">{sug.title}</div>
                    <p className="p5-muted">{sug.reason}</p>
                    <div className="p5-row">
                      {sug.projectId && <Link className="btn btn-primary btn-sm" to={`/t/${sug.projectId}`}>打开工作室 <ArrowUpRight size={13} /></Link>}
                      {sug.taskId && <Link className="btn btn-sm" to={`/t/${sug.taskId}`}>查看任务</Link>}
                      <Button size="sm" onClick={() => void dismissSuggestion(sug.id)}>暂不需要</Button>
                    </div>
                  </div>
                ))}
              </div>
            </section>
          )}

          <div className="p5-grid-2">
            {/* Phone Companion Quick Deck */}
            <section className="p5-card">
              <div className="p5-card-head">
                <h2 className="p5-card-title">
                  <span className="p5-icon-badge blue"><Smartphone size={16} /></span>
                  随身感知面板（手机 / 桌面即点即用）
                </h2>
                <Tag tone="success">0 Token 写入</Tag>
              </div>
              <p className="p5-muted">
                在手机浏览器或桌面直接上报定位与语音；命中地理围栏（如「图书馆」）后立即结合待办生成场景建议。
              </p>
              <div className="p5-row">
                <Button variant="primary" size="sm" onClick={checkinBrowserGPS}>
                  <MapPin size={14} /> 定位签到（GPS）
                </Button>
                <Button size="sm" onClick={() => void toggleVoiceCapture()}>
                  {recording ? <><MicOff size={14} /> 停止录音并转写</> : <><Mic size={14} /> 麦克风语音速记</>}
                </Button>
              </div>

              <form className="p5-form" onSubmit={recordQuickSignal} style={{ marginTop: 6 }}>
                <div className="p5-row-2">
                  <label className="p5-field">
                    <span>快速写入 0-LLM 信号</span>
                    <select value={quickSignalKind} onChange={(e) => setQuickSignalKind(e.target.value as typeof quickSignalKind)}>
                      <option value="mood">心情状态（mood）</option>
                      <option value="screen">屏幕专注窗口（screen）</option>
                      <option value="spend">支出/消费记录（spend）</option>
                      <option value="activity">日常活动（activity）</option>
                    </select>
                  </label>
                  <label className="p5-field">
                    <span>简短内容</span>
                    <input value={quickSignalNote} onChange={(e) => setQuickSignalNote(e.target.value)} placeholder="例如：有点累想听歌 / VS Code 专注 45 分钟" />
                  </label>
                </div>
                <div>
                  <Button type="submit" size="sm" disabled={!quickSignalNote.trim()}>记录信号</Button>
                </div>
              </form>
            </section>

            {/* Geofence Manager */}
            <section className="p5-card">
              <div className="p5-card-head">
                <h2 className="p5-card-title">
                  <span className="p5-icon-badge green"><MapPin size={16} /></span>
                  地理围栏（到达自动触发建议）
                </h2>
              </div>
              <form className="p5-form" onSubmit={saveGeofence}>
                <div className="p5-row-2">
                  <label className="p5-field">
                    <span>地点名称</span>
                    <input value={gfName} onChange={(e) => setGfName(e.target.value)} placeholder="例如：图书馆" required />
                  </label>
                  <label className="p5-field">
                    <span>触发半径（米）</span>
                    <input type="number" min={30} max={50000} value={gfRadius} onChange={(e) => setGfRadius(e.target.value)} />
                  </label>
                </div>
                <div className="p5-row-2">
                  <label className="p5-field">
                    <span>纬度 (Lat)</span>
                    <input value={gfLat} onChange={(e) => setGfLat(e.target.value)} placeholder="-33.9173" required />
                  </label>
                  <label className="p5-field">
                    <span>经度 (Lng)</span>
                    <input value={gfLng} onChange={(e) => setGfLng(e.target.value)} placeholder="151.2313" required />
                  </label>
                </div>
                <div className="p5-row" style={{ justifyContent: 'space-between' }}>
                  <Button
                    size="sm"
                    onClick={() => {
                      setGfName('图书馆')
                      setGfLat('-33.9173')
                      setGfLng('151.2313')
                      setGfRadius('200')
                      setGfAddress('Main Library')
                    }}
                  >
                    填入「图书馆」示例
                  </Button>
                  <Button type="submit" variant="primary" size="sm">保存地理围栏</Button>
                </div>
              </form>

              {geofences.length > 0 && (
                <div className="p5-list">
                  {geofences.map((g) => (
                    <div key={g.entityId} className="p5-item">
                      <div className="p5-item-main">
                        <div className="p5-item-title">
                          <MapPin size={14} /> {g.name}
                          <span className="p5-pill green">半径 {g.radiusM}m</span>
                        </div>
                        <p className="p5-tiny">{g.lat.toFixed(4)}, {g.lng.toFixed(4)}{g.address ? ` · ${g.address}` : ''}</p>
                      </div>
                      <Button size="sm" onClick={() => void pushLocationSignal(g.lat, g.lng, 'simulate-arrival')}>
                        模拟到达
                      </Button>
                    </div>
                  ))}
                </div>
              )}
            </section>
          </div>

          {/* 0-LLM Signal Timeline */}
          <section className="p5-card">
            <div className="p5-card-head">
              <h2 className="p5-card-title">
                <span className="p5-icon-badge purple"><Activity size={16} /></span>
                0-LLM 多模态信号时间轴（共 {signals.total} 条）
              </h2>
              <div className="p5-pill-row">
                <button type="button" className={`p5-pill ${sigFilter === '' ? 'blue' : ''}`} style={{ border: 0, cursor: 'pointer' }} onClick={() => setSigFilter('')}>
                  全部 {signals.total}
                </button>
                {Object.entries(signalKindLabels).map(([k, meta]) => (
                  <button
                    key={k}
                    type="button"
                    className={`p5-pill ${sigFilter === k ? meta.tone : ''}`}
                    style={{ border: 0, cursor: 'pointer' }}
                    onClick={() => setSigFilter(k)}
                  >
                    {meta.label} {signals.counts[k] ?? 0}
                  </button>
                ))}
              </div>
            </div>
            {filteredSignals.length === 0 ? (
              <p className="p5-muted">暂无此类感知信号。点上方「定位签到」「模拟到达」或「记录信号」即可实时看到 0 Token 时序流。</p>
            ) : (
              <div className="p5-list">
                {filteredSignals.map((sig) => {
                  const meta = signalKindLabels[sig.kind] ?? { label: sig.kind, tone: 'blue' as const }
                  const note = typeof sig.payload?.note === 'string' ? sig.payload.note : ''
                  return (
                    <div key={sig.id} className="p5-item">
                      <div className="p5-item-main">
                        <div className="p5-item-title">
                          <span className={`p5-pill ${meta.tone}`}>{meta.label}</span>
                          {sig.placeName && <span>{sig.placeName}</span>}
                          {note && <span>{note}</span>}
                          {!sig.placeName && !note && <span className="p5-tiny">{JSON.stringify(sig.payload)}</span>}
                        </div>
                        <p className="p5-tiny">{formatTimestamp(sig.occurredAt, tz)}</p>
                      </div>
                    </div>
                  )
                })}
              </div>
            )}
          </section>
        </div>
      )}

      {/* TAB 3: CALENDAR & CONFLICT RADAR */}
      {tab === 'calendar' && (
        <div className="stack">
          <div className="p5-grid-2">
            {/* Conflict Radar */}
            <section className="p5-card">
              <div className="p5-card-head">
                <h2 className="p5-card-title">
                  <span className={`p5-icon-badge ${calendar.conflicts.length ? 'orange' : 'green'}`}>
                    {calendar.conflicts.length ? <AlertTriangle size={16} /> : <CheckCircle2 size={16} />}
                  </span>
                  日历冲突雷达
                </h2>
                <Tag tone={calendar.conflicts.length ? 'warning' : 'success'}>
                  {calendar.conflicts.length ? `${calendar.conflicts.length} 处撞车` : '无时间冲突'}
                </Tag>
              </div>
              {calendar.conflicts.length === 0 ? (
                <p className="p5-muted">未来 14 天的外部日历事件与你的 PCAS 待办/期限没有重叠。导入 `.ics` 课表或日历订阅后会自动持续监测。</p>
              ) : (
                <div className="p5-list">
                  {calendar.conflicts.map((cf) => (
                    <div key={cf.id} className="p5-conflict">
                      <div className="p5-item-main">
                        <div className="p5-conflict-title">
                          <AlertTriangle size={14} /> {cf.summary}
                        </div>
                        <p className="p5-tiny">
                          重叠时段：{formatTimestamp(cf.overlapStart, tz)} – {formatTimestamp(cf.overlapEnd, tz)}
                        </p>
                      </div>
                      <span className="p5-pill orange">重叠 {cf.overlapMinutes} 分钟</span>
                    </div>
                  ))}
                </div>
              )}
            </section>

            {/* Quick .ics import */}
            <section className="p5-card">
              <div className="p5-card-head">
                <h2 className="p5-card-title">
                  <span className="p5-icon-badge blue"><CalendarDays size={16} /></span>
                  快速导入 .ics 日历 / 课表
                </h2>
              </div>
              <p className="p5-muted">
                上传 <code>.ics</code> 文件或粘贴 iCalendar 文本，0 Token 直接解析写入日历表并立刻检测日程冲突。
              </p>
              <div className="p5-form">
                <label className="p5-field">
                  <span>ICS 内容</span>
                  <textarea value={icsDraft} onChange={(e) => setIcsDraft(e.target.value)} placeholder="BEGIN:VCALENDAR&#10;BEGIN:VEVENT&#10;SUMMARY:软件工程课&#10;..." />
                </label>
                <div className="p5-row" style={{ justifyContent: 'space-between' }}>
                  <label className="btn btn-sm" style={{ cursor: 'pointer' }}>
                    上传 .ics 文件
                    <input
                      type="file"
                      accept=".ics,text/calendar"
                      hidden
                      onChange={async (e) => {
                        const f = e.target.files?.[0]
                        if (f) {
                          const text = await f.text()
                          await importICS(text)
                        }
                        e.target.value = ''
                      }}
                    />
                  </label>
                  <Button variant="primary" size="sm" disabled={icsBusy || !icsDraft.trim()} onClick={() => void importICS(icsDraft)}>
                    {icsBusy ? '导入中…' : '导入并检测冲突'}
                  </Button>
                </div>
              </div>
            </section>
          </div>

          {/* Upcoming Calendar Events */}
          <section className="p5-card">
            <div className="p5-card-head">
              <h2 className="p5-card-title">未来 14 天外部日历日程（{calendar.events.length}）</h2>
            </div>
            {calendar.events.length === 0 ? (
              <p className="p5-muted">暂无外部日历日程。可在上方上传 `.ics` 或在「多模态接入」添加日历订阅链接。</p>
            ) : (
              <div className="p5-list">
                {calendar.events.map((ev) => (
                  <div key={ev.id} className="p5-item">
                    <div className="p5-item-main">
                      <div className="p5-item-title">
                        {ev.title}
                        {ev.allDay && <span className="p5-pill blue">全天</span>}
                        {ev.location && <span className="p5-pill green"><MapPin size={11} /> {ev.location}</span>}
                      </div>
                      <p className="p5-tiny">
                        {formatTimestamp(ev.startsAt, tz)} → {formatTimestamp(ev.endsAt, tz)}
                      </p>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </section>
        </div>
      )}

      {/* TAB 4: MULTI-MODEL POOL & AUTO ROUTER */}
      {tab === 'models' && pool && (
        <div className="stack">
          {/* Routing Policy & Live Preview */}
          <section className="p5-card">
            <div className="p5-card-head">
              <h2 className="p5-card-title">
                <span className="p5-icon-badge purple"><Cpu size={16} /></span>
                智能自动调度引擎（Auto Router）
              </h2>
              <div className="p5-row">
                <Switch
                  label="启用智能自动调度"
                  checked={pool.routing.auto_enabled}
                  disabled={!pool.editable}
                  onChange={(v) => void saveRouting({ ...pool.routing, auto_enabled: v })}
                />
              </div>
            </div>
            <p className="p5-muted">
              开启后，PCAS 按任务复杂度、隐私属性与当日预算自动在本地免费模型、轻量快模型与强推理大模型间无缝切换，并在观察面板全程留痕。
            </p>

            <div className="p5-row-2">
              <div className="p5-item" style={{ margin: 0 }}>
                <div className="p5-item-main">
                  <div className="p5-item-title">后台记忆整理优先本地 / 免费模型</div>
                  <p className="p5-tiny">抽取、归类、比较等高频后台任务自动走本地 Ollama 或免费小模型，大幅省钱。</p>
                </div>
                <Switch
                  label="后台优先本地免费模型"
                  checked={pool.routing.prefer_local_background}
                  disabled={!pool.editable}
                  onChange={(v) => void saveRouting({ ...pool.routing, prefer_local_background: v })}
                />
              </div>
              <div className="p5-item" style={{ margin: 0 }}>
                <div className="p5-item-main">
                  <div className="p5-item-title">预算自动降级阈值：{pool.routing.budget_downgrade_pct}%</div>
                  <p className="p5-tiny">当日 API 花费超过该比例后，自动切换为最便宜或免费的可用模型。</p>
                </div>
                <input
                  type="range"
                  min={0}
                  max={100}
                  step={5}
                  aria-label="预算降级阈值"
                  value={pool.routing.budget_downgrade_pct}
                  disabled={!pool.editable}
                  onChange={(e) => void saveRouting({ ...pool.routing, budget_downgrade_pct: Number(e.target.value) })}
                />
              </div>
            </div>

            {/* Live Routing Simulation Preview */}
            <div className="p5-card-head" style={{ marginTop: 4 }}>
              <strong style={{ fontSize: 13.5 }}>实时路由预览（各场景当前命中的模型）</strong>
              <label className="p5-row" style={{ fontSize: 12.5, cursor: 'pointer' }}>
                <input type="checkbox" checked={simBudgetHigh} onChange={(e) => setSimBudgetHigh(e.target.checked)} />
                模拟当日预算达 88%（查看自动降级效果）
              </label>
            </div>
            <div className="p5-grid-4">
              {displayedPreviews.map((dec) => (
                <div key={dec.role} className="p5-route-card">
                  <span className="p5-route-role">{roleLabels[dec.role] ?? dec.role}</span>
                  <span className="p5-route-model">{dec.provider_name || '暂无可用模型'}</span>
                  <div className="p5-pill-row">
                    {dec.model && <span className="p5-pill blue">{dec.model}</span>}
                    {dec.tier && <span className="p5-pill purple">{tierLabels[dec.tier] ?? dec.tier}</span>}
                    {dec.local && <span className="p5-pill green">本地</span>}
                  </div>
                  <span className="p5-route-reason">{dec.reason}</span>
                </div>
              ))}
            </div>
          </section>

          {/* Model Pool List & Add Form */}
          <div className="p5-grid-2">
            <section className="p5-card">
              <div className="p5-card-head">
                <h2 className="p5-card-title">当前模型池（{pool.providers.length}）</h2>
              </div>
              <div className="p5-list">
                {pool.providers.map((p) => (
                  <div key={p.id} className="p5-item">
                    <div className="p5-item-main">
                      <div className="p5-item-title">
                        {p.name}
                        <span className="p5-pill blue">{tierLabels[p.tier] ?? p.tier}</span>
                        {p.local && <span className="p5-pill green">本地</span>}
                        {p.uncensored && <span className="p5-pill purple">无审查</span>}
                        {p.cost_mode === 'free' && <span className="p5-pill green">免费</span>}
                        <Tag tone={p.available ? 'success' : 'warning'}>{p.available ? '可用' : '未就绪'}</Tag>
                      </div>
                      <p className="p5-tiny">
                        ID: <code>{p.id}</code> · 模型: <code>{p.model}</code>
                        {p.cost_mode === 'paid' ? ` · ¥${p.input_cny_per_million}/¥${p.output_cny_per_million} 每百万` : ''}
                      </p>
                    </div>
                    {p.managed && pool.editable && (
                      <Button size="sm" onClick={() => void deletePoolProvider(p.id)} aria-label={`移除 ${p.name}`}>
                        <Trash2 size={13} />
                      </Button>
                    )}
                  </div>
                ))}
              </div>
            </section>

            <section className="p5-card">
              <div className="p5-card-head">
                <h2 className="p5-card-title">添加模型到多模型池</h2>
              </div>
              <div className="p5-pill-row">
                {MODEL_PRESETS.map((pr) => (
                  <Button
                    key={pr.id}
                    size="sm"
                    onClick={() => {
                      setMpId(pr.id)
                      setMpName(pr.name)
                      setMpProtocol(pr.protocol)
                      setMpBase(pr.base_url)
                      setMpModel(pr.model)
                      setMpTier(pr.tier)
                      setMpLocal(pr.local)
                      setMpUncensored(pr.uncensored)
                      setMpInPrice(String(pr.input))
                      setMpOutPrice(String(pr.output))
                    }}
                  >
                    {pr.label}
                  </Button>
                ))}
              </div>
              <form className="p5-form" onSubmit={savePoolProvider}>
                <div className="p5-row-2">
                  <label className="p5-field">
                    <span>标识 ID（小写英文/数字）</span>
                    <input value={mpId} onChange={(e) => setMpId(e.target.value)} placeholder="ollama-qwen" required />
                  </label>
                  <label className="p5-field">
                    <span>显示名称</span>
                    <input value={mpName} onChange={(e) => setMpName(e.target.value)} placeholder="本地 Qwen 2.5" required />
                  </label>
                </div>
                <div className="p5-row-2">
                  <label className="p5-field">
                    <span>协议</span>
                    <select value={mpProtocol} onChange={(e) => setMpProtocol(e.target.value as typeof mpProtocol)}>
                      <option value="openai">OpenAI 兼容 (Ollama / DeepSeek / OpenRouter)</option>
                      <option value="responses">OpenAI Responses</option>
                      <option value="anthropic">Anthropic Claude</option>
                    </select>
                  </label>
                  <label className="p5-field">
                    <span>智能调度档位</span>
                    <select value={mpTier} onChange={(e) => setMpTier(e.target.value as typeof mpTier)}>
                      <option value="local">本地隐私（local）</option>
                      <option value="fast">轻量快速（fast）</option>
                      <option value="balanced">均衡主力（balanced）</option>
                      <option value="reasoning">强推理大模型（reasoning）</option>
                    </select>
                  </label>
                </div>
                <label className="p5-field">
                  <span>接口地址（Base URL）</span>
                  <input value={mpBase} onChange={(e) => setMpBase(e.target.value)} placeholder="http://host.docker.internal:11434/v1" required />
                </label>
                <div className="p5-row-2">
                  <label className="p5-field">
                    <span>模型名称</span>
                    <input value={mpModel} onChange={(e) => setMpModel(e.target.value)} placeholder="qwen2.5:14b" required />
                  </label>
                  <label className="p5-field">
                    <span>API Key（本地模型可留空）</span>
                    <input type="password" value={mpKey} onChange={(e) => setMpKey(e.target.value)} placeholder={mpLocal ? '本地模型无需密钥' : 'sk-...'} />
                  </label>
                </div>
                <div className="p5-row-2">
                  <label className="p5-field">
                    <span>输入单价（¥/百万 Token）</span>
                    <input type="number" step="0.01" min={0} value={mpInPrice} onChange={(e) => setMpInPrice(e.target.value)} />
                  </label>
                  <label className="p5-field">
                    <span>输出单价（¥/百万 Token）</span>
                    <input type="number" step="0.01" min={0} value={mpOutPrice} onChange={(e) => setMpOutPrice(e.target.value)} />
                  </label>
                </div>
                <div className="p5-row">
                  <label className="p5-row" style={{ fontSize: 13, cursor: 'pointer' }}>
                    <input type="checkbox" checked={mpLocal} onChange={(e) => setMpLocal(e.target.checked)} />
                    本地运行（隐私优先 / 0 成本）
                  </label>
                  <label className="p5-row" style={{ fontSize: 13, cursor: 'pointer' }}>
                    <input type="checkbox" checked={mpUncensored} onChange={(e) => setMpUncensored(e.target.checked)} />
                    无审查模型（Uncensored）
                  </label>
                </div>
                <div>
                  <Button type="submit" variant="primary" size="sm" disabled={mpBusy || !pool.editable}>
                    {mpBusy ? '保存中…' : '加入模型池'}
                  </Button>
                </div>
              </form>
            </section>
          </div>
        </div>
      )}
    </div>
  )
}
