import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import { ArrowUpRight, Package, RotateCcw, Store } from 'lucide-react'
import { formatHitPct, formatYuan, type DeliveryOrder, type OrdersResponse } from '../domain/team'
import { formatAgo } from '../domain/time'
import { api } from '../store/api'
import { useStore } from '../store/context'
import { useToast } from '../store/toast'
import { RoleBadge } from './RoleBadge'

/** Delivery / food-order style live tracker strip displayed right below the
 *  single front-door Secretary on Home. Shows progress, assigned named roles,
 *  prompt-cache savings, and 1-click walk-in or undo. */
export function OrderTrackerStrip() {
  const { state, undo } = useStore()
  const toast = useToast()
  const tz = state.settings.timezone ?? 'UTC'
  const [data, setData] = useState<OrdersResponse | null>(null)
  const [refreshTick, setRefreshTick] = useState(0)

  // Reload whenever workspace revision, runs, or undo actions change.
  useEffect(() => {
    let alive = true
    api<OrdersResponse>('/v1/workspace/orders?limit=4')
      .then((res) => {
        if (alive && Array.isArray(res?.orders) && res?.summary) setData(res)
      })
      .catch(() => {})
    return () => {
      alive = false
    }
  }, [refreshTick, state.revision, state.runs.length, state.tasks.length])

  const orders = data?.orders ?? []
  if (orders.length === 0) return null

  const undoOrder = async (ord: DeliveryOrder) => {
    const undoable = [...ord.actions].reverse().find((a) => a.undoable)
    if (!undoable) return
    const ok = await undo(undoable.id)
    if (ok) {
      toast.show(`订单 ${ord.orderCode} 已退单撤销`)
      setRefreshTick((n) => n + 1)
    }
  }

  return (
    <section className="order-strip" aria-label="实时订单追踪">
      <div className="order-strip-head">
        <div className="order-strip-title">
          <Package size={15} />
          <span>最近委托订单</span>
          {data && data.summary.activeOrders > 0 && (
            <span className="order-status-pill working">{data.summary.activeOrders} 单进行中</span>
          )}
          {data && data.summary.totalCacheSavings > 0 && (
            <span className="order-cache-pill">
              缓存省 {formatYuan(data.summary.totalCacheSavings)} · 命中 {formatHitPct(data.summary.overallCacheHitRatePct)}
            </span>
          )}
        </div>
        <Link to="/observe?tab=orders" className="order-strip-link">
          <span>物流中心与花费小票</span>
          <ArrowUpRight size={13} />
        </Link>
      </div>

      <div className="order-cards-grid">
        {orders.slice(0, 3).map((ord) => {
          const undoable = ord.actions.find((a) => a.undoable)
          const targetItemId = ord.shopId || ord.itemIds[0]
          return (
            <article key={ord.id} className={`order-card ${ord.status}`}>
              <div className="order-card-top">
                <span className="order-code">
                  {ord.orderCode} · {formatAgo(ord.createdAt, tz)}
                </span>
                <span className={`order-status-pill ${ord.status}`}>{ord.statusLabel}</span>
              </div>

              <div>
                <div className="order-card-title">{ord.title}</div>
                {ord.summary && <div className="order-card-summary">{ord.summary}</div>}
              </div>

              <div className="order-stepper" aria-label="订单流转进度">
                {ord.stepper.map((st) => (
                  <div key={st.key} className={`order-step ${st.state}`}>
                    <div className="order-step-bar" />
                    <span className="order-step-label">{st.label}</span>
                  </div>
                ))}
              </div>

              <div className="order-card-foot">
                <div className="order-roles-row">
                  {ord.roles.slice(0, 3).map((r) => (
                    <RoleBadge key={r.key} role={r} compact />
                  ))}
                  {ord.receipt.cacheHitRatePct > 0 && (
                    <span className="order-cache-pill">
                      缓存 {formatHitPct(ord.receipt.cacheHitRatePct)}
                    </span>
                  )}
                </div>

                <div className="order-foot-actions">
                  {targetItemId && (
                    <Link to={`/t/${targetItemId}`} className="order-foot-btn">
                      <Store size={12} style={{ verticalAlign: '-2px', marginRight: 2 }} />
                      {ord.shopName ? `进「${ord.shopName}」` : '看案卷'}
                    </Link>
                  )}
                  <Link to="/observe?tab=orders" className="order-foot-btn">
                    查物流
                  </Link>
                  {undoable && (
                    <button type="button" className="order-foot-btn danger" onClick={() => void undoOrder(ord)}>
                      <RotateCcw size={11} style={{ verticalAlign: '-1px', marginRight: 2 }} />
                      退单
                    </button>
                  )}
                </div>
              </div>
            </article>
          )
        })}
      </div>
    </section>
  )
}
