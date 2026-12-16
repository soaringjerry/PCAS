import { useEffect, useMemo, useState, type CSSProperties } from 'react'
import { Link } from 'react-router'
import { ArrowUpRight, Check, CircleAlert, FolderKanban, Lightbulb, ListChecks, Plus } from 'lucide-react'
import { RoleBadge } from '../components/RoleBadge'
import {
  groupProjectsByArea,
  ideaNote,
  ideaWall,
  projectCards,
  todoOrder,
  withShopHealth,
  type ProjectViewCard,
} from '../domain/hall'
import { projectStatusLabel } from '../domain/labels'
import type { ShopsResponse } from '../domain/team'
import { isOpenTask } from '../domain/things'
import { formatAgo } from '../domain/time'
import { api } from '../store/api'
import { useStore } from '../store/context'
import { useShell } from '../store/shell'
import { useInProgress } from '../store/schedule'

/* ---------- Projects (unified with shop health & shopkeeper) and Ideas ---------- */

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
    <section className="hall-panel hall-projects" aria-labelledby="hall-projects-title">
      <header className="hall-head small">
        <span className="hall-head-icon projects" aria-hidden="true">
          <FolderKanban size={15} />
        </span>
        <h2 id="hall-projects-title">项目</h2>
        {merged.length > 0 && <span className="hall-count">{merged.length}</span>}
        <span className="hall-head-meta">{merged.length > 1 ? '紧急和有新进展的在前' : ''}</span>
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
                {sec.briefing && <span className="hall-area-brief">{sec.briefing}</span>}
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

/**
 * 待办: to-dos with no time; whatever has a time is under 今天.
 */
export function ProgressWall({ read }: { read: ReturnType<typeof useInProgress> }) {
  const { state, dispatchUndoable } = useStore()
  const { prefill } = useShell()
  const timezone = state.settings.timezone ?? 'UTC'
  if (read.value === undefined) {
    if (read.phase !== 'failed') return null
    return (
      <section className="hall-panel hall-progress" aria-labelledby="hall-progress-title">
        <header className="hall-head small">
          <span className="hall-head-icon todos" aria-hidden="true">
            <ListChecks size={15} />
          </span>
          <h2 id="hall-progress-title">待办</h2>
        </header>
        <p className="hall-problem" role="alert">
          <CircleAlert size={14} />
          <span>没读出来：{read.problem}</span>
          <button type="button" className="link-btn" onClick={read.retry}>
            重试
          </button>
        </p>
      </section>
    )
  }
  const items = todoOrder(read.value.items.filter((t) => isOpenTask(state.tasks.find((s) => s.id === t.id) ?? t)))
  if (items.length === 0 && read.value.remaining === 0) return null
  return (
    <section className="hall-panel hall-progress" aria-labelledby="hall-progress-title">
      <header className="hall-head small">
        <span className="hall-head-icon todos" aria-hidden="true">
          <ListChecks size={15} />
        </span>
        <h2 id="hall-progress-title">待办</h2>
        <span className="hall-count">{items.length + read.value.remaining}</span>
        <span className="hall-head-meta">没定时间的</span>
        <button
          type="button"
          className="hall-head-act"
          onClick={() => prefill('desk', '记一条待办：')}
        >
          <Plus size={13} />
          记一件
        </button>
      </header>
      <div className="hall-scroll">
        {items.map((task) => {
          const project = state.projects.find((p) => p.id === task.projectId)?.name
          return (
            <div key={task.id} className={`hall-task${task.urgent ? ' urgent' : ''}`}>
              <button
                type="button"
                className="hall-check"
                aria-label={`做完了：${task.title}`}
                title="做完了"
                onClick={() => dispatchUndoable({ type: 'setTaskStatus', id: task.id, status: 'done' }, '做完了')}
              >
                <span className="ring">
                  <Check size={11} strokeWidth={2.5} aria-hidden="true" />
                </span>
              </button>
              <Link to={`/t/${task.id}`} className="hall-task-body">
                <span className="h-title">{task.title}</span>
                <span className="h-note">{[task.urgent ? '你说过要尽快' : '', project, task.creation && task.creation.by !== 'secretary' ? '后台建的' : '', formatAgo(task.updatedAt, timezone)].filter(Boolean).join(' · ')}</span>
              </Link>
            </div>
          )
        })}
        {read.value.remaining > 0 && <p className="hall-foot">还有 {read.value.remaining} 件没列出来，在各自的项目里，搜索也能找到。</p>}
      </div>
    </section>
  )
}

export function IdeaWall() {
  const { state, dispatchUndoable } = useStore()
  const { prefill } = useShell()
  const { awake, drifting } = ideaWall(state)
  const flows = drifting.length >= 5
  const loop = flows ? [...drifting, ...drifting] : drifting
  const style = { '--flow-duration': `${Math.max(36, drifting.length * 7)}s` } as CSSProperties
  const totalIdeas = awake.length + drifting.length

  return (
    <section className="hall-panel hall-ideas" aria-labelledby="hall-ideas-title">
      <header className="hall-head small">
        <span className="hall-head-icon ideas" aria-hidden="true">
          <Lightbulb size={15} />
        </span>
        <h2 id="hall-ideas-title">想法</h2>
        {totalIdeas > 0 && <span className="hall-count">{totalIdeas}</span>}
        <span className="hall-head-meta">{flows ? '闲时慢慢流过，指着它就停' : ''}</span>
        <button
          type="button"
          className="hall-head-act"
          onClick={() => prefill('desk', '要不')}
        >
          <Plus size={13} />
          记想法
        </button>
      </header>
      {awake.slice(0, 2).map((idea) => (
        <div key={idea.id} className="hall-awake">
          <div className="h-top">
            <span className="h-flag">被唤醒</span>
            <Link to={`/t/${idea.id}`}>{idea.title}</Link>
          </div>
          <p>{idea.wake?.reason ?? '它等的条件满足了。'}</p>
          <div className="h-row">
            <button type="button" className="hall-btn solid" onClick={() => dispatchUndoable({ type: 'ideaPromote', id: idea.id }, '转成待办了')}>
              转成待办
            </button>
            <button type="button" className="hall-btn quiet" onClick={() => dispatchUndoable({ type: 'ideaSnooze', id: idea.id, days: 7 }, '好，再放一周')}>
              再放放
            </button>
          </div>
        </div>
      ))}
      {drifting.length === 0 && awake.length === 0 ? (
        <p className="hall-empty">还没有想法。随口说一句「要不……」就会记到这里。</p>
      ) : (
        <div className={`hall-flow${flows ? ' moving' : ' static'}`}>
          <ul className="h-track" style={style}>
            {loop.map((idea, i) => (
              <li key={`${idea.id}-${i}`} aria-hidden={i >= drifting.length || undefined}>
                <Link to={`/t/${idea.id}`} tabIndex={i >= drifting.length ? -1 : undefined}>
                  <span className="h-text">{idea.title}</span>
                  <span className="h-note">
                    {ideaNote(idea)} · {formatAgo(idea.updatedAt, state.settings.timezone ?? 'UTC')}
                  </span>
                </Link>
              </li>
            ))}
          </ul>
        </div>
      )}
    </section>
  )
}
