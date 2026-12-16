import { useEffect, useState } from 'react'
import { RefreshCw, Search, ShieldCheck } from 'lucide-react'
import type { ChannelSourceItem, ChannelSourcePage, XAccount } from '../../domain/inputs'
import { formatTimestamp } from '../../domain/time'
import { api } from '../../store/api'
import { useStore } from '../../store/context'
import { Select } from '../controls'
import { ConfirmModal, SideSheet } from '../Overlay'
import { SourceSheet } from '../SourceSheet'
import { Button, Spinner, Switch, Tag } from '../ui'
import { formatXInterval, streamNames, xPath, type XConnection } from './useXConnection'

const xSyncIntervals = [
  { value: '60', label: '每 1 小时' },
  { value: '360', label: '每 6 小时' },
  { value: '720', label: '每 12 小时' },
  { value: '1440', label: '每 24 小时（推荐）' },
  { value: '4320', label: '每 3 天' },
  { value: '10080', label: '每 7 天' },
]

function idleCheckCostUsd(syncBookmarks: boolean, syncLikes: boolean): string {
  const cents = (syncBookmarks ? 0.5 : 0) + (syncLikes ? 2.5 : 0)
  return `$${(cents / 100).toFixed(3)}`
}

export function XCooldown({ account }: { account: XAccount }) {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!account.rateLimitedUntil) return
    const timer = window.setInterval(() => setNow(Date.now()), 15000)
    return () => window.clearInterval(timer)
  }, [account.rateLimitedUntil])
  return Object.entries(account.rateLimitedUntil ?? {}).map(([stream, until]) => {
    const minutes = Math.ceil((Date.parse(until) - now) / 60000)
    return minutes > 0 && <div className="tiny muted" key={stream}>@{account.username} 的{streamNames[stream] ?? stream}已限流，约 {minutes} 分钟后恢复</div>
  })
}

type Props = { x: XConnection; onClose: () => void }

export function XSettingsSheet({ x, onClose }: Props) {
  const tz = useStore().state.settings.timezone ?? 'UTC'
  const [clientId, setId] = useState('')
  const [clientSecret, setSecret] = useState('')
  const [accessToken, setToken] = useState('')
  const [username, setUsername] = useState('')
  const [target, setTarget] = useState<XAccount | 'all' | null>(null)
  const v = x.status
  return <>
    <SideSheet
      title="X (Twitter) 同步设置"
      top={<span className="tiny muted">只读接入 · {v?.autoSync ? `每 ${formatXInterval(v.syncIntervalMinutes)} 增量同步` : '手动或按需同步（省费）'}</span>}
      onClose={onClose}
    >
      <div className="stack">
        {x.summary && <div className="in-status-note tiny" role="status">{x.summary}</div>}
        {v?.accounts.map((a) => (
          <div key={a.userId} className="in-connected-bar">
            <div className="grow">
              <strong>@{a.username}</strong> <Tag tone="info">{a.mode === 'app' ? '应用令牌 · 仅公开推文' : a.mode === 'oauth' ? 'OAuth 2.0' : '用户令牌'}</Tag>
              <div className="tiny muted">
                累计新增 {a.imported} 条 · {a.lastSyncAt ? formatTimestamp(a.lastSyncAt, tz) : '尚未同步'}
                {v.autoSync && a.nextSyncAt ? ` · 下次自动同步 ${formatTimestamp(a.nextSyncAt, tz)}` : ''}
              </div>
              <XCooldown account={a} />
              {a.lastError && <div role="alert" className="form-error">{a.lastError}</div>}
            </div>
            <div className="row" style={{ flexWrap: 'wrap' }}>
              <Button size="sm" disabled={x.busy} onClick={() => void x.test(a.userId)}>测试连通</Button>
              <Button size="sm" disabled={x.busy} onClick={() => void x.sync(a.userId)}><RefreshCw size={12} />同步</Button>
              <Button size="sm" variant="quiet" disabled={x.busy} onClick={() => setTarget(a)}>断开</Button>
            </div>
          </div>
        ))}
        <div className="stack-sm">
          <strong className="small">OAuth 2.0 授权</strong>
          <div className="tiny muted">在 X 开发者控制台登记以下回调地址。公开客户端只需 Client ID。</div>
          <code className="tiny" style={{ overflowWrap: 'anywhere' }}>{v?.redirectUri}</code>
          <label className="field"><span>Client ID</span>
            <input className="input" value={clientId} placeholder={v?.clientConfigured ? '已配置，留空保留' : '输入 Client ID'} onChange={(e) => setId(e.target.value)} />
          </label>
          <label className="field"><span>Client Secret（可选）</span>
            <input className="input" type="password" autoComplete="new-password" value={clientSecret} onChange={(e) => setSecret(e.target.value)} />
          </label>
          <div className="row" style={{ flexWrap: 'wrap' }}>
            <Button size="sm" disabled={x.busy || (!clientId.trim() && !clientSecret.trim())} onClick={async () => {
              if (await x.save({ clientId, clientSecret })) { setId(''); setSecret('') }
            }}>保存 OAuth 配置</Button>
            <Button size="sm" variant="primary" disabled={x.busy || !v?.clientConfigured || !!clientId || !!clientSecret} onClick={() => void x.authorize()}>
              <ShieldCheck size={14} />{v?.connected ? '授权另一个账号' : '使用 X 授权'}
            </Button>
          </div>
        </div>
        <div className="stack-sm">
          <strong className="small">令牌直连</strong>
          <div className="tiny muted">用户令牌会自动识别账号。应用令牌需填写用户名，只能读取公开推文。读取收藏需 OAuth 2.0 用户授权。</div>
          <label className="field"><span>Access Token / Bearer Token</span>
            <input type="password" className="input" autoComplete="new-password" value={accessToken} placeholder={v?.envToken ? '留空使用服务端令牌' : '粘贴令牌'} onChange={(e) => setToken(e.target.value)} />
          </label>
          <label className="field"><span>用户名</span>
            <input className="input" value={username} placeholder="@username" onChange={(e) => setUsername(e.target.value)} />
          </label>
          <div><Button size="sm" disabled={x.busy || (!accessToken.trim() && !v?.envToken)} onClick={async () => {
            if (await x.save({ accessToken, username, useEnvToken: !accessToken.trim() })) { setToken(''); setUsername('') }
          }}>验证并连接令牌</Button></div>
        </div>
        {v && <div className="stack-sm">
          <strong className="small">所有账号的同步范围与省费策略</strong>
          <p className="tiny muted">
            收藏、点赞和转推作为参考资料保存，不会自动生成待办。X API 按读取条数计费（推文 $0.005/条，作者 $0.010/人）；已启用头部轻量探测、仅新内容拉详情与作者缓存，无新增时单次检查约 {idleCheckCostUsd(v.syncBookmarks, v.syncLikes)}。
          </p>
          <div className="in-pref-toggle">
            <Switch disabled={x.busy} checked={v.autoSync} label="后台定时自动同步" onChange={(on) => void x.save({ autoSync: on })} />
            <span className="small">后台定时自动同步（关闭时仅手动或对话按需同步，空闲 $0）</span>
          </div>
          {v.autoSync && <label className="field"><span>自动同步周期</span>
            <Select label="自动同步周期" value={String(v.syncIntervalMinutes)} onChange={(value) => void x.save({ syncIntervalMinutes: Number(value) })}
              options={xSyncIntervals} />
          </label>}
          {(['syncPosts', 'syncBookmarks', 'syncLikes'] as const).map((key) => {
            const label = { syncPosts: '推文与回复', syncBookmarks: '收藏', syncLikes: '点赞' }[key]
            return <div key={key} className="in-pref-toggle">
              <Switch disabled={x.busy} checked={v[key]} label={label} onChange={(on) => void x.save({ [key]: on })} />
              <span className="small">{label}</span>
            </div>
          })}
          <label className="field"><span>每个账号每类内容的单次同步上限</span>
            <Select label="同步上限" value={String(v.maxResults)} onChange={(value) => void x.save({ maxResults: Number(value) })}
              options={[10, 25, 50, 100, 200, 500, 1000].map((n) => ({ value: String(n), label: n + ' 条' }))} />
          </label>
          {v.configured && <Button size="sm" variant="quiet" disabled={x.busy} onClick={() => setTarget('all')}>断开全部并清除本地凭据</Button>}
        </div>}
      </div>
    </SideSheet>
    {target && <ConfirmModal title={target === 'all' ? '断开全部 X 账号？' : `断开 @${target.username}？`} confirm="确认断开" cancel="取消"
      onClose={() => setTarget(null)} onConfirm={async () => {
        if (await x.disconnect(target === 'all' ? '' : target.userId)) setTarget(null)
      }}>
      停止同步并移除本地授权。已入库的内容和服务端环境变量会保留。
    </ConfirmModal>}
  </>
}

export function XFeedSheet({ x, onClose }: Props) {
  const tz = useStore().state.settings.timezone ?? 'UTC'
  const [source, setSource] = useState<ChannelSourceItem | null>(null)
  const [search, setSearch] = useState('')
  const [filter, setFilter] = useState({ q: '', account: '', cursor: '' })
  const [page, setPage] = useState<ChannelSourcePage>()
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  useEffect(() => {
    const controller = new AbortController()
    const query = new URLSearchParams({ ...filter, limit: '20' })
    void api<ChannelSourcePage>(xPath + '/items?' + query, undefined, 'GET', { signal: controller.signal })
      .then((data) => {
        if (!controller.signal.aborted) setPage((prev) => filter.cursor ? { ...data, items: [...(prev?.items ?? []), ...(data.items ?? [])] } : data)
      })
      .catch(() => { if (!controller.signal.aborted) setError('读取 X 内容失败，请重试') })
      .finally(() => { if (!controller.signal.aborted) setLoading(false) })
    return () => controller.abort()
  }, [filter])

  const items = page?.items ?? []

  function load(account = filter.account, cursor = '') {
    setLoading(true)
    setError('')
    if (!cursor) setPage(undefined)
    setFilter({ account, cursor, q: cursor ? filter.q : search.trim() })
  }
  return <>
    <SideSheet title="已同步的 X 内容" onClose={onClose}>
      <div className="stack-sm">
        <div className="in-inbox-toolbar">
          <div className="in-search-wrap grow">
            <Search size={14} />
            <input className="input" placeholder="搜索推文、原作者或正文…" value={search} onChange={(e) => setSearch(e.target.value)}
              onKeyDown={(e) => { if (e.key === 'Enter') load() }} />
          </div>
          {x.status && x.status.accounts.length > 1 && <Select label="按账号筛选" value={filter.account} onChange={(v) => load(v)}
            options={[{ value: '', label: '全部账号' }, ...x.status.accounts.map((a) => ({ value: a.username, label: '@' + a.username }))]} />}
          <Button size="sm" onClick={() => load()}>搜索</Button>
        </div>
        {error && <p className="form-error" role="alert">{error}</p>}
        {page && <div className="tiny muted">账号范围内共 {page.total} 条 · 已提炼 {page.extractedCount} 条</div>}
        {items.map((item) => <button key={item.id} type="button" className="in-email-row" onClick={() => setSource(item)}>
          <div className="in-email-head">
            <strong className="in-email-subject">{item.title}</strong>
            <span className="tiny muted">{formatTimestamp(item.expressedAt, tz)}</span>
          </div>
          <p className="tiny muted in-email-excerpt">{item.excerpt}</p>
          <div className="in-email-meta">
            <Tag tone="neutral">{(item.externalId ?? '').startsWith('x:post:') ? '本人推文' : '参考资料'}</Tag>
            {item.account && <span className="tiny muted">@{item.account}</span>}
          </div>
        </button>)}
        {!loading && page && items.length === 0 && <p className="small muted">暂无匹配的 X 内容。</p>}
        {loading ? <Spinner /> : page?.next && <Button size="sm" onClick={() => load(filter.account, page.next)}>加载更多</Button>}
      </div>
    </SideSheet>
    {source && <SourceSheet id={source.id} version={source.version} onClose={() => setSource(null)} />}
  </>
}
