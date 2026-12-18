import { useMemo } from 'react'
import { ChevronRight, Search, X } from 'lucide-react'
import { workspaceLabel } from '../../domain/team'
import { formatShortWhen } from '../../domain/time'
import { formatCost } from '../../domain/observe'
import type { ObserveStoryItem } from '../../domain/observeStory'
import { useShell } from '../../store/shell'
import { Empty, Sheet, Spinner } from '../ui'
import { storySecondaryLine } from './storySecondaryLine'

const ORDER_STATUS_OPTIONS = [
  { key: '', label: '全部状态' },
  { key: 'working', label: '进行中' },
  { key: 'delivered', label: '已完成' },
  { key: 'failed', label: '异常' },
  { key: 'undone', label: '已撤销' },
]

export function ObserveDelegations({
  tz, loading, allOrderStories, openStoryTrace,
  orderSearch, setOrderSearch, orderStatus, setOrderStatus, orderRole, setOrderRole,
}: {
  tz: string
  loading: boolean
  allOrderStories: ObserveStoryItem[]
  openStoryTrace: (story: ObserveStoryItem, list: ObserveStoryItem[]) => void
  orderSearch: string
  setOrderSearch: (query: string) => void
  orderStatus: string
  setOrderStatus: (status: string) => void
  orderRole: string
  setOrderRole: (role: string) => void
}) {
  const { roster, openPlaybook } = useShell()
  const visibleOrders = useMemo(() => {
    const q = orderSearch.trim().toLowerCase()
    return allOrderStories.filter((s) => {
      if (orderStatus) {
        const st = s.order?.status ?? (s.hasIssue ? 'failed' : 'delivered')
        if (orderStatus === 'working') {
          if (!['working', 'queued', 'dispatching', 'reviewing'].includes(st)) return false
        } else if (st !== orderStatus) {
          return false
        }
      }
      if (orderRole && s.order) {
        const hasRole =
          s.order.roles.some((r) => r.key === orderRole) ||
          s.order.hops.some((h) => h.role?.key === orderRole)
        if (!hasRole) return false
      }
      if (q) {
        const hay = `${s.title} ${s.subtitle} ${s.order?.orderCode ?? ''} ${s.verdictLabel}`.toLowerCase()
        if (!hay.includes(q)) return false
      }
      return true
    })
  }, [allOrderStories, orderRole, orderSearch, orderStatus])

  return (
    <div className="obs-orders-root stack" role="region" aria-label="后台任务记录">
      <div className="obs-orders-filterbar">
        <label className="search grow">
          <Search size={15} />
          <input
            type="search"
            placeholder="搜索任务标题、编号或回答摘要…"
            aria-label="筛选后台任务记录"
            value={orderSearch}
            onChange={(e) => setOrderSearch(e.target.value)}
          />
          {orderSearch && (
            <button
              type="button"
              className="obs-clear-btn"
              aria-label="清空搜索"
              onClick={() => setOrderSearch('')}
            >
              <X size={13} />
            </button>
          )}
        </label>
        <select
          aria-label="按任务状态筛选"
          className="input obs-compact-select"
          value={orderStatus}
          onChange={(e) => setOrderStatus(e.target.value)}
        >
          {ORDER_STATUS_OPTIONS.map((opt) => (
            <option key={opt.key || 'all'} value={opt.key}>
              {opt.label}
            </option>
          ))}
        </select>
        {roster && (
          <select
            aria-label="按团队角色筛选"
            className="input obs-compact-select"
            value={orderRole}
            onChange={(e) => setOrderRole(e.target.value)}
          >
            <option value="">全部团队成员</option>
            {roster.core.map((r) => (
              <option key={r.key} value={r.key}>
                {r.name} · {workspaceLabel(r.title)}
              </option>
            ))}
            {roster.shopkeepers.map((r) => (
              <option key={r.key} value={r.key}>
                {workspaceLabel(r.name)}
              </option>
            ))}
          </select>
        )}
        <button
          type="button"
          className="obs-text-link"
          onClick={() => openPlaybook('secretary')}
        >
          团队说明书
        </button>
      </div>

      {loading && visibleOrders.length === 0 ? (
        <Sheet pad>
          <p className="row obs-meta-text">
            <Spinner /> 正在加载近期后台任务记录…
          </p>
        </Sheet>
      ) : visibleOrders.length === 0 ? (
        <Sheet pad>
          <Empty>
            {allOrderStories.length === 0
              ? '暂无后台任务记录。在大厅开始对话后，可在这里查看处理过程。'
              : '当前筛选条件下没有匹配的后台任务记录。'}
          </Empty>
        </Sheet>
      ) : (
        <div className="obs-feed-list">
          {visibleOrders.map((s) => {
            const meta = storySecondaryLine(s)
            return (
              <button
                key={s.id}
                type="button"
                className={`obs-feed-row obs-feed-btn${s.hasIssue ? ' is-issue' : ''}`}
                onClick={() => openStoryTrace(s, visibleOrders)}
              >
                <span className="obs-row-time obs-row-when">{formatShortWhen(s.at, tz)}</span>
                <div className="obs-row-main">
                  <div className="obs-row-title-line">
                    {s.hasIssue && <span className="obs-dot danger" aria-label="异常" />}
                    {!s.hasIssue && s.verdictTone === 'accent' && (
                      <span className="obs-dot accent" aria-label="进行中" />
                    )}
                    <span className="obs-row-title">{s.title}</span>
                    {s.order?.orderCode && (
                      <span className="obs-inline-code obs-mono">{s.order.orderCode}</span>
                    )}
                  </div>
                  {meta && <div className="obs-row-meta">{meta}</div>}
                  {s.hasIssue && s.diagnosticDetail && <div className="obs-row-diagnostic">{s.diagnosticDetail}</div>}
                </div>
                <span className="obs-row-right">
                  {s.costKnown && s.cost !== null && s.cost > 0 && (
                    <span className="obs-row-cost obs-mono">{formatCost(s.cost)}</span>
                  )}
                  <ChevronRight size={16} className="obs-row-arrow" aria-hidden="true" />
                </span>
              </button>
            )
          })}
        </div>
      )}
    </div>
  )
}
