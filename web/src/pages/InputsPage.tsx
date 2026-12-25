import { useCallback, useEffect, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import {
  ArrowUpRight,
  CalendarDays,
  Compass,
  Eye,
  FlaskConical,
  Mail,
  MessageCircle,
  Pencil,
  Plus,
  Radio,
  RefreshCw,
  Send,
  Settings2,
  Sliders,
  Terminal,
  Trash2,
  Upload,
} from 'lucide-react'
import { ButlerDrawer } from '../components/inputs/ButlerDrawer'
import { MCPKeysDrawer, type MCPKeyView } from '../components/inputs/MCPKeysDrawer'
import { useButler } from '../components/inputs/useButler'
import { CalendarDrawer } from '../components/inputs/CalendarDrawer'
import { ChannelItemsSheet } from '../components/inputs/ChannelItemsSheet'
import { ConnectorModal } from '../components/inputs/ConnectorModal'
import { GmailInboxSheet, GmailSettingsSheet } from '../components/inputs/GmailDrawers'
import { XCooldown, XFeedSheet, XSettingsSheet } from '../components/inputs/XDrawers'
import { formatXInterval, useXConnection } from '../components/inputs/useXConnection'
import { SensorsDrawer } from '../components/inputs/SensorsDrawer'
import { useGoogleConnection } from '../components/inputs/useGoogleConnection'
import { ConfirmModal } from '../components/Overlay'
import { SearchProviderCard } from '../components/settings/SearchProviderCard'
import { SettingsShell } from '../components/settings/SettingsShell'
import { Button, Tag } from '../components/ui'
import type { CalendarView, ConnectionItem, ConnectorTestResult, GeofenceEntry, SignalTimeline } from '../domain/inputs'
import { formatTimestamp } from '../domain/time'
import { api } from '../store/api'
import { useStore } from '../store/context'
import { useShell } from '../store/shell'
import { useToast } from '../store/toast'
import '../styles/inputs.css'

const KIND_LABELS: Record<string, string> = {
  email_imap: '邮箱 IMAP',
  calendar_ics: '日历 ICS',
  yufolo: 'Yufolo 转录',
  im: 'IM 聊天',
  phone: '随身设备',
  webhook: 'Webhook 推送',
  poll: 'HTTP 轮询',
  folder: '本地目录',
}

const STATUS_LABELS: Record<string, string> = {
  idle: '就绪',
  syncing: '同步中',
  queued: '排队中',
  error: '异常',
}

type InputsPanel = '' | 'x-settings' | 'x-feed' | 'gmail-settings' | 'gmail-inbox' | 'butler' | 'calendar' | 'sensors' | 'mcp'

/**
 * Clean Channel List & Drawer Hub for external inputs (/inputs).
 * Zero duplicate KPI navigation cards; zero 1500-line settings+inbox wall.
 * Each channel card shows status, last sync, and one clear primary action;
 * deeper forms & lists open in dedicated single-purpose drawers.
 */
export function InputsPage() {
  const { state } = useStore()
  const { openImport } = useShell()
  const toast = useToast()
  const [params, setParams] = useSearchParams()
  const tz = state.settings.timezone ?? 'UTC'

  const [connections, setConnections] = useState<ConnectionItem[]>([])
  const [calendarCount, setCalendarCount] = useState(0)
  const [conflictCount, setConflictCount] = useState(0)
  const [geofenceCount, setGeofenceCount] = useState(0)
  const [latestSignalAt, setLatestSignalAt] = useState('')
  const [mcpKeyCount, setMcpKeyCount] = useState(0)
  const [connBusy, setConnBusy] = useState(false)
  const [inspectConn, setInspectConn] = useState<ConnectionItem | null>(null)
  const [modalConn, setModalConn] = useState<{ open: boolean; editing: ConnectionItem | null }>({ open: false, editing: null })
  const [deleteConn, setDeleteConn] = useState<ConnectionItem | null>(null)
  const [webhookCred, setWebhookCred] = useState<{ id: string; token: string } | null>(null)
  const [testingConnId, setTestingConnId] = useState('')
  const [connTestResults, setConnTestResults] = useState<Record<string, ConnectorTestResult>>({})

  const refreshOverview = useCallback(async () => {
    const [connRes, calRes, geoRes, sigRes, mcpRes] = await Promise.allSettled([
      api<ConnectionItem[]>('/v1/connectors'),
      api<CalendarView>('/v1/workspace/calendar?days=14'),
      api<{ items: GeofenceEntry[] }>('/v1/places/geofences'),
      api<SignalTimeline>('/v1/signals?limit=1'),
      api<{ keys?: MCPKeyView[] }>('/v1/workspace/mcp-keys'),
    ])
    if (connRes.status === 'fulfilled' && Array.isArray(connRes.value)) setConnections(connRes.value)
    if (calRes.status === 'fulfilled' && calRes.value) {
      setCalendarCount(calRes.value.events?.length ?? 0)
      setConflictCount(calRes.value.conflicts?.length ?? 0)
    }
    if (geoRes.status === 'fulfilled' && Array.isArray(geoRes.value?.items)) {
      setGeofenceCount(geoRes.value.items.length)
    }
    if (sigRes.status === 'fulfilled' && sigRes.value?.items?.[0]?.occurredAt) {
      setLatestSignalAt(sigRes.value.items[0].occurredAt)
    }
    if (mcpRes.status === 'fulfilled' && Array.isArray(mcpRes.value?.keys)) {
      setMcpKeyCount(mcpRes.value.keys.filter((k) => !k.revokedAt).length)
    }
  }, [])

  const x = useXConnection()
  const butler = useButler()
  const gm = useGoogleConnection(() => void refreshOverview())

  useEffect(() => {
    let alive = true
    Promise.allSettled([
      api<ConnectionItem[]>('/v1/connectors'),
      api<CalendarView>('/v1/workspace/calendar?days=14'),
      api<{ items: GeofenceEntry[] }>('/v1/places/geofences'),
      api<SignalTimeline>('/v1/signals?limit=1'),
      api<{ keys?: MCPKeyView[] }>('/v1/workspace/mcp-keys'),
    ]).then(([connRes, calRes, geoRes, sigRes, mcpRes]) => {
      if (!alive) return
      if (connRes.status === 'fulfilled' && Array.isArray(connRes.value)) setConnections(connRes.value)
      if (calRes.status === 'fulfilled' && calRes.value) {
        setCalendarCount(calRes.value.events?.length ?? 0)
        setConflictCount(calRes.value.conflicts?.length ?? 0)
      }
      if (geoRes.status === 'fulfilled' && Array.isArray(geoRes.value?.items)) {
        setGeofenceCount(geoRes.value.items.length)
      }
      if (sigRes.status === 'fulfilled' && sigRes.value?.items?.[0]?.occurredAt) {
        setLatestSignalAt(sigRes.value.items[0].occurredAt)
      }
      if (mcpRes.status === 'fulfilled' && Array.isArray(mcpRes.value?.keys)) {
        setMcpKeyCount(mcpRes.value.keys.filter((k) => !k.revokedAt).length)
      }
    })
    return () => {
      alive = false
    }
  }, [])

  // Auto-poll connectors while any enabled connector is actively syncing.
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

  // Handle ?panel=import by launching the global import drawer cleanly.
  const rawPanel = params.get('panel') || ''
  useEffect(() => {
    if (rawPanel !== 'import') return
    openImport()
    setParams(
      (cur) => {
        const next = new URLSearchParams(cur)
        next.delete('panel')
        return next
      },
      { replace: true },
    )
  }, [rawPanel, openImport, setParams])

  const activePanel: InputsPanel =
    rawPanel === 'x-settings' || rawPanel === 'x-feed' || rawPanel === 'gmail-settings' || rawPanel === 'gmail-inbox' || rawPanel === 'butler' || rawPanel === 'calendar' || rawPanel === 'sensors' || rawPanel === 'mcp'
      ? rawPanel
      : ''

  const openPanel = (panel: InputsPanel) => {
    setParams(
      (cur) => {
        const next = new URLSearchParams(cur)
        if (panel) next.set('panel', panel)
        else next.delete('panel')
        return next
      },
      { replace: true },
    )
  }

  const testConnector = async (c: ConnectionItem) => {
    setTestingConnId(c.id)
    try {
      const res = await api<ConnectorTestResult>('/v1/connectors/test', {
        id: c.id,
        expected_version: c.version,
        enabled: c.enabled,
        name: c.name,
        kind: c.kind,
        url: c.url ?? '',
        token_env: c.token_env ?? '',
        interval_seconds: c.interval_seconds || 600,
        config: c.config ?? {},
      })
      setConnTestResults((prev) => ({ ...prev, [c.id]: res }))
      toast.show(
        res.ok
          ? `「${c.name}」连通正常${res.latencyMs > 0 ? `（${res.latencyMs}ms）` : ''}`
          : `「${c.name}」连通未通过：${res.message}`,
      )
    } catch (e) {
      const msg = e instanceof Error ? e.message : '测试连通失败'
      setConnTestResults((prev) => ({
        ...prev,
        [c.id]: { ok: false, kind: c.kind, latencyMs: 0, message: msg },
      }))
      toast.show(`「${c.name}」${msg}`)
    } finally {
      setTestingConnId('')
    }
  }

  const syncConnector = async (c: ConnectionItem) => {
    setConnBusy(true)
    try {
      await api(`/v1/connectors/${encodeURIComponent(c.id)}/sync`, { expected_version: c.version })
      toast.show(`已触发「${c.name}」同步`)
      await refreshOverview()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '触发同步失败')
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
        interval_seconds: c.interval_seconds || 600,
        config: c.config ?? {},
        enabled: !c.enabled,
      })
      toast.show(c.enabled ? `已暂停「${c.name}」` : `已恢复「${c.name}」`)
      await refreshOverview()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '切换状态失败')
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
      toast.show(`已删除「${target.name}」`)
      await refreshOverview()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '删除连接器失败')
    } finally {
      setConnBusy(false)
    }
  }

  const primaryAcc = gm.connectedAccounts[0]

  return (
    <SettingsShell
      active="inputs"
      title="外部接入"
      subtitle="管理邮箱、日历、常用地点与持续同步通道；随时导入聊天、邮件或日历文件。"
      headerAside={
        <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
          <Button variant="primary" size="sm" icon={<Upload size={14} />} onClick={openImport}>
            导入文件
          </Button>
          <Button size="sm" icon={<Plus size={14} />} onClick={() => setModalConn({ open: true, editing: null })}>
            添加连接器
          </Button>
        </div>
      }
    >
      <div className="in-embedded">

      {/* Channel Status Card Grid (2 cols desktop, 1 col mobile) */}
      <section className="in-channel-grid" aria-label="主要接入通道">
        {/* 1. Gmail Card */}
        <article className="in-channel-card">
          <div className="in-channel-top">
            <span className="in-icon-badge google"><Mail size={16} /></span>
            <div className="grow" style={{ minWidth: 0 }}>
              <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                <h2 className="in-channel-name">Gmail</h2>
                <Tag tone={gm.google?.connected ? 'success' : gm.google?.configured ? 'info' : 'neutral'}>
                  {gm.google?.connected
                    ? gm.connectedAccounts.length > 1
                      ? `已连接 ${gm.connectedAccounts.length} 个账号`
                      : '已连接'
                    : gm.google?.configured
                      ? '待授权'
                      : '未配置'}
                </Tag>
              </div>
              <p className="tiny muted in-channel-meta">
                {gm.google?.connected
                  ? [
                      primaryAcc?.email,
                      primaryAcc?.lastSyncAt ? `上次同步 ${formatTimestamp(primaryAcc.lastSyncAt, tz)}` : '尚未同步',
                    ].filter(Boolean).join(' · ')
                  : 'OAuth 2.0 只读直连，支持多账号、附件与后台定时同步'}
              </p>
            </div>
          </div>

          {gm.gBusy && gm.gProgress && (
            <div className="in-progress-box" role="status" aria-live="polite">
              <div className="spread tiny">
                <strong>{gm.gProgress.message || '正在同步 Gmail…'}</strong>
                <span className="muted">{gm.progressPct}%</span>
              </div>
              <div className="in-progress-track">
                <div className="in-progress-fill" style={{ width: `${gm.progressPct}%` }} />
              </div>
            </div>
          )}

          {gm.gSyncSummary && (
            <div className="in-status-note tiny" role="status">
              <div className="spread" style={{ gap: 8, flexWrap: 'wrap' }}>
                <span>{gm.gSyncSummary}</span>
                {gm.gSyncNextToken && (
                  <Button
                    size="sm"
                    variant="primary"
                    disabled={gm.gBusy}
                    onClick={() => void gm.syncGoogleNow({ account: gm.gSyncAccount, pageToken: gm.gSyncNextToken })}
                  >
                    继续同步下一页
                  </Button>
                )}
              </div>
            </div>
          )}

          <div className="in-channel-actions">
            {gm.google?.connected ? (
              <>
                <Button size="sm" variant="primary" disabled={gm.gBusy} onClick={() => void gm.syncGoogleNow()}>
                  <RefreshCw size={12} /> 立即同步
                </Button>
                <Button size="sm" variant="quiet" onClick={() => openPanel('gmail-inbox')}>
                  <Eye size={12} /> 查看邮件 ({gm.gmailPage.total})
                </Button>
              </>
            ) : (
              <Button
                size="sm"
                variant="primary"
                disabled={gm.gBusy}
                onClick={() => (gm.google?.configured ? void gm.startGoogleSignIn(false) : openPanel('gmail-settings'))}
              >
                {gm.google?.configured ? '连接 Gmail' : '配置并连接'}
              </Button>
            )}
            <Button size="sm" variant="quiet" onClick={() => openPanel('gmail-settings')}>
              <Settings2 size={12} /> 同步设置
            </Button>
          </div>
        </article>

        <article className="in-channel-card">
          <div className="in-channel-top">
            <span className="in-icon-badge"><Send size={16} /></span>
            <div className="grow" style={{ minWidth: 0 }}>
              <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                <h2 className="in-channel-name">Butler 邮件巡检与发信审批</h2>
                <Tag tone={butler.sender?.connected ? 'success' : 'neutral'}>
                  gmail.send {butler.sender ? (butler.sender.connected ? '已连接' : '未连接') : (butler.error ? '状态未知' : '读取中')}
                </Tag>
              </div>
              <p className="tiny muted in-channel-meta">
                {butler.loaded && <strong>{butler.pendingCount} 项待审批 · </strong>}
                巡检来信与账单到期日，逐封批准后发信
              </p>
            </div>
          </div>
          <div className="in-channel-actions">
            <Button size="sm" variant="primary" onClick={() => openPanel('butler')}>审批与发信设置</Button>
            <Button size="sm" variant="quiet" disabled={butler.busy} onClick={() => void butler.patrol()}>
              <RefreshCw size={12} />立即巡检
            </Button>
          </div>
        </article>

        <article className="in-channel-card">
          <div className="in-channel-top">
            <span className="in-icon-badge" aria-hidden="true">𝕏</span>
            <div className="grow" style={{ minWidth: 0 }}>
              <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                <h2 className="in-channel-name">X (Twitter)</h2>
                <Tag tone={x.status?.connected ? 'success' : 'neutral'}>
                  {x.status?.connected ? `已连接 ${x.status.accounts.length} 个账号` : x.status?.configured ? '待连接' : '未配置'}
                </Tag>
              </div>
              <p className="tiny muted in-channel-meta">
                {x.status?.connected
                  ? `${x.status.autoSync ? `每 ${formatXInterval(x.status.syncIntervalMinutes)} 自动同步` : '手动/按需同步（省费）'} · ` +
                    x.status.accounts.map((a) => `@${a.username} · ${a.mode === 'app' ? '仅公开推文 · ' : ''}${a.lastSyncAt ? formatTimestamp(a.lastSyncAt, tz) : '尚未同步'}`).join(' / ')
                  : '只读同步推文、收藏与点赞，支持 OAuth 2.0 或令牌直连'}
              </p>
              {x.status?.accounts.map((a) => <XCooldown key={a.userId} account={a} />)}
            </div>
          </div>
          {x.summary && <div className="in-status-note tiny" role="status">{x.summary}</div>}
          <div className="in-channel-actions">
            {x.status?.connected && <Button size="sm" variant="primary" disabled={x.busy} onClick={() => void x.sync()}>
              <RefreshCw size={12} />立即同步
            </Button>}
            <Button size="sm" variant={x.status?.connected ? 'quiet' : 'primary'} onClick={() => openPanel('x-settings')}>
              <Settings2 size={12} />{x.status?.connected ? '管理 X 账号' : '连接 X'}
            </Button>
            <Button size="sm" variant="quiet" onClick={() => openPanel('x-feed')}><Eye size={12} />查看内容</Button>
          </div>
        </article>

        {/* 2. Calendar Card */}
        <article className="in-channel-card">
          <div className="in-channel-top">
            <span className="in-icon-badge"><CalendarDays size={16} /></span>
            <div className="grow" style={{ minWidth: 0 }}>
              <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                <h2 className="in-channel-name">日历与日程</h2>
                {conflictCount > 0 ? (
                  <Tag tone="warning">{conflictCount} 处重叠</Tag>
                ) : (
                  <Tag tone="neutral">未来 14 天 {calendarCount} 项</Tag>
                )}
              </div>
              <p className="tiny muted in-channel-meta">
                {gm.gSyncCal ? '已开启 Google 日历同步' : '支持 Google 多日历勾选与 ICS 课表订阅'}
              </p>
            </div>
          </div>
          <div className="in-channel-actions">
            <Button size="sm" onClick={() => openPanel('calendar')}>
              查看日历与选择
            </Button>
          </div>
        </article>

        {/* 3. Sensors & Geofences Card */}
        <article className="in-channel-card">
          <div className="in-channel-top">
            <span className="in-icon-badge"><Compass size={16} /></span>
            <div className="grow" style={{ minWidth: 0 }}>
              <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                <h2 className="in-channel-name">随身感知与常用地点</h2>
                <Tag tone="neutral">{geofenceCount} 个地点</Tag>
              </div>
              <p className="tiny muted in-channel-meta">
                {latestSignalAt ? `最近信号 ${formatTimestamp(latestSignalAt, tz)}` : '常用地点地理围栏与 0-LLM 状态信号（语音输入已集成到秘书输入框）'}
              </p>
            </div>
          </div>
          <div className="in-channel-actions">
            <Button size="sm" onClick={() => openPanel('sensors')}>
              管理地点与信号
            </Button>
          </div>
        </article>

        {/* 4. Local Coding Terminal MCP Service */}
        <article className="in-channel-card">
          <div className="in-channel-top">
            <span className="in-icon-badge"><Terminal size={16} /></span>
            <div className="grow" style={{ minWidth: 0 }}>
              <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                <h2 className="in-channel-name">写代码工具 (MCP)</h2>
                <Tag tone={mcpKeyCount > 0 ? 'success' : 'neutral'}>
                  {mcpKeyCount > 0 ? `已签发 ${mcpKeyCount} 把钥匙` : '本机就绪'}
                </Tag>
              </div>
              <p className="tiny muted in-channel-meta">
                按隐私抽屉签发本地终端钥匙（默认仅开放公开 + 工作），外部写操作全留版本可撤回。
              </p>
            </div>
          </div>
          <div className="in-channel-actions">
            <Button size="sm" variant={mcpKeyCount > 0 ? 'default' : 'primary'} onClick={() => openPanel('mcp')}>
              管理 MCP 钥匙
            </Button>
          </div>
        </article>

        {/* 5. Web Search Engines Pool (moved from Models page to keep Models pure) */}
        <SearchProviderCard />

        {/* 6. Companion & Models Shortcuts */}
        <article className="in-channel-card">
          <div className="in-channel-top">
            <span className="in-icon-badge"><MessageCircle size={16} /></span>
            <div className="grow" style={{ minWidth: 0 }}>
              <h2 className="in-channel-name">Telegram 与模型通道</h2>
              <p className="tiny muted in-channel-meta">
                Telegram 0-Token 助手（定位打卡、丢 .ics/.eml、提醒）与模型订阅统一在设置中管理。
              </p>
            </div>
          </div>
          <div className="in-channel-actions">
            <Link className="btn btn-sm btn-quiet" to="/settings">
              Telegram 与提醒 <ArrowUpRight size={12} />
            </Link>
            <Link className="btn btn-sm btn-quiet" to="/settings?tab=models">
              <Sliders size={12} /> 模型与预算 <ArrowUpRight size={12} />
            </Link>
          </div>
        </article>
      </section>

      {webhookCred && (
        <div className="callout stack-sm" style={{ marginBottom: 14 }}>
          <strong>Webhook 密钥仅显示这一次，请立即保存到发送端：</strong>
          <code className="tiny" style={{ overflowWrap: 'anywhere' }}>{window.location.origin}/v1/connectors/{webhookCred.id}/records</code>
          <code className="tiny" style={{ overflowWrap: 'anywhere' }}>Authorization: Bearer {webhookCred.token}</code>
          <div>
            <Button size="sm" onClick={() => setWebhookCred(null)}>已保存，隐藏密钥</Button>
          </div>
        </div>
      )}

      {/* Generic Connectors List */}
      <section className="in-card" aria-label="持续同步连接器">
        <div className="in-card-head">
          <div className="in-card-title">
            <span className="in-icon-badge"><Radio size={16} /></span>
            <div>
              <h2>持续同步连接器（{connections.length}）</h2>
              <p className="tiny muted">IMAP 邮箱、ICS 日历订阅、Webhook 推送、HTTP 轮询与本地目录。</p>
            </div>
          </div>
          <Button size="sm" variant="quiet" icon={<Plus size={13} />} onClick={() => setModalConn({ open: true, editing: null })}>
            新增
          </Button>
        </div>

        {connections.length === 0 ? (
          <p className="small muted" style={{ margin: '6px 0 0' }}>
            还没有配置自定义连接器。点右上角「添加连接器」可接入学校课表 ICS、任意 IMAP 邮箱或 Webhook。
          </p>
        ) : (
          <div className="in-conn-list">
            {connections.map((c) => {
              const imapMailbox = typeof c.config?.mailbox === 'string' && c.config.mailbox ? c.config.mailbox : ''
              const isPullable =
                c.kind === 'poll' ||
                c.kind === 'folder' ||
                c.kind === 'email_imap' ||
                c.kind === 'calendar_ics' ||
                (c.kind === 'yufolo' && Boolean(c.url))
              const testRes = connTestResults[c.id]
              const isTesting = testingConnId === c.id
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
                      {c.last_sync ? ` · 最近 ${formatTimestamp(c.last_sync, tz)}` : ''}
                      {imapMailbox ? ` · ${imapMailbox}` : ''}
                    </div>
                    {c.error && <p className="form-error" role="alert" style={{ marginTop: 4 }}>同步异常：{c.error}</p>}
                  </div>
                  <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                    <Button size="sm" variant="quiet" onClick={() => setInspectConn(c)}>
                      <Eye size={12} /> 查看已同步
                    </Button>
                    <Button
                      size="sm"
                      variant="quiet"
                      disabled={connBusy || isTesting}
                      aria-label={`测试连通 ${c.name}`}
                      onClick={() => void testConnector(c)}
                    >
                      <FlaskConical size={12} /> {isTesting ? '测试中…' : '测试连通'}
                    </Button>
                    {isPullable && c.enabled && (
                      <Button size="sm" disabled={connBusy || c.status === 'syncing'} onClick={() => void syncConnector(c)}>
                        <RefreshCw size={12} /> 同步
                      </Button>
                    )}
                    <Button size="sm" variant="quiet" disabled={connBusy} onClick={() => setModalConn({ open: true, editing: c })}>
                      <Pencil size={12} /> 编辑
                    </Button>
                    <Button size="sm" variant="quiet" disabled={connBusy} onClick={() => void toggleConnector(c)}>
                      {c.enabled ? '暂停' : '恢复'}
                    </Button>
                    <Button size="sm" variant="quiet" disabled={connBusy} onClick={() => setDeleteConn(c)} aria-label={`删除 ${c.name}`}>
                      <Trash2 size={12} />
                    </Button>
                  </div>
                  {testRes && (
                    <div
                      className={testRes.ok ? 'in-status-note in-conn-test-result' : 'callout callout-danger in-conn-test-result'}
                      role="status"
                    >
                      <div className="spread" style={{ gap: 8, alignItems: 'flex-start' }}>
                        <div className="tiny">
                          <strong>{testRes.ok ? '连通正常' : '连通未通过'}</strong>
                          {testRes.latencyMs > 0 ? `（${testRes.latencyMs} ms）` : ''}：{testRes.message}
                          {testRes.samples && testRes.samples.length > 0 && (
                            <div style={{ marginTop: 3 }}>示例：{testRes.samples.join(' / ')}</div>
                          )}
                        </div>
                        <button
                          type="button"
                          className="link-btn tiny"
                          aria-label={`关闭 ${c.name} 测试结果`}
                          onClick={() =>
                            setConnTestResults((prev) => {
                              const next = { ...prev }
                              delete next[c.id]
                              return next
                            })
                          }
                        >
                          收起
                        </button>
                      </div>
                    </div>
                  )}
                </div>
              )
            })}
          </div>
        )}
      </section>

      {/* Single-Purpose Drawers */}
      {activePanel === 'butler' && <ButlerDrawer butler={butler} onClose={() => openPanel('')} />}
      {activePanel === 'x-settings' && <XSettingsSheet x={x} onClose={() => openPanel('')} />}
      {activePanel === 'x-feed' && <XFeedSheet x={x} onClose={() => openPanel('')} />}
      {activePanel === 'gmail-settings' && (
        <GmailSettingsSheet
          gm={gm}
          onOpenButler={() => openPanel('butler')}
          onOpenCalendar={() => openPanel('calendar')}
          onClose={() => openPanel('')}
        />
      )}
      {activePanel === 'gmail-inbox' && (
        <GmailInboxSheet gm={gm} onClose={() => openPanel('')} />
      )}
      {activePanel === 'calendar' && (
        <CalendarDrawer gm={gm} onClose={() => openPanel('')} />
      )}
      {activePanel === 'sensors' && (
        <SensorsDrawer onChanged={() => void refreshOverview()} onClose={() => openPanel('')} />
      )}
      {activePanel === 'mcp' && (
        <MCPKeysDrawer onChanged={setMcpKeyCount} onClose={() => openPanel('')} />
      )}
      {inspectConn && (
        <ChannelItemsSheet connection={inspectConn} onClose={() => setInspectConn(null)} />
      )}
      {modalConn.open && (
        <ConnectorModal
          editing={modalConn.editing}
          onSaved={(cred) => {
            if (cred) setWebhookCred(cred)
            void refreshOverview()
          }}
          onClose={() => setModalConn({ open: false, editing: null })}
        />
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
            将停止该通道同步并删除配置；此前导入的原文与记忆 100% 保留。
          </p>
        </ConfirmModal>
      )}
      </div>
    </SettingsShell>
  )
}
