import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import {
  ArrowUpRight,
  CalendarDays,
  CheckCircle2,
  Clock,
  Copy,
  FileText,
  LogOut,
  Paperclip,
  RefreshCw,
  Search,
  ShieldCheck,
  Sparkles,
  UserPlus,
} from 'lucide-react'
import type { ChannelSourceItem, GmailBackfillOptions, GoogleAccountSummary } from '../../domain/inputs'
import { formatTimestamp } from '../../domain/time'
import { useStore } from '../../store/context'
import { useToast } from '../../store/toast'
import { Select } from '../controls'
import { ConfirmModal, SideSheet } from '../Overlay'
import { SourceSheet } from '../SourceSheet'
import { Button, Fold, Spinner, Switch, Tag } from '../ui'
import {
  EMAIL_STATUS_FILTERS,
  GMAIL_QUERY_PRESETS,
  INTERVAL_OPTIONS,
  MAX_RESULT_OPTIONS,
  type GoogleConnectionState,
} from './useGoogleConnection'

const backfillWindows = [
  { value: '90', label: '近 90 天' },
  { value: '180', label: '近 180 天' },
  { value: '365', label: '近 1 年（推荐默认）' },
  { value: '-1', label: '不限年份（高消耗）' },
]
const backfillLimits = [100, 300, 1000, 3000].map((cap) => ({
  value: String(cap),
  label: `最多入库 ${cap} 封${cap === 300 ? '（推荐默认）' : ''}`,
}))

function GmailBackfill({ gm, account, timezone }: {
  gm: GoogleConnectionState
  account: GoogleAccountSummary
  timezone: string
}) {
  const { email, fullBackfill, backfillCompletedAt, backfillPageToken, backfillCapReached } = account
  const [draft, setDraft] = useState<Partial<GmailBackfillOptions>>({})
  const [confirm, setConfirm] = useState<'enable' | 'sync' | null>(null)
  const label = '历史补捞（含账单、续费与合作邮件）'
  const active = Boolean(fullBackfill && !backfillCompletedAt)
  const imported = account.backfillImported ?? 0
  const cap = account.backfillMaxImports || 300
  const days = draft.backfillWindowDays ?? (account.backfillWindowDays || 365)
  const limit = draft.backfillMaxImports ?? cap
  const attachments = draft.backfillAttachments ?? account.backfillAttachments ?? false
  const nextLimit = backfillCapReached ? Math.min(Math.max(cap, imported) + 300, 5000) : limit
  const allowance = Math.max(0, nextLimit - (active ? imported : 0))
  const range = days === -1 ? '不限年份（高消耗，可能扫描整个邮箱）' : days === 365 ? '近 1 年' : `近 ${days} 天`
  const action = backfillCapReached
    ? allowance ? `继续下一批 (+${allowance} 封)` : '已达最高上限 5000 封'
    : backfillCompletedAt ? '重新补捞' : active && backfillPageToken ? '继续补捞' : '开始补捞'
  const status = backfillCapReached
    ? `已达安全上限暂停（已入库 ${imported} / ${cap} 封）`
    : backfillCompletedAt ? `已完成 ${formatTimestamp(backfillCompletedAt, timezone)}`
      : !active ? '未开启' : backfillPageToken ? '待续传' : '待开始'

  const submit = () => {
    const options = {
      account: email,
      backfillWindowDays: days,
      backfillMaxImports: nextLimit,
      backfillAttachments: attachments,
    }
    setConfirm(null)
    setDraft({})
    if (confirm === 'enable') {
      void gm.updateGooglePref({ ...options, fullBackfill: true })
    } else if (active) {
      void gm.syncGoogleNow({
        account: email, backfill: true, resetBackfill: false,
        backfillMaxImports: backfillCapReached ? nextLimit : undefined,
      })
    } else {
      void gm.syncGoogleNow({ ...options, backfill: true, resetBackfill: Boolean(backfillCompletedAt) })
    }
  }

  return (
    <div className="in-pref-toggle" style={{ width: '100%' }}>
      <Switch
        label={gm.connectedAccounts.length > 1 ? `${label} ${email}` : label}
        disabled={gm.gBusy}
        checked={Boolean(fullBackfill)}
        onChange={(enabled) => {
          if (enabled) setConfirm('enable')
          else void gm.updateGooglePref({ account: email, fullBackfill: false })
        }}
      />
      <div className="grow stack-sm" style={{ minWidth: 0 }}>
        <div className="small"><strong>{label}</strong></div>
        <div className="tiny muted">
          只读扫描所有分类和归档，排除垃圾邮件和回收站。
          {active ? '如需修改设置，请先关闭补捞。重新开启会从头扫描。' : '确认开启或开始补捞后保存以下设置。'}
        </div>
        <Select
          label="补捞时间范围"
          value={String(days)}
          placeholder={range}
          options={backfillWindows}
          disabled={gm.gBusy || active}
          onChange={(v) => setDraft({ ...draft, backfillWindowDays: Number(v) })}
        />
        <Select
          label="补捞入库上限"
          value={String(limit)}
          placeholder={`最多入库 ${limit} 封`}
          options={backfillLimits}
          disabled={gm.gBusy || active}
          onChange={(v) => setDraft({ ...draft, backfillMaxImports: Number(v) })}
        />
        <div className="row">
          <Switch
            label="包含 30 天前老邮件附件"
            checked={attachments}
            disabled={gm.gBusy || active}
            onChange={(v) => setDraft({ ...draft, backfillAttachments: v })}
          />
          <div className="small">
            包含 30 天前老邮件附件
            <div className="tiny muted">默认跳过老附件以保护磁盘</div>
          </div>
        </div>
        <div className="tiny" role="status">
          <strong>{status}</strong>
          <div className="muted">
            已扫描 {account.backfillListed ?? 0} · 已入库 {imported} · 已过滤营销噪音 {account.backfillFilteredNoise ?? 0}
            {' · '}重复 {account.backfillDuplicates ?? 0} · 失败 {account.backfillFailed ?? 0}
          </div>
          {gm.gProgress?.accountEmail === email && <div>{gm.gProgress.message}</div>}
        </div>
        <div>
          <Button size="sm" variant="quiet" disabled={gm.gBusy || allowance === 0} onClick={() => setConfirm('sync')}>
            <RefreshCw size={12} /> {action}
          </Button>
        </div>
      </div>
      {confirm && (
        <ConfirmModal
          title="确认历史补捞？"
          confirm={confirm === 'enable' ? '确认开启' : '确认补捞'}
          cancel="取消"
          onClose={() => setConfirm(null)}
          onConfirm={submit}
        >
          <p>{email} · <strong>{range}</strong></p>
          <p>
            {!active && '将从头扫描。'}累计入库满 {nextLimit} 封有效邮件后自动熔断暂停。
            {gm.gAutoSync ? '后台会定时续传，暂停后仍同步新邮件。' : '自动同步已关闭，需手动续传。'}
          </p>
          <p>最多新增 {allowance} 封，预计模型提取消耗上限约 ${(allowance * 0.015).toFixed(2)}–${(allowance * 0.02).toFixed(2)}，实际费用随模型和邮件长度变化。</p>
          <p>
            超过 30 天的邮件不会自动创建待办。
            {attachments
              ? '开启自动解析邮件附件时，将下载老邮件附件，可能增加磁盘占用和解析费用。'
              : '跳过老邮件附件下载，仅保留文件名。'}
          </p>
        </ConfirmModal>
      )}
    </div>
  )
}

/** Single-purpose drawer for Gmail accounts, sync filters, preferences, and OAuth credentials. */
export function GmailSettingsSheet({
  gm,
  onOpenButler,
  onOpenCalendar,
  onClose,
}: {
  gm: GoogleConnectionState
  onOpenButler: () => void
  onOpenCalendar: () => void
  onClose: () => void
}) {
  const tz = useStore().state.settings.timezone ?? 'UTC'
  const toast = useToast()
  const [disconnectTarget, setDisconnectTarget] = useState<string | null>(null)
  const { reloadStatus } = gm
  const pending = gm.gAutoSync && !gm.gBusy && gm.connectedAccounts.some((a) => a.fullBackfill && !a.backfillCompletedAt && !a.backfillCapReached)
  useEffect(() => {
    if (!pending) return
    const id = window.setInterval(() => void reloadStatus(), 30_000)
    return () => window.clearInterval(id)
  }, [pending, reloadStatus])

  return (
    <>
      <SideSheet
        title="Gmail 同步设置"
        top={<span className="tiny muted">多账号管理、过滤规则、后台自动同步与 OAuth 凭据</span>}
        onClose={onClose}
      >
        <div className="stack">
          {/* Accounts */}
          {gm.google?.connected ? (
            <div className="stack-sm">
              {gm.connectedAccounts.map((acc) => (
                <div key={acc.email} className="in-connected-bar">
                  <div className="grow" style={{ minWidth: 0 }}>
                    <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                      <CheckCircle2 size={15} className="in-ok-icon" />
                      <strong>{acc.email || 'Google 账号已授权'}</strong>
                      {acc.primary && gm.connectedAccounts.length > 1 && <Tag tone="info">主账号</Tag>}
                      {gm.gAutoSync && acc.nextSyncAt && (
                        <span className="tiny muted in-inline-meta">
                          <Clock size={11} /> 下次 {formatTimestamp(acc.nextSyncAt, tz)}
                        </span>
                      )}
                    </div>
                    {acc.lastSyncAt && (
                      <div className="tiny muted" style={{ marginTop: 4 }}>
                        最近 {formatTimestamp(acc.lastSyncAt, tz)} · 扫描 {acc.lastSyncFetched || acc.lastSyncImported} · 新增 {acc.lastSyncImported}
                        {acc.lastSyncDuplicates > 0 ? ` · 跳过 ${acc.lastSyncDuplicates}` : ''}
                      </div>
                    )}
                    {acc.lastError && <p className="form-error" role="alert" style={{ marginTop: 4 }}>{acc.lastError}</p>}
                  </div>
                  <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                    <Button size="sm" variant="primary" disabled={gm.gBusy} onClick={() => void gm.syncGoogleNow({ account: acc.email })}>
                      <RefreshCw size={12} /> 同步
                    </Button>
                    <Button size="sm" variant="quiet" disabled={gm.gBusy} onClick={() => setDisconnectTarget(acc.email || '__ALL__')}>
                      <LogOut size={12} /> 断开
                    </Button>
                  </div>
                  {/* Close a stale confirmation if polling changes a continuation into a reset or cap increase. */}
                  <GmailBackfill
                    key={[acc.fullBackfill, acc.backfillCompletedAt, acc.backfillCapReached, acc.backfillMaxImports,
                      acc.backfillWindowDays, acc.backfillAttachments].join(':')}
                    gm={gm}
                    account={acc}
                    timezone={tz}
                  />
                </div>
              ))}
              <div>
                <Button size="sm" variant="quiet" disabled={gm.gBusy} onClick={() => void gm.startGoogleSignIn(true)}>
                  <UserPlus size={13} /> 添加另一个 Google 账号
                </Button>
              </div>
            </div>
          ) : (
            <div className="in-action-strip">
              <Button variant="primary" disabled={gm.gBusy || !gm.google?.configured} onClick={() => void gm.startGoogleSignIn(false)}>
                <ShieldCheck size={15} /> 使用 Google 登录并连接 Gmail
              </Button>
              {!gm.google?.configured && (
                <span className="tiny muted">先在下方「高级：OAuth 凭据」填好 Client ID 和 Secret。</span>
              )}
            </div>
          )}

          <div className="in-subpanel stack-sm">
            <p className="small">Gmail 只读同步与 Butler 发信审批使用独立的 OAuth 凭据，分别保存在两个文件中。同步授权不能用于发信。</p>
            <div>
              <Button size="sm" onClick={onOpenButler}>设置独立发信授权（gmail.send）<ArrowUpRight size={12} /></Button>
            </div>
          </div>

          {/* Query presets + search syntax + scale */}
          <div className="stack-sm">
            <div className="small"><strong>同步范围与过滤规则</strong></div>
            <div className="in-chip-row" role="group" aria-label="Gmail 快捷筛选模板">
              {GMAIL_QUERY_PRESETS.map((p) => (
                <button
                  key={p.label}
                  type="button"
                  className={`in-chip${gm.gQuery.trim() === p.query ? ' active' : ''}`}
                  onClick={() => gm.setGQuery(p.query)}
                >
                  {p.label}
                </button>
              ))}
            </div>
            <label className="field">
              <span className="tiny muted">Gmail 搜索过滤词</span>
              <input
                className="input"
                value={gm.gQuery}
                onChange={(e) => gm.setGQuery(e.target.value)}
                placeholder={GMAIL_QUERY_PRESETS[0].query}
              />
            </label>
            <div className="row" style={{ gap: 8, flexWrap: 'wrap', alignItems: 'flex-end' }}>
              <label className="field grow" style={{ minWidth: 180 }}>
                <span className="tiny muted">单次同步上限（分页拉取）</span>
                <Select
                  label="单次同步上限"
                  value={gm.gMaxResults}
                  onChange={(v) => void gm.updateGooglePref({ maxResults: Number(v) })}
                  options={MAX_RESULT_OPTIONS}
                />
              </label>
              <Button size="sm" disabled={gm.gBusy} onClick={() => void gm.saveGoogleConfig()}>
                保存过滤规则
              </Button>
            </div>
          </div>

          {/* 4 preference toggles */}
          <div className="stack-sm">
            <div className="in-pref-toggle">
              <Switch label="后台定时自动同步" checked={gm.gAutoSync} onChange={(v) => void gm.updateGooglePref({ autoSync: v })} />
              <div className="grow">
                <div className="small"><strong>后台定时自动同步</strong></div>
                <div className="tiny muted">自动增量拉取新邮件与日程</div>
                {gm.gAutoSync && (
                  <div style={{ marginTop: 6, maxWidth: 160 }}>
                    <Select
                      label="自动同步频率"
                      value={gm.gSyncInterval}
                      onChange={(v) => void gm.updateGooglePref({ syncIntervalMinutes: Number(v) })}
                      options={INTERVAL_OPTIONS}
                    />
                  </div>
                )}
              </div>
            </div>

            <div className="in-pref-toggle">
              <Switch label="自动解析邮件附件" checked={gm.gSyncAttachments} onChange={(v) => void gm.updateGooglePref({ syncAttachments: v })} />
              <div>
                <div className="small"><strong>自动解析邮件附件</strong></div>
                <div className="tiny muted">自动提取 PDF / 图片 / 音频 / .ics / 文本</div>
              </div>
            </div>

            <div className="in-pref-toggle">
              <Switch label="同步 Google 日历" checked={gm.gSyncCal} onChange={(v) => void gm.updateGooglePref({ syncCalendar: v })} />
              <div className="grow">
                <div className="small"><strong>同步 Google 日历</strong></div>
                <div className="tiny muted">拉取未来 60 天所选日历进入日程与冲突提示</div>
                {gm.google?.connected && gm.gSyncCal && (
                  <div style={{ marginTop: 6 }}>
                    <Button size="sm" variant="quiet" onClick={onOpenCalendar}>
                      <CalendarDays size={12} /> 去日历抽屉选择同步哪些日历 ›
                    </Button>
                  </div>
                )}
              </div>
            </div>

            <div className="in-pref-toggle">
              <Switch label="作业邮件自动建项目" checked={gm.gAutoStudio} onChange={(v) => void gm.updateGooglePref({ autoCreateStudio: v })} />
              <div>
                <div className="small"><strong>作业邮件自动建项目</strong></div>
                <div className="tiny muted">识别明确交付与截止日期，自动过滤账单与营销简报</div>
              </div>
            </div>
          </div>

          {/* Advanced: OAuth Client Credentials */}
          <Fold
            title="高级：Google OAuth 凭据与回调地址"
            summary={gm.google?.configured ? '已配置服务端凭据（0600 权限）' : '尚未配置 Client ID / Secret'}
            defaultOpen={!gm.google?.configured}
          >
            <div className="stack-sm" style={{ paddingTop: 8 }}>
              {gm.google?.redirectUri && (
                <div className="in-redirect-box">
                  <span className="tiny muted">回调地址（复制到 Google Cloud Console → 授权重定向 URI）：</span>
                  <div className="row" style={{ gap: 6, marginTop: 4 }}>
                    <code className="tiny grow" style={{ overflowWrap: 'anywhere' }}>{gm.google.redirectUri}</code>
                    <Button
                      size="sm"
                      variant="quiet"
                      onClick={() => {
                        void navigator.clipboard?.writeText(gm.google!.redirectUri)
                        toast.show('已复制回调地址')
                      }}
                    >
                      <Copy size={12} /> 复制
                    </Button>
                  </div>
                </div>
              )}
              <label className="field">
                <span className="tiny muted">Google Client ID</span>
                <input
                  className="input"
                  placeholder="xxx.apps.googleusercontent.com"
                  value={gm.gClientId}
                  onChange={(e) => gm.setGClientId(e.target.value)}
                />
              </label>
              <label className="field">
                <span className="tiny muted">Google Client Secret</span>
                <input
                  className="input"
                  type="password"
                  placeholder="GOCSPX-..."
                  value={gm.gClientSecret}
                  onChange={(e) => gm.setGClientSecret(e.target.value)}
                />
              </label>
              <div>
                <Button size="sm" variant="primary" disabled={gm.gBusy} onClick={() => void gm.saveGoogleConfig()}>
                  保存 Google 配置
                </Button>
              </div>
            </div>
          </Fold>
        </div>
      </SideSheet>

      {disconnectTarget && (
        <ConfirmModal
          title={disconnectTarget === '__ALL__' ? '断开 Google 账号？' : `断开 ${disconnectTarget}？`}
          confirm="确认断开"
          cancel="留着"
          onConfirm={async () => {
            const target = disconnectTarget
            setDisconnectTarget(null)
            await gm.disconnectAccount(target)
          }}
          onClose={() => setDisconnectTarget(null)}
        >
          <p className="small muted" style={{ margin: 0 }}>
            将吊销服务端保存的 Google 授权令牌并停止自动同步；已经同步下来的邮件原文和记忆会 100% 保留。
          </p>
        </ConfirmModal>
      )}
    </>
  )
}

/** Single-purpose drawer displaying the synced Gmail inbox with search, filters, and SourceSheet preview. */
export function GmailInboxSheet({ gm, onClose }: { gm: GoogleConnectionState; onClose: () => void }) {
  const tz = useStore().state.settings.timezone ?? 'UTC'
  const [openSource, setOpenSource] = useState<{ id: string; version?: number } | null>(null)

  return (
    <>
      <SideSheet
        title={`已同步的 Gmail 邮件（${gm.gmailPage.total}）`}
        top={
          <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
            {gm.gmailPage.extractedCount > 0 && <Tag tone="success">已提炼记忆 {gm.gmailPage.extractedCount}</Tag>}
            {gm.gmailPage.processingCount > 0 && <Tag tone="info">处理中 {gm.gmailPage.processingCount}</Tag>}
            {gm.gmailPage.failedCount > 0 && <Tag tone="danger">异常 {gm.gmailPage.failedCount}</Tag>}
            <Link to="/library?tab=sources" className="tiny" onClick={onClose}>
              在知识库来源中查看 <ArrowUpRight size={11} style={{ verticalAlign: '-1px' }} />
            </Link>
          </div>
        }
        onClose={onClose}
      >
        <div className="stack-sm">
          <div className="in-inbox-toolbar">
            <div className="in-search-wrap grow">
              <Search size={14} className="muted" />
              <input
                className="input"
                placeholder="搜索主题、发件人或正文…"
                value={gm.gmailSearch}
                onChange={(e) => gm.setGmailSearch(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') void gm.loadGmailMessages({ q: gm.gmailSearch })
                }}
              />
            </div>
            {gm.connectedAccounts.length > 1 && (
              <div style={{ minWidth: 160 }}>
                <Select
                  label="按账号筛选"
                  value={gm.gmailAccountFilter}
                  onChange={(v) => {
                    gm.setGmailAccountFilter(v)
                    void gm.loadGmailMessages({ account: v })
                  }}
                  options={[
                    { value: '', label: '全部账号' },
                    ...gm.connectedAccounts.map((a) => ({ value: a.email, label: a.email })),
                  ]}
                />
              </div>
            )}
            <Button size="sm" onClick={() => void gm.loadGmailMessages({ q: gm.gmailSearch })}>
              搜索
            </Button>
          </div>

          <div className="spread" style={{ gap: 8, flexWrap: 'wrap' }}>
            <div className="in-chip-row" role="group" aria-label="邮件处理状态筛选">
              {EMAIL_STATUS_FILTERS.map((f) => (
                <button
                  key={f.value || 'all'}
                  type="button"
                  className={`in-chip${gm.gmailStatusFilter === f.value ? ' active' : ''}`}
                  onClick={() => {
                    gm.setGmailStatusFilter(f.value)
                    void gm.loadGmailMessages({ status: f.value })
                  }}
                >
                  {f.label}
                </button>
              ))}
            </div>
            <Button size="sm" variant="quiet" disabled={gm.gmailLoading} onClick={() => void gm.loadGmailMessages()}>
              <RefreshCw size={12} /> 刷新
            </Button>
          </div>

          {gm.gmailLoading ? (
            <div className="row muted small" style={{ padding: '14px 0' }}>
              <Spinner /> 正在读取已同步邮件…
            </div>
          ) : gm.gmailPage.items.length === 0 ? (
            <p className="small muted">
              {gm.gmailSearch || gm.gmailStatusFilter
                ? '当前筛选条件下没有匹配的邮件。'
                : '还没有同步下来的 Gmail 邮件，点「立即同步」即可拉取。'}
            </p>
          ) : (
            <div className="in-email-list">
              {gm.gmailPage.items.map((em: ChannelSourceItem) => (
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
                    {em.account && gm.connectedAccounts.length > 1 ? ` · 账号：${em.account}` : ''}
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
                  </div>
                </button>
              ))}
              {gm.gmailPage.next && (
                <div style={{ textAlign: 'center', marginTop: 6 }}>
                  <Button
                    size="sm"
                    disabled={gm.gmailLoadingMore}
                    onClick={() => void gm.loadGmailMessages({ append: true, cursor: gm.gmailPage.next })}
                  >
                    {gm.gmailLoadingMore ? '加载中…' : '加载更多邮件'}
                  </Button>
                </div>
              )}
            </div>
          )}
        </div>
      </SideSheet>

      {openSource && (
        <SourceSheet id={openSource.id} version={openSource.version} onClose={() => setOpenSource(null)} />
      )}
    </>
  )
}
