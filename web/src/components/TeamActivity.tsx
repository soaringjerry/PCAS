import { useEffect, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { ArrowUpRight, ChevronDown, ChevronRight, Loader2, RotateCcw } from 'lucide-react'
import { backgroundFeed, decisionQueue, latestUndoable, type FeedItem } from '../domain/hall'
import type { DeliveryOrder, OrdersResponse } from '../domain/team'
import { formatAgo } from '../domain/time'
import { api } from '../store/api'
import { useStore } from '../store/context'
import { useToast } from '../store/toast'
import { RoleBadge } from './RoleBadge'

const SEEN_KEY = 'pcas.hall.seen'
const AWAY_SHOWN = 2

function readSeen(): number {
  try {
    return Number(localStorage.getItem(SEEN_KEY)) || Date.now() - 24 * 60 * 60 * 1000
  } catch {
    return Date.now() - 24 * 60 * 60 * 1000
  }
}

const STEP_LABELS = ['接单', '准备', '处理', '完成'] as const

function FeedGroup({ item, when, dot }: { item: FeedItem; when: ReactNode; dot: ReactNode }) {
  const { undo } = useStore()
  const toast = useToast()
  const [open, setOpen] = useState(false)
  const [busy, setBusy] = useState('')
  return (
    <li>
      <div>
        {when}
        <button type="button" className="h-open hall-group-toggle" aria-expanded={open} onClick={() => setOpen(!open)}>
          <span className="h-text">{item.text}</span>
          {open ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
        </button>
        {dot}
      </div>
      {open && (
        <>
          <ul className="hall-feed-items">
            {item.items!.map((it) => (
              <li key={it.actionId}>
                <span className="h-text">
                  {it.text}
                  {it.note && <span className="h-why"> · {it.note}</span>}
                </span>
                <button
                  type="button"
                  className="hall-btn quiet hall-undo"
                  disabled={busy === it.actionId}
                  aria-label={`放回去：${it.text}`}
                  onClick={async () => {
                    setBusy(it.actionId)
                    if (await undo(it.actionId)) toast.show('放回去了')
                    else setBusy('')
                  }}
                >
                  放回去
                </button>
              </li>
            ))}
          </ul>
          <div className="hall-feed-more">
            <Link to="/observe?view=tidy">在观察面板查看全部收拾记录 →</Link>
          </div>
        </>
      )}
    </li>
  )
}

function FeedRow({ item, fresh }: { item: FeedItem; fresh: boolean }) {
  const { state, undo } = useStore()
  const toast = useToast()
  const [busy, setBusy] = useState(false)
  const when = <span className="h-when">{formatAgo(item.at, state.settings.timezone ?? 'UTC')}</span>
  const text = <span className={`h-text${item.failed ? ' failed' : ''}`}>{item.text}</span>
  const dot = fresh && <span className="h-new" aria-label="新的" />
  if (item.items?.length) return <FeedGroup item={item} when={when} dot={dot} />
  if (!item.actionId) {
    const body = (
      <>
        {when}
        {text}
        {dot}
      </>
    )
    return <li>{item.to ? <Link to={item.to}>{body}</Link> : <div>{body}</div>}</li>
  }
  const actionId = item.actionId
  return (
    <li>
      <div>
        {when}
        {item.to ? (
          <Link to={item.to} className="h-open">
            {text}
          </Link>
        ) : (
          text
        )}
        {dot}
        <button
          type="button"
          className="hall-btn quiet hall-undo"
          disabled={busy}
          onClick={async () => {
            setBusy(true)
            if (await undo(actionId)) toast.show('撤销了')
            else setBusy(false)
          }}
        >
          撤销
        </button>
      </div>
    </li>
  )
}

function activeDeputyRuns(orders: DeliveryOrder[]): DeliveryOrder[] {
  return orders.filter(
    (ord) =>
      ord.kind === 'deputy_run' &&
      ord.status !== 'delivered' &&
      ord.status !== 'undone',
  )
}

function progressSummary(ord: DeliveryOrder): string {
  const total = Math.max(1, ord.stepper.length)
  const done = ord.stepper.filter((s) => s.state === 'done').length
  if (ord.status === 'failed') return '需要处理'
  const activeIdx = ord.stepper.findIndex((s) => s.state === 'active')
  const stepNum = activeIdx >= 0 ? activeIdx + 1 : Math.min(total, done + 1)
  return `进行中 ${stepNum}/${total}`
}

/**
 * Unified Home "团队动态" strip: replaces DecisionStrip, OrderTrackerStrip, and
 * AwayLine with one calm, SF-Express-inspired in-flight + needs-you + away block.
 * Never repeats Secretary conversation turns; exposes zero cost/cache metrics.
 */
export function TeamActivity() {
  const { state, undo } = useStore()
  const toast = useToast()
  const tz = state.settings.timezone ?? 'UTC'
  const [seen] = useState(readSeen)
  const [queueOpen, setQueueOpen] = useState(false)
  const [awayOpen, setAwayOpen] = useState(false)
  const [orders, setOrders] = useState<DeliveryOrder[]>([])
  const [refreshTick, setRefreshTick] = useState(0)

  const { items: decisions, working } = decisionQueue(state)
  const feed = backgroundFeed(state)
  const hasActiveStateRuns = state.runs.some((r) => r.status === 'running' || r.status === 'waiting')

  useEffect(() => {
    try {
      localStorage.setItem(SEEN_KEY, String(Date.now()))
    } catch {
      // Only affects which lines are marked new.
    }
  }, [])

  useEffect(() => {
    if (!hasActiveStateRuns && state.runs.length === 0) return
    let alive = true
    api<OrdersResponse>('/v1/workspace/orders?limit=6')
      .then((res) => {
        if (alive && Array.isArray(res?.orders)) {
          setOrders(activeDeputyRuns(res.orders))
        }
      })
      .catch(() => {})
    return () => {
      alive = false
    }
  }, [hasActiveStateRuns, refreshTick, state.revision, state.runs.length])

  const inFlight = hasActiveStateRuns || state.runs.length > 0 ? orders.slice(0, 3) : []
  if (decisions.length === 0 && inFlight.length === 0 && feed.length === 0) return null

  const freshAway = feed.some((f) => new Date(f.at).getTime() > seen)

  const undoLatestStep = async (ord: DeliveryOrder) => {
    const target = latestUndoable(ord)
    if (!target) return
    const ok = await undo(target.id)
    if (ok) {
      toast.show('已撤销这一步')
      setRefreshTick((n) => n + 1)
    }
  }

  return (
    <section className="hall-activity" aria-label="团队动态">
      {/* 1. Pinned: Needs user action (stale redo / manual handoff) */}
      {decisions.length > 0 && (
        <div className="hall-queue">
          <button type="button" className="hall-queue-bar" onClick={() => setQueueOpen((v) => !v)} aria-expanded={queueOpen}>
            <span className="hall-badge on">{decisions.length}</span>
            <span className="h-label">{decisions.length} 件要你动手</span>
            {working > 0 && <span className="h-working">副手在做 {working} 件</span>}
            <span className="h-toggle">{queueOpen ? <ChevronDown size={16} /> : <ChevronRight size={16} />}</span>
          </button>
          {queueOpen && (
            <ul className="hall-queue-list">
              {decisions.map((item) => (
                <li key={item.key}>
                  <span className={`hall-tag ${item.kind}`}>{{ redo: '依据变了', handoff: '要转交' }[item.kind]}</span>
                  <div className="grow">
                    <div className="h-title">{item.title}</div>
                    <div className="h-detail">{item.detail}</div>
                  </div>
                  {item.to && (
                    <Link className="hall-btn" to={item.to}>
                      去看看
                    </Link>
                  )}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}

      {/* 2. SF-style concise in-flight deputy runs (never Secretary turns) */}
      {inFlight.length > 0 && (
        <div className="hall-inflight" aria-label="副手正在推进">
          <div className="hall-inflight-head">
            <span className="hall-inflight-title">
              <Loader2 size={14} className="spin" aria-hidden="true" />
              正在推进（{inFlight.length}）
            </span>
            <Link to="/observe?view=orders" className="hall-inflight-all">
              全部动态
              <ArrowUpRight size={13} />
            </Link>
          </div>
          <ul className="hall-inflight-list">
            {inFlight.map((ord) => {
              const targetId = ord.shopId || ord.itemIds[0]
              const role = ord.shopkeeper || ord.roles[0]
              const undoable = latestUndoable(ord)
              return (
                <li key={ord.id} className={`hall-inflight-row ${ord.status}`}>
                  <div className="hall-inflight-main">
                    {role && <RoleBadge role={role} compact />}
                    {targetId ? (
                      <Link to={`/t/${targetId}`} className="hall-inflight-name">
                        {ord.title}
                      </Link>
                    ) : (
                      <span className="hall-inflight-name">{ord.title}</span>
                    )}
                    <span className={`hall-inflight-state ${ord.status}`}>{progressSummary(ord)}</span>
                  </div>
                  <div className="hall-inflight-progress" aria-label="推进进度">
                    {(ord.stepper.length > 0 ? ord.stepper : STEP_LABELS.map((l, i) => ({ key: String(i), label: l, state: i === 0 ? 'active' : 'pending' }))).map((st, idx) => (
                      <span key={st.key} className={`hall-inflight-seg ${st.state}`} title={STEP_LABELS[idx] ?? st.label} />
                    ))}
                  </div>
                  <div className="hall-inflight-meta">
                    <span className="tiny muted">{formatAgo(ord.updatedAt || ord.createdAt, tz)}</span>
                    {targetId && (
                      <Link to={`/t/${targetId}`} className="hall-btn quiet">
                        查看
                      </Link>
                    )}
                    {undoable && (
                      <button type="button" className="hall-btn quiet hall-undo" onClick={() => void undoLatestStep(ord)}>
                        <RotateCcw size={11} aria-hidden="true" />
                        撤销这一步
                      </button>
                    )}
                  </div>
                </li>
              )
            })}
          </ul>
        </div>
      )}

      {/* 3. Background activity while away */}
      {feed.length > 0 && (
        <div className={`hall-away${awayOpen ? ' open' : ''}`} role="region" aria-label="你不在的时候">
          <button type="button" className="hall-away-bar" aria-expanded={awayOpen} onClick={() => setAwayOpen((v) => !v)}>
            <span>你不在的时候：{feed.length} 件</span>
            {freshAway && <span className="h-new" aria-label="有新的" />}
            {feed.length > AWAY_SHOWN && <span className="h-toggle">{awayOpen ? <ChevronDown size={15} /> : <ChevronRight size={15} />}</span>}
          </button>
          <ol className="hall-feed-list">
            {(awayOpen ? feed : feed.slice(0, AWAY_SHOWN)).map((f) => (
              <FeedRow key={f.key} item={f} fresh={new Date(f.at).getTime() > seen} />
            ))}
          </ol>
          {awayOpen && (
            <div className="hall-away-foot">
              <Link to="/observe">全部动态 → 观察</Link>
            </div>
          )}
        </div>
      )}
    </section>
  )
}
