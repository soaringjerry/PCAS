import { useEffect, useMemo, useState } from 'react'
import { Link } from 'react-router'
import { ArrowUpRight, Check, FolderKanban, Lightbulb, ListChecks, Plus, X } from 'lucide-react'
import { RoleBadge } from '../components/RoleBadge'
import {
  groupProjectsByArea,
  ideaNote,
  workPool,
  STALE_DAYS,
  type PoolRow,
  projectCards,
  withShopHealth,
  type ProjectViewCard,
} from '../domain/hall'
import { projectStatusLabel } from '../domain/labels'
import { workspaceLabel, type ShopsResponse } from '../domain/team'
import { Seg, type SegItem } from '../components/ui'
import { formatAgo } from '../domain/time'
import { api } from '../store/api'
import { useStore } from '../store/context'
import { useShell } from '../store/shell'
import { useToast } from '../store/toast'

/* ---------- Projects (unified with shop health & shopkeeper) ---------- */

const PROJECTS_SHOWN = 6

function ProjectCardTile({ card }: { card: ProjectViewCard }) {
  const showHealth = card.health === 'critical' || card.health === 'busy'
  const metaParts = [
    card.project.status !== 'active' ? projectStatusLabel[card.project.status].text : '',
    card.open > 0 ? `${card.open} 件在做` : '',
    card.estimatedHours ? `${card.estimatedHours.toFixed(1)}h` : '',
  ].filter(Boolean)

  return (
    <div className={`hall-card${card.fresh ? ' fresh' : ''}`} role="listitem">
      <Link to={`/t/${card.project.id}`} className="hall-card-link">
        <span className="h-top-row">
          <span className="h-name">
            {card.project.name}
            {card.fresh && <span className="h-dot" aria-label="有新进展" />}
          </span>
          <ArrowUpRight size={14} className="h-arrow" aria-hidden="true" />
        </span>
        {(metaParts.length > 0 || showHealth) && (
          <span className="h-meta">
            {metaParts.join(' · ')}
            {showHealth && card.healthLabel && (
              <span className={`health-pill ${card.health}`}>{card.healthLabel}</span>
            )}
          </span>
        )}
        {card.next ? <span className="h-last">下一步：{card.next}</span> : card.goal && <span className="h-last">{card.goal}</span>}
      </Link>
      {card.shopkeeper && (
        <div className="hall-card-foot">
          <RoleBadge role={card.shopkeeper} compact />
        </div>
      )}
    </div>
  )
}

export function ProjectWall() {
  const { state } = useStore()
  const { prefill } = useShell()
  const [shops, setShops] = useState<ShopsResponse | null>(null)
  const [all, setAll] = useState(false)

  useEffect(() => {
    let alive = true
    api<ShopsResponse>('/v1/workspace/shops')
      .then((res) => {
        if (alive && Array.isArray(res?.areas)) setShops(res)
      })
      .catch(() => {})
    return () => {
      alive = false
    }
  }, [state.projects.length, state.tasks.length])

  const baseCards = useMemo(() => projectCards(state), [state])
  const merged = useMemo(() => withShopHealth(baseCards, shops), [baseCards, shops])
  const shownCards = all ? merged : merged.slice(0, PROJECTS_SHOWN)
  const { grouped, sections } = useMemo(() => groupProjectsByArea(shownCards), [shownCards])

  return (
    <section className="hall-panel hall-projects" aria-label="项目">
      <header className="hall-head small">
        <span className="hall-head-icon projects" aria-hidden="true">
          <FolderKanban size={15} />
        </span>
        <h2>活跃工作区</h2>
        {merged.length > 0 && <span className="hall-count">{merged.length}</span>}
        <span className="hall-head-meta" />
        <button
          type="button"
          className="hall-head-act"
          onClick={() => prefill('desk', '建一个新项目：')}
        >
          <Plus size={13} />
          新建
        </button>
      </header>
      {merged.length === 0 ? (
        <p className="hall-empty">还没有项目。几件事聚在一起时，后台会提议合成一个。</p>
      ) : grouped ? (
        <div className="hall-project-areas">
          {sections.map((sec) => (
            <div key={sec.id} className="hall-area-group">
              <div className="hall-area-head">
                <span className="hall-area-name">{sec.name}</span>
                {sec.manager && <RoleBadge role={sec.manager} compact />}
                {sec.briefing && <span className="hall-area-brief">{workspaceLabel(sec.briefing)}</span>}
              </div>
              <div className="hall-cards" role="list">
                {sec.cards.map((c) => (
                  <ProjectCardTile key={c.project.id} card={c} />
                ))}
              </div>
            </div>
          ))}
          {merged.length > PROJECTS_SHOWN && (
            <button type="button" className="link-btn hall-rest" aria-expanded={all} onClick={() => setAll((v) => !v)}>
              {all ? '收起' : `还有 ${merged.length - PROJECTS_SHOWN} 个`}
            </button>
          )}
        </div>
      ) : (
        <div className="hall-cards" role="list">
          {shownCards.map((c) => (
            <ProjectCardTile key={c.project.id} card={c} />
          ))}
          {merged.length > PROJECTS_SHOWN && (
            <button type="button" className="link-btn hall-rest" aria-expanded={all} onClick={() => setAll((v) => !v)}>
              {all ? '收起' : `还有 ${merged.length - PROJECTS_SHOWN} 个`}
            </button>
          )}
        </div>
      )}
    </section>
  )
}

type Filter = 'all' | 'task' | 'idea' | 'doing' | 'stale'

function WorkRow({ row, project }: { row: PoolRow; project?: string }) {
  const { state, dispatchUndoable, dispatch } = useStore()
  const toast = useToast()
  const { id, item, awake, stale } = row
  const label = row.kind === 'idea'
    ? awake ? '已唤醒' : item.status === 'shelved' ? '搁置' : '想法'
    : item.status === 'doing' ? '进行中' : item.status === 'waiting' ? '等待' : '待办'
  const detail = row.kind === 'idea' ? ideaNote(row.item) : row.item.waitingFor
  const note = [
    detail,
    project,
    item.creation && item.creation.by !== 'secretary' ? '后台建的' : '',
    formatAgo(item.updatedAt, state.settings.timezone ?? 'UTC'),
  ].filter(Boolean).join(' · ')
  const keep = async () => {
    if (await dispatch({ type: 'touchItem', id })) toast.show('已保留，14 天后再看')
  }

  return (
    <li className={`pool-row${awake ? ' awake' : ''}`}>
      <div className="hall-task">
        {row.kind === 'task' ? (
          <button type="button" className="hall-check" aria-label={`做完了：${item.title}`} title="做完了"
            onClick={() => dispatchUndoable({ type: 'setTaskStatus', id, status: 'done' }, '做完了')}>
            <span className="ring"><Check size={11} strokeWidth={2.5} aria-hidden /></span>
          </button>
        ) : <Lightbulb className="pool-bulb" size={16} aria-hidden />}
        <Link to={`/t/${id}`} className="hall-task-body">
          <span className="pool-title">
            <span className="h-title">{item.title}</span>
            <span className="pool-badge">{label}</span>
            {stale > 0 && <span className="pool-badge stale">久置 {stale} 天</span>}
          </span>
          <span className="h-note">{note}</span>
        </Link>
        {row.kind === 'idea' && (
          <button type="button" className={`hall-btn${awake ? ' solid' : ''}`} onClick={() => dispatchUndoable({ type: 'ideaPromote', id }, '已转为待办')}>
            {awake ? '转成待办' : '转待办'}
          </button>
        )}
      </div>
      {awake && item.wake && (
        <div className="pool-actions">
          <button type="button" className="link-btn" onClick={() => dispatchUndoable({ type: 'ideaSnooze', id, days: 7 }, '已暂缓 7 天')}>再放 7 天</button>
        </div>
      )}
      {stale > 0 && (
        <div className="pool-actions">
          <button type="button" className="link-btn" onClick={() => dispatchUndoable({ type: 'archiveItem', id }, '已归档关闭')}>归档关闭</button>
          <button type="button" className="link-btn" onClick={keep}>再留 14 天</button>
        </div>
      )}
    </li>
  )
}

export function WorkPoolWall() {
  const { state } = useStore()
  const { prefill } = useShell()
  const [folded, setFolded] = useState(false)
  const [filter, setFilter] = useState<Filter>('all')
  const [dismissed, setDismissed] = useState('')
  const rows = workPool(state)
  const tasks = rows.filter((r) => r.kind === 'task')
  const doing = tasks.filter((r) => r.item.status === 'doing')
  const todo = tasks.filter((r) => r.item.status !== 'doing')
  const stale = rows.filter((r) => r.stale > 0)
  const review = stale.map((r) => r.id).join(',')
  const selected = filter === 'stale' && !stale.length ? 'all' : filter
  const items: SegItem<Filter>[] = [
    { value: 'all', label: '全部', count: rows.length },
    { value: 'task', label: '待办', count: todo.length },
    { value: 'idea', label: '想法', count: rows.length - tasks.length },
    { value: 'doing', label: '进行中', count: doing.length },
  ]
  if (stale.length) items.push({ value: 'stale', label: '久置待理', count: stale.length })
  const shown = selected === 'stale' ? stale : selected === 'doing' ? doing : selected === 'task' ? todo : selected === 'all' ? rows : rows.filter((r) => r.kind === 'idea')
  const projects = new Map(state.projects.map((p) => [p.id, p.name]))

  return (
    <section className="hall-panel hall-pool" aria-label="待办与想法">
      <header className="hall-head small">
        <span className="hall-head-icon todos" aria-hidden><ListChecks size={15} /></span>
        <h2><button type="button" className="hall-fold" aria-expanded={!folded} onClick={() => setFolded(!folded)}>工作与想法池</button></h2>
        <button type="button" className="hall-head-act" onClick={() => prefill('desk', '记一个想法：')}><Plus size={13} />记想法</button>
        <button type="button" className="hall-head-act" onClick={() => prefill('desk', '记一条待办：')}><Plus size={13} />记待办</button>
      </header>
      <div hidden={folded}>
        <Seg items={items} value={selected} onChange={setFilter} label="筛选待办与想法" />
        {review && dismissed !== review && (
          <div className="pool-review">
            <button className="link-btn" type="button" onClick={() => setFilter('stale')}>
              有 {stale.length} 条至少 {STALE_DAYS} 天未动，要归档关闭吗？
            </button>
            <button className="btn btn-quiet btn-icon btn-sm" type="button" aria-label="暂时收起久置提醒" onClick={() => setDismissed(review)}><X size={14} /></button>
          </div>
        )}
        {shown.length ? (
          <ul className="pool-list">
            {shown.map((row) => <WorkRow key={row.id} row={row} project={projects.get(row.item.projectId ?? '')} />)}
          </ul>
        ) : <p className="hall-empty">{selected === 'doing' ? '暂无进行中的任务。' : selected === 'idea' ? '还没有想法。' : selected === 'task' ? '没有未定时间的待办。' : '还没有未定时间的待办或想法。'}</p>}
      </div>
    </section>
  )
}
