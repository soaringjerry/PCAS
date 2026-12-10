import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router'
import { Briefcase, ClipboardList, FileSearch, GitCommitHorizontal, RefreshCw, RotateCcw } from 'lucide-react'
import { latestUndoable } from '../../domain/hall'
import { formatDurationMs, formatProviderModel, formatTokens } from '../../domain/observe'
import { formatHitPct, formatUSD, type DeliveryOrder, type OrdersResponse } from '../../domain/team'
import { formatTimestamp } from '../../domain/time'
import { api } from '../../store/api'
import { useStore } from '../../store/context'
import { useShell } from '../../store/shell'
import { useToast } from '../../store/toast'
import { RoleBadge } from '../RoleBadge'
import { SourceSheet } from '../SourceSheet'
import { Button, Spinner } from '../ui'
import { CallPayloadSheet } from './CallPayloadSheet'
import { InlineCallInspector } from './CallRefList'

const STATUS_FILTERS = [
  { key: '', label: '全部交办' },
  { key: 'working', label: '进行中' },
  { key: 'delivered', label: '已完成' },
  { key: 'failed', label: '异常待处理' },
  { key: 'undone', label: '已撤销' },
]

/** Observation Panel Delegation Log: renders every user turn & deputy run
 *  with named-role hops, itemized Prompt Cache savings, and 1-click Payload inspection. */
export function ObserveOrdersTab() {
  const { state, undo } = useStore()
  const { roster, openPlaybook } = useShell()
  const toast = useToast()
  const tz = state.settings.timezone ?? 'UTC'

  const [statusFilter, setStatusFilter] = useState('')
  const [roleFilter, setRoleFilter] = useState('')
  const [refreshTick, setRefreshTick] = useState(0)
  const [loading, setLoading] = useState(true)
  const [data, setData] = useState<OrdersResponse | null>(null)
  const [error, setError] = useState('')
  const [payloadCallId, setPayloadCallId] = useState('')
  const [sourceRef, setSourceRef] = useState<{ id: string; version: number } | null>(null)
  const [expandedHops, setExpandedHops] = useState<Record<string, boolean>>({})

  useEffect(() => {
    let alive = true
    const qs = new URLSearchParams({ limit: '40' })
    if (statusFilter) qs.set('status', statusFilter)
    if (roleFilter) qs.set('role', roleFilter)
    api<OrdersResponse>(`/v1/workspace/orders?${qs.toString()}`)
      .then((res) => {
        if (!alive) return
        setData(res)
        setError('')
        setLoading(false)
      })
      .catch((e) => {
        if (!alive) return
        setError(e instanceof Error ? e.message : '加载交办记录失败')
        setLoading(false)
      })
    return () => {
      alive = false
    }
  }, [statusFilter, roleFilter, refreshTick, state.revision])

  const load = useCallback(() => {
    setLoading(true)
    setRefreshTick((n) => n + 1)
  }, [])

  const undoOrder = async (ord: DeliveryOrder) => {
    const undoable = latestUndoable(ord)
    if (!undoable) return
    if (await undo(undoable.id)) {
      toast.show(`已撤销「${ord.title || ord.orderCode}」的这一步`)
      void load()
    }
  }

  return (
    <div className="obs-orders">
      {data && (
        <div className="obs-orders-kpis">
          <div className="playbook-stat">
            <div className="playbook-stat-k">交办总数 / 进行中</div>
            <div className="playbook-stat-v">
              {data.summary.totalOrders} 笔
              {data.summary.activeOrders > 0 && (
                <span style={{ color: 'var(--blue)', fontSize: 12, marginLeft: 6 }}>
                  {data.summary.activeOrders} 进行中
                </span>
              )}
            </div>
          </div>
          <div className="playbook-stat">
            <div className="playbook-stat-k">综合 Prompt 缓存命中</div>
            <div className="playbook-stat-v">{formatHitPct(data.summary.overallCacheHitRatePct)}</div>
          </div>
          <div className="playbook-stat">
            <div className="playbook-stat-k">缓存已省成本</div>
            <div className="playbook-stat-v saved">{formatUSD(data.summary.totalCacheSavings)}</div>
          </div>
          <div className="playbook-stat">
            <div className="playbook-stat-k">实付总计</div>
            <div className="playbook-stat-v">{formatUSD(data.summary.totalNetCost)}</div>
          </div>
        </div>
      )}

      <div className="obs-orders-filters">
        {STATUS_FILTERS.map((f) => (
          <button
            key={f.key || 'all'}
            type="button"
            className={`playbook-pill${statusFilter === f.key ? ' active' : ''}`}
            onClick={() => setStatusFilter(f.key)}
          >
            {f.label}
          </button>
        ))}

        {roster && (
          <select
            aria-label="按团队角色筛选"
            value={roleFilter}
            onChange={(e) => setRoleFilter(e.target.value)}
            style={{
              padding: '5px 10px',
              borderRadius: '999px',
              border: '1px solid var(--sep-strong)',
              background: 'var(--elevated)',
              color: 'var(--label)',
              fontSize: 12.5,
            }}
          >
            <option value="">全部团队成员</option>
            {roster.core.map((r) => (
              <option key={r.key} value={r.key}>{r.name} · {r.title}</option>
            ))}
            {roster.shopkeepers.map((r) => (
              <option key={r.key} value={r.key}>{r.name}</option>
            ))}
          </select>
        )}

        <Button variant="quiet" icon={<RefreshCw size={13} />} onClick={() => void load()}>
          刷新
        </Button>
        <Button variant="quiet" onClick={() => openPlaybook('secretary')}>
          查看团队说明书
        </Button>
      </div>

      {error && <p role="alert">{error}</p>}

      {loading && !data ? (
        <div className="row" style={{ padding: 32, justifyContent: 'center' }}>
          <Spinner />
          <span>正在加载交办记录…</span>
        </div>
      ) : !data || data.orders.length === 0 ? (
        <div className="waybill-card" style={{ textAlign: 'center', padding: 28 }}>
          <ClipboardList size={24} style={{ color: 'var(--label-3)', marginBottom: 8 }} />
          <div style={{ fontWeight: 600 }}>暂无匹配的交办记录</div>
          <p className="small muted">在首页向「{roster?.frontDoor.name ?? '阿序'}」交代一句话，每笔交办与执行经过都会记录在这里。</p>
        </div>
      ) : (
        <div className="waybill-list">
          {data.orders.map((ord) => {
            const undoable = latestUndoable(ord)
            const targetItem = ord.shopId || ord.itemIds[0]
            return (
              <article key={ord.id} className="waybill-card">
                <div className="waybill-header">
                  <div>
                    <div className="row" style={{ gap: 8, marginBottom: 4 }}>
                      <span className="order-code">{ord.orderCode}</span>
                      <span className={`order-status-pill ${ord.status}`}>{ord.statusLabel}</span>
                      {ord.shopName && (
                        <Link to={`/t/${ord.shopId}`} className="order-foot-btn">
                          <Briefcase size={12} style={{ verticalAlign: '-2px', marginRight: 2 }} />
                          {ord.shopName}
                          {ord.areaName ? ` · ${ord.areaName}` : ''}
                        </Link>
                      )}
                      <span className="small muted">{formatTimestamp(ord.createdAt, tz)}</span>
                    </div>
                    <div className="order-card-title">{ord.title}</div>
                    {ord.summary && <div className="order-card-summary" style={{ marginTop: 3 }}>{ord.summary}</div>}
                  </div>
                  <div className="row" style={{ gap: 8 }}>
                    {targetItem && (
                      <Link to={`/t/${targetItem}`} className="sit-action-btn" style={{ textDecoration: 'none' }}>
                        打开事项详情
                      </Link>
                    )}
                    {undoable && (
                      <button type="button" className="sit-action-btn" onClick={() => void undoOrder(ord)}>
                        <RotateCcw size={12} /> 撤销这一步
                      </button>
                    )}
                  </div>
                </div>

                <div className="order-stepper" style={{ maxWidth: 520 }}>
                  {ord.stepper.map((st) => (
                    <div key={st.key} className={`order-step ${st.state}`}>
                      <div className="order-step-bar" />
                      <span className="order-step-label">{st.label}</span>
                    </div>
                  ))}
                </div>

                <div className="waybill-body">
                  <ol className="waybill-timeline" aria-label="经过">
                    {ord.hops.map((hop, idx) => {
                      const hitPct =
                        hop.inputTokens && hop.inputTokens > 0 && hop.cachedInputTokens
                          ? (hop.cachedInputTokens * 100) / hop.inputTokens
                          : 0
                      const failed = hop.outcome === 'failed' || hop.outcome === 'unknown'
                      return (
                        <li key={idx} className={`waybill-hop${failed ? ' failed' : ''}`}>
                          <div className="waybill-hop-row">
                            <RoleBadge role={hop.role} compact />
                            <strong>{hop.label}</strong>
                            {hop.detail && <span className="muted">{hop.detail}</span>}
                            {hop.errorCode && <span style={{ color: 'var(--red)', fontWeight: 600 }}>{hop.errorCode}</span>}
                          </div>
                          <div className="waybill-hop-meta">
                            <span>{formatTimestamp(hop.at, tz)}</span>
                            {(hop.provider || hop.model) && <code>{formatProviderModel(hop.provider, hop.model)}</code>}
                            {hop.toolCalls && hop.toolCalls > 0 ? (
                              <span
                                className="order-cache-tag"
                                style={{
                                  background: 'color-mix(in srgb, var(--chart-2) 14%, transparent)',
                                  color: 'var(--chart-2)',
                                  fontWeight: 600,
                                }}
                              >
                                多轮 {hop.toolRounds || 1} 轮 · {hop.toolCalls} 步
                              </span>
                            ) : null}
                            {hop.routingTier && (
                              <span
                                className="order-cache-tag"
                                title={hop.routingReason || undefined}
                                style={{
                                  background: hop.routingSticky
                                    ? 'color-mix(in srgb, var(--blue) 12%, transparent)'
                                    : 'var(--fill)',
                                  color: hop.routingSticky ? 'var(--blue)' : 'var(--label-2)',
                                }}
                              >
                                {hop.routingTier}
                                {hop.routingSticky ? ' · 缓存粘性' : ''}
                              </span>
                            )}
                            {hop.durationMs != null && <span>{formatDurationMs(hop.durationMs)}</span>}
                            {hop.inputTokens ? (
                              <span>
                                输入 {formatTokens(hop.inputTokens)}
                                {hitPct > 0 ? `（缓存命中 ${formatHitPct(hitPct)}）` : ''}
                              </span>
                            ) : null}
                            {hop.cost ? <span>实付 {formatUSD(hop.cost)}</span> : null}
                            {hop.cacheSavings ? (
                              <span style={{ color: 'var(--green)', fontWeight: 600 }}>
                                省 {formatUSD(hop.cacheSavings)}
                              </span>
                            ) : null}
                            {hop.usageId && (
                              <button
                                type="button"
                                className="order-foot-btn"
                                aria-expanded={Boolean(expandedHops[`${ord.id}:${idx}`])}
                                onClick={() =>
                                  setExpandedHops((cur) => ({
                                    ...cur,
                                    [`${ord.id}:${idx}`]: !cur[`${ord.id}:${idx}`],
                                  }))
                                }
                              >
                                <GitCommitHorizontal size={12} style={{ verticalAlign: '-2px', marginRight: 2 }} />
                                {expandedHops[`${ord.id}:${idx}`] ? '收起依据与流程图' : '依据与流程图'}
                              </button>
                            )}
                            {hop.callId && hop.hasPayload && (
                              <button
                                type="button"
                                className="order-foot-btn"
                                onClick={() => setPayloadCallId(hop.callId!)}
                              >
                                <FileSearch size={12} style={{ verticalAlign: '-2px', marginRight: 2 }} />
                                看调用内容
                              </button>
                            )}
                          </div>
                          {hop.routingReason && (
                            <div className="small muted" style={{ marginTop: 2 }}>
                              路由决策：{hop.routingReason}
                            </div>
                          )}
                          {hop.usageId && expandedHops[`${ord.id}:${idx}`] && (
                            <InlineCallInspector
                              usageId={hop.usageId}
                              callId={hop.callId}
                              toolCalls={hop.toolCalls}
                              toolRounds={hop.toolRounds}
                              onOpenSource={(id, version) => setSourceRef({ id, version })}
                              onInspectPayload={(cid) => setPayloadCallId(cid)}
                            />
                          )}
                        </li>
                      )
                    })}
                  </ol>

                  <aside className="cost-receipt-box" aria-label="费用与缓存明细">
                    <div className="cost-receipt-title">费用与缓存明细</div>
                    <div className="cost-receipt-line">
                      <span>调用次数</span>
                      <span>{ord.receipt.calls} 次</span>
                    </div>
                    <div className="cost-receipt-line">
                      <span>总输入 / 缓存命中</span>
                      <span>
                        {formatTokens(ord.receipt.totalInputTokens)} / {formatHitPct(ord.receipt.cacheHitRatePct)}
                      </span>
                    </div>
                    <div className="cost-receipt-line">
                      <span>总输出 Token</span>
                      <span>{formatTokens(ord.receipt.outputTokens)}</span>
                    </div>
                    <div className="cost-receipt-line">
                      <span>未缓存原价</span>
                      <span>{formatUSD(ord.receipt.grossCost)}</span>
                    </div>
                    <div className="cost-receipt-line discount">
                      <span>Prompt 缓存减免</span>
                      <span>-{formatUSD(ord.receipt.cacheSavings)}</span>
                    </div>
                    <div className="cost-receipt-line total">
                      <span>本次实付</span>
                      <span>{formatUSD(ord.receipt.netCost)}</span>
                    </div>
                  </aside>
                </div>
              </article>
            )
          })}
        </div>
      )}

      {payloadCallId && <CallPayloadSheet callId={payloadCallId} onClose={() => setPayloadCallId('')} />}
      {sourceRef && <SourceSheet id={sourceRef.id} version={sourceRef.version} onClose={() => setSourceRef(null)} />}
    </div>
  )
}
