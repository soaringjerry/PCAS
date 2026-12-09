import { useCallback, useEffect, useState } from 'react'
import { CalendarDays, FileText, Paperclip, RefreshCw, Search, Sparkles } from 'lucide-react'
import type { CalendarEventView, ChannelSourceItem, ConnectionItem, ConnectorItemsResponse } from '../../domain/inputs'
import { formatTimestamp } from '../../domain/time'
import { api } from '../../store/api'
import { useStore } from '../../store/context'
import { SideSheet } from '../Overlay'
import { SourceSheet } from '../SourceSheet'
import { Button, Spinner, Tag } from '../ui'

const STATUS_FILTERS: { value: string; label: string }[] = [
  { value: '', label: '全部' },
  { value: 'extracted', label: '已提炼记忆' },
  { value: 'done', label: '已完成' },
  { value: 'processing', label: '处理中' },
  { value: 'failed', label: '异常' },
]

export function ChannelItemsSheet({
  connection,
  onClose,
}: {
  connection: ConnectionItem
  onClose: () => void
}) {
  const { state } = useStore()
  const tz = state.settings.timezone ?? 'UTC'

  const [kind, setKind] = useState<'sources' | 'calendar'>(connection.kind === 'calendar_ics' ? 'calendar' : 'sources')
  const [items, setItems] = useState<ChannelSourceItem[]>([])
  const [events, setEvents] = useState<CalendarEventView[]>([])
  const [counts, setCounts] = useState({ total: 0, extracted: 0, processing: 0, failed: 0 })
  const [nextCursor, setNextCursor] = useState('')
  const [query, setQuery] = useState('')
  const [statusFilter, setStatusFilter] = useState('')
  const [loading, setLoading] = useState(true)
  const [loadingMore, setLoadingMore] = useState(false)
  const [error, setError] = useState('')
  const [openSource, setOpenSource] = useState<{ id: string; version?: number } | null>(null)

  const load = useCallback(
    async (opts?: { append?: boolean; cursor?: string; q?: string; status?: string }) => {
      const append = Boolean(opts?.append)
      if (append) setLoadingMore(true)
      else setLoading(true)
      setError('')
      try {
        const sp = new URLSearchParams()
        sp.set('limit', '30')
        const qVal = opts?.q !== undefined ? opts.q : query
        const sVal = opts?.status !== undefined ? opts.status : statusFilter
        if (qVal.trim()) sp.set('q', qVal.trim())
        if (sVal) sp.set('status', sVal)
        if (opts?.cursor) sp.set('cursor', opts.cursor)
        const res = await api<ConnectorItemsResponse>(`/v1/connectors/${encodeURIComponent(connection.id)}/items?${sp.toString()}`)
        setKind(res.kind)
        if (res.kind === 'calendar') {
          setEvents(res.events ?? [])
          setCounts({ total: res.total, extracted: 0, processing: 0, failed: 0 })
          setNextCursor('')
        } else {
          const list = res.items ?? []
          setItems((prev) => (append ? [...prev, ...list] : list))
          setCounts({
            total: res.total ?? 0,
            extracted: res.extractedCount ?? 0,
            processing: res.processingCount ?? 0,
            failed: res.failedCount ?? 0,
          })
          setNextCursor(res.next ?? '')
        }
      } catch (e) {
        setError(e instanceof Error ? e.message : '读取已同步记录失败')
      } finally {
        setLoading(false)
        setLoadingMore(false)
      }
    },
    [connection.id, query, statusFilter],
  )

  useEffect(() => {
    let alive = true
    const sp = new URLSearchParams()
    sp.set('limit', '30')
    api<ConnectorItemsResponse>(`/v1/connectors/${encodeURIComponent(connection.id)}/items?${sp.toString()}`)
      .then((res) => {
        if (!alive) return
        setKind(res.kind)
        if (res.kind === 'calendar') {
          setEvents(res.events ?? [])
          setCounts({ total: res.total, extracted: 0, processing: 0, failed: 0 })
          setNextCursor('')
        } else {
          setItems(res.items ?? [])
          setCounts({
            total: res.total ?? 0,
            extracted: res.extractedCount ?? 0,
            processing: res.processingCount ?? 0,
            failed: res.failedCount ?? 0,
          })
          setNextCursor(res.next ?? '')
        }
        setLoading(false)
      })
      .catch((e: unknown) => {
        if (!alive) return
        setError(e instanceof Error ? e.message : '读取已同步记录失败')
        setLoading(false)
      })
    return () => {
      alive = false
    }
  }, [connection.id])

  const filteredEvents =
    kind === 'calendar' && query.trim()
      ? events.filter((ev) => {
          const needle = query.trim().toLowerCase()
          return (
            ev.title.toLowerCase().includes(needle) ||
            (ev.location ?? '').toLowerCase().includes(needle) ||
            (ev.description ?? '').toLowerCase().includes(needle)
          )
        })
      : events

  return (
    <SideSheet
      title={`${connection.name} · 已同步内容`}
      onClose={onClose}
      top={
        <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
          <Tag tone="info">共 {counts.total} 条</Tag>
          {kind === 'sources' && counts.extracted > 0 && <Tag tone="success">已提炼记忆 {counts.extracted}</Tag>}
          {kind === 'sources' && counts.processing > 0 && <Tag tone="info">处理中 {counts.processing}</Tag>}
          {kind === 'sources' && counts.failed > 0 && <Tag tone="danger">异常 {counts.failed}</Tag>}
        </div>
      }
    >
      <div className="stack">
        <div className="in-inbox-toolbar">
          <div className="in-search-wrap grow">
            <Search size={14} className="muted" />
            <input
              className="input"
              placeholder={kind === 'calendar' ? '搜索日程标题或地点…' : '搜索标题、发件人或正文…'}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && kind === 'sources') void load({ q: query })
              }}
            />
          </div>
          <Button size="sm" variant="quiet" onClick={() => void load({ q: query })}>
            <RefreshCw size={13} /> 刷新
          </Button>
        </div>

        {kind === 'sources' && (
          <div className="in-chip-row" role="group" aria-label="状态筛选">
            {STATUS_FILTERS.map((f) => (
              <button
                key={f.value || 'all'}
                type="button"
                className={`in-chip${statusFilter === f.value ? ' active' : ''}`}
                onClick={() => {
                  setStatusFilter(f.value)
                  void load({ status: f.value })
                }}
              >
                {f.label}
              </button>
            ))}
          </div>
        )}

        {error && <p className="form-error" role="alert">{error}</p>}
        {loading && (
          <div className="mem-state" role="status">
            <Spinner /> 正在加载已同步内容…
          </div>
        )}

        {!loading && kind === 'calendar' && (
          filteredEvents.length === 0 ? (
            <p className="small muted">该日历订阅通道暂时没有同步到的日程。</p>
          ) : (
            <div className="in-event-list">
              {filteredEvents.map((ev) => (
                <div key={ev.id} className="in-event-row">
                  <div className="grow">
                    <div className="row" style={{ gap: 6 }}>
                      <CalendarDays size={14} className="muted" />
                      <strong className="small">{ev.title}</strong>
                    </div>
                    <div className="tiny muted" style={{ marginTop: 3 }}>
                      {ev.allDay
                        ? `${ev.startsAt.slice(0, 10)} 全天`
                        : `${formatTimestamp(ev.startsAt, tz)} – ${formatTimestamp(ev.endsAt, tz)}`}
                      {ev.location ? ` · ${ev.location}` : ''}
                    </div>
                  </div>
                  <Tag tone="info">{ev.status === 'tentative' ? '待定' : '已确认'}</Tag>
                </div>
              ))}
            </div>
          )
        )}

        {!loading && kind === 'sources' && (
          items.length === 0 ? (
            <p className="small muted">当前筛选条件下暂无已同步记录。</p>
          ) : (
            <div className="in-email-list">
              {items.map((item) => (
                <button
                  key={item.id}
                  type="button"
                  className="in-email-row"
                  onClick={() => setOpenSource({ id: item.id, version: item.version })}
                >
                  <div className="in-email-head">
                    <strong className="in-email-subject">{item.title || '(无标题记录)'}</strong>
                    <span className="tiny muted">{formatTimestamp(item.expressedAt, tz)}</span>
                  </div>
                  {item.from && <div className="tiny muted in-email-from">发件人：{item.from}</div>}
                  {item.excerpt && <p className="tiny muted in-email-excerpt">{item.excerpt}</p>}
                  <div className="in-email-meta">
                    {item.memoryCount > 0 ? (
                      <Tag tone="success"><Sparkles size={11} /> 提炼 {item.memoryCount} 条记忆</Tag>
                    ) : item.jobState === 'processing' ? (
                      <Tag tone="info">后台提炼中</Tag>
                    ) : item.jobState === 'failed' ? (
                      <Tag tone="danger">异常：{item.jobError || '未完成'}</Tag>
                    ) : (
                      <Tag tone="neutral"><FileText size={11} /> 原文已入库</Tag>
                    )}
                    {item.attachments && item.attachments.length > 0 && (
                      <Tag tone="neutral"><Paperclip size={11} /> {item.attachments.length} 个附件</Tag>
                    )}
                  </div>
                </button>
              ))}
              {nextCursor && (
                <div style={{ textAlign: 'center', marginTop: 6 }}>
                  <Button size="sm" disabled={loadingMore} onClick={() => void load({ append: true, cursor: nextCursor })}>
                    {loadingMore ? '加载中…' : '加载更多'}
                  </Button>
                </div>
              )}
            </div>
          )
        )}
      </div>

      {openSource && (
        <SourceSheet
          id={openSource.id}
          version={openSource.version}
          onClose={() => setOpenSource(null)}
        />
      )}
    </SideSheet>
  )
}
