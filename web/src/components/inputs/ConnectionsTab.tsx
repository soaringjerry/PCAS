import { useCallback, useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'
import { CalendarDays, CheckCircle2, Copy, LogOut, Mail, Plus, Radio, RefreshCw, ShieldCheck } from 'lucide-react'
import type { ConnectionItem, GoogleStatusView } from '../../domain/inputs'
import { formatTimestamp } from '../../domain/time'
import { api } from '../../store/api'
import { useStore } from '../../store/context'
import { useToast } from '../../store/toast'
import { Select, Stepper } from '../controls'
import { Button, Fold, Spinner, Switch, Tag } from '../ui'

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

export function ConnectionsTab({ onSynced }: { onSynced?: () => void }) {
  const { state } = useStore()
  const toast = useToast()
  const [params, setParams] = useSearchParams()
  const tz = state.settings.timezone ?? 'UTC'

  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState('')
  const [connections, setConnections] = useState<ConnectionItem[]>([])
  const [google, setGoogle] = useState<GoogleStatusView | null>(null)

  // Google OAuth form state (keep user's Gmail query edits safe from background reload clobbering)
  const [gClientId, setGClientId] = useState('')
  const [gClientSecret, setGClientSecret] = useState('')
  const [gQuery, setGQuery] = useState('newer_than:30d -category:promotions -category:social')
  const gQueryDirty = useRef(false)
  const [gSyncCal, setGSyncCal] = useState(false)
  const [gAutoStudio, setGAutoStudio] = useState(true)
  const [gBusy, setGBusy] = useState(false)
  const [gSyncSummary, setGSyncSummary] = useState('')
  const [gConfigOpen, setGConfigOpen] = useState(false)

  // Add connector form state
  const [connKind, setConnKind] = useState<'email_imap' | 'calendar_ics' | 'webhook' | 'poll' | 'folder'>('calendar_ics')
  const [connName, setConnName] = useState('')
  const [connUrl, setConnUrl] = useState('')
  const [connHost, setConnHost] = useState('')
  const [connUser, setConnUser] = useState('')
  const [connPort, setConnPort] = useState('993')
  const [connTokenEnv, setConnTokenEnv] = useState('')
  const [connInterval, setConnInterval] = useState(600)
  const [connBusy, setConnBusy] = useState(false)
  const [webhookCred, setWebhookCred] = useState<{ id: string; token: string } | null>(null)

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
        setGSyncCal(Boolean(gv.syncCalendar))
        setGAutoStudio(Boolean(gv.autoCreateStudio))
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
      if (alive) applyLoadedData(connRes, googleRes)
    })
    return () => {
      alive = false
    }
  }, [applyLoadedData])

  // Handle Google OAuth redirect feedback once.
  useEffect(() => {
    const gResult = params.get('google')
    if (!gResult) return
    if (gResult === 'connected') {
      toast.show('Google 账号已成功授权连接！点击「立即同步」即可拉取邮件与日程')
      Promise.allSettled([
        api<ConnectionItem[]>('/v1/connectors'),
        api<GoogleStatusView>('/v1/connectors/google/status'),
      ]).then(([connRes, googleRes]) => applyLoadedData(connRes, googleRes))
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
  }, [params, setParams, toast, applyLoadedData])

  const saveGoogleConfig = async () => {
    setGBusy(true)
    try {
      const updated = await api<GoogleStatusView>(
        '/v1/connectors/google/config',
        {
          clientId: gClientId.trim(),
          clientSecret: gClientSecret.trim(),
          gmailQuery: gQuery.trim(),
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
      toast.show('Google OAuth 配置与同步偏好已保存')
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '保存 Google 配置失败')
    } finally {
      setGBusy(false)
    }
  }

  const updateGooglePref = async (patch: { syncCalendar?: boolean; autoCreateStudio?: boolean }) => {
    const prevCal = gSyncCal
    const prevStudio = gAutoStudio
    if (patch.syncCalendar !== undefined) setGSyncCal(patch.syncCalendar)
    if (patch.autoCreateStudio !== undefined) setGAutoStudio(patch.autoCreateStudio)
    try {
      const updated = await api<GoogleStatusView>('/v1/connectors/google/config', patch, 'PUT')
      setGoogle(updated)
      toast.show('同步偏好已保存')
    } catch (e) {
      // Roll back optimistic toggle on failure
      setGSyncCal(prevCal)
      setGAutoStudio(prevStudio)
      toast.show(e instanceof Error ? e.message : '更新同步偏好失败')
    }
  }

  const startGoogleSignIn = async () => {
    setGBusy(true)
    try {
      const res = await api<{ authUrl: string }>('/v1/connectors/google/auth-url', { includeCalendar: gSyncCal })
      if (res.authUrl) {
        window.location.href = res.authUrl
      }
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '无法发起 Google 授权登录')
      setGBusy(false)
    }
  }

  const syncGoogleNow = async () => {
    setGBusy(true)
    setGSyncSummary('')
    try {
      const res = await api<{
        fetched: number
        imported: number
        duplicates: number
        studiosCreated: number
        calendarEvents: number
        calendarWarning?: string
        status?: GoogleStatusView
      }>('/v1/connectors/google/sync', {
        query: gQuery.trim(),
        syncCalendar: gSyncCal,
        autoCreateStudio: gAutoStudio,
      })
      if (res.status) setGoogle(res.status)
      const parts = [`扫描 ${res.fetched} 封`, `新增 ${res.imported} 封`, `去重 ${res.duplicates} 封`]
      if (res.studiosCreated > 0) parts.push(`自动建工作室 ${res.studiosCreated} 个`)
      if (res.calendarEvents > 0) parts.push(`同步日历 ${res.calendarEvents} 条`)
      if (res.calendarWarning) parts.push(res.calendarWarning)
      const summary = parts.join(' · ')
      setGSyncSummary(summary)
      toast.show(`Gmail 同步完成：${summary}`)
      onSynced?.()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : 'Gmail 同步失败')
    } finally {
      setGBusy(false)
    }
  }

  const disconnectGoogle = async () => {
    setGBusy(true)
    try {
      const updated = await api<GoogleStatusView>('/v1/connectors/google/connection', undefined, 'DELETE')
      setGoogle(updated)
      setGSyncSummary('')
      toast.show('已安全断开 Google 账号（已导入的记忆 100% 保留）')
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '断开 Google 账号失败')
    } finally {
      setGBusy(false)
    }
  }

  const createConnector = async () => {
    if (!connName.trim()) {
      toast.show('请填写接入名称')
      return
    }
    setConnBusy(true)
    try {
      const body: Record<string, unknown> = {
        name: connName.trim(),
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
          mailbox: 'INBOX',
        }
      }
      const res = await api<{ connection: ConnectionItem; webhook_token?: string }>('/v1/connectors', body)
      if (res.webhook_token) {
        setWebhookCred({ id: res.connection.id, token: res.webhook_token })
      }
      setConnName('')
      setConnUrl('')
      setConnHost('')
      setConnUser('')
      setConnTokenEnv('')
      toast.show('实时连接已保存')
      await loadData()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '保存连接失败，请检查地址与必填项')
    } finally {
      setConnBusy(false)
    }
  }

  const syncConnector = async (c: ConnectionItem) => {
    setConnBusy(true)
    try {
      await api(`/v1/connectors/${c.id}/sync`, { expected_version: c.version })
      toast.show(`已触发「${c.name}」立即同步`)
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

  return (
    <div className="stack">
      {loadError && (
        <div className="callout" role="alert">
          <span>部分连接状态读取失败：{loadError}</span>{' '}
          <Button size="sm" onClick={() => void loadData()}>重试</Button>
        </div>
      )}

      {/* 1. Primary Featured Card: Sign in with Google (Gmail + Calendar) */}
      <section className="in-card in-card-featured">
        <div className="in-card-head">
          <div className="in-card-title">
            <span className="in-icon-badge google"><Mail size={17} /></span>
            <div>
              <h2>Gmail 一键授权接入（Sign in with Google）</h2>
              <p className="small muted">官方 OAuth 2.0 + PKCE 只读直连，自动抓取重要邮件、识别作业筹备工作室，并可选同步 Google 日历。</p>
            </div>
          </div>
          <Tag tone={google?.connected ? 'success' : google?.configured ? 'info' : 'neutral'}>
            {google?.connected ? '已连接' : google?.configured ? '待授权登录' : '未配置凭据'}
          </Tag>
        </div>

        <div className="in-google-body">
          {google?.connected ? (
            <div className="in-connected-bar">
              <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
                <CheckCircle2 size={16} className="in-ok-icon" />
                <strong>{google.email || 'Google 账号已授权'}</strong>
                {google.lastSyncAt && (
                  <span className="tiny muted">
                    最近同步 {formatTimestamp(google.lastSyncAt, tz)} · 新增 {google.lastSyncImported} 封
                  </span>
                )}
              </div>
              <div className="row" style={{ gap: 8 }}>
                <Button size="sm" variant="primary" disabled={gBusy} onClick={() => void syncGoogleNow()}>
                  <RefreshCw size={13} /> 立即同步 Gmail
                </Button>
                <Button size="sm" variant="quiet" disabled={gBusy} onClick={() => void disconnectGoogle()}>
                  <LogOut size={13} /> 断开
                </Button>
              </div>
            </div>
          ) : (
            <div className="in-action-strip">
              <Button variant="primary" disabled={gBusy || !google?.configured} onClick={() => void startGoogleSignIn()}>
                <ShieldCheck size={15} /> 使用 Google 登录并连接 Gmail
              </Button>
              {!google?.configured && (
                <span className="tiny muted">先在下方填好 Google OAuth Client ID 与 Secret 即可解锁一键登录。</span>
              )}
            </div>
          )}

          {gSyncSummary && <p className="in-status-note" role="status">{gSyncSummary}</p>}
          {google?.lastError && <p className="form-error" role="alert">上次同步异常：{google.lastError}</p>}

          {/* Preferences with clear visible labels */}
          <div className="in-pref-grid">
            <div className="in-pref-toggle">
              <Switch
                label="同步 Google 日历"
                checked={gSyncCal}
                onChange={(v) => void updateGooglePref({ syncCalendar: v })}
              />
              <div>
                <div className="small"><strong>同步 Google 日历</strong></div>
                <div className="tiny muted">同时拉取未来 30 天主日历进入冲突雷达</div>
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
                <div className="tiny muted">检测到课程作业/明确交付截止时自动创建项目与清单</div>
              </div>
            </div>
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
            <Button size="sm" disabled={gBusy} onClick={() => void saveGoogleConfig()}>
              保存过滤规则
            </Button>
          </div>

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

      {/* 2. Active Connectors List */}
      <section className="in-card">
        <div className="in-card-head">
          <div className="in-card-title">
            <span className="in-icon-badge"><Radio size={17} /></span>
            <div>
              <h2>已配置的持续接入通道（{connections.length}）</h2>
              <p className="small muted">涵盖日历 ICS 订阅、邮箱 IMAP、Webhook 推送、HTTP 轮询与本地收件目录。</p>
            </div>
          </div>
        </div>

        {connections.length === 0 ? (
          <p className="small muted" style={{ margin: '4px 0 0' }}>还没有配置持续同步通道。在下方添加一个日历订阅、IMAP 邮箱或外部应用推送即可开始。</p>
        ) : (
          <div className="in-conn-list">
            {connections.map((c) => (
              <div key={c.id} className="in-conn-row">
                <div className="grow">
                  <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                    <strong>{c.name}</strong>
                    <Tag tone="info">{KIND_LABELS[c.kind] ?? c.kind}</Tag>
                    <Tag tone={c.error ? 'danger' : c.enabled ? 'success' : 'neutral'}>
                      {c.enabled ? (STATUS_LABELS[c.status] ?? c.status) : '已暂停'}
                    </Tag>
                  </div>
                  <div className="tiny muted" style={{ marginTop: 4 }}>
                    已导入 {c.imported} 条
                    {c.last_sync ? ` · 最近同步 ${formatTimestamp(c.last_sync, tz)}` : ''}
                    {c.url ? ` · ${c.url}` : ''}
                    {c.folder ? ` · 目录 PCAS_INBOX_DIR/${c.folder}` : ''}
                  </div>
                  {c.error && <p className="form-error" role="alert" style={{ marginTop: 4 }}>同步异常：{c.error}</p>}
                  {c.gaps?.length > 0 && <p className="tiny muted" style={{ marginTop: 2 }}>{c.gaps.join('；')}</p>}
                </div>
                <div className="row" style={{ gap: 6 }}>
                  {c.kind !== 'webhook' && c.enabled && (
                    <Button size="sm" disabled={connBusy} onClick={() => void syncConnector(c)}>
                      <RefreshCw size={13} /> 同步
                    </Button>
                  )}
                  <Button size="sm" variant="quiet" disabled={connBusy} onClick={() => void toggleConnector(c)}>
                    {c.enabled ? '暂停' : '恢复'}
                  </Button>
                </div>
              </div>
            ))}
          </div>
        )}

        {/* Unified Add Connector Fold */}
        <div style={{ marginTop: 12 }}>
          <Fold title="新增实时接入通道（日历订阅 / 邮箱 IMAP / Webhook / 轮询 / 目录）" summary="支持学校课表 webcal://、企业邮箱 IMAP 或第三方应用推送">
            <div className="stack-sm" style={{ paddingTop: 8 }}>
              <div className="hub-form-grid">
                <label className="field">
                  <span className="tiny muted">接入方式</span>
                  <Select
                    label="接入方式"
                    value={connKind}
                    onChange={setConnKind}
                    options={[
                      { value: 'calendar_ics', label: '日历订阅（ICS / webcal://）', hint: '0 Token 定时同步课表与会议进冲突雷达' },
                      { value: 'email_imap', label: '邮箱直连（TLS IMAP）', hint: '按 UID 增量拉取邮件，密码仅存环境变量' },
                      { value: 'webhook', label: '外部应用推送（Webhook）', hint: '签发只写 Bearer Token，由对方主动推送' },
                      { value: 'poll', label: '定时读取 HTTP 数据源', hint: '定时按游标拉取标准 JSON 记录' },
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

              <div>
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
    </div>
  )
}
