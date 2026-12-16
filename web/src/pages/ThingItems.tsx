import { useState } from 'react'
import { Link } from 'react-router'
import { CalendarClock, Check, Flame, Lightbulb, Plus, Sparkles, X } from 'lucide-react'
import { ongoingLine, urgentLine, type LineItem } from '../domain/lines'
import { thingProjectId, thingTitle, type Thing } from '../domain/things'
import { formatShortWhen } from '../domain/time'
import type { Task } from '../domain/types'
import { useStore } from '../store/context'

/* ---------- What the thing holds ---------- */

export function IdeaBanner({ thing }: { thing: Extract<Thing, { kind: 'idea' }> }) {
  const { state, dispatchUndoable } = useStore()
  const i = thing.item
  const canAct = i.status === 'active' || i.status === 'awakened' || i.status === 'shelved'

  if (i.status === 'awakened') {
    return (
      <div className="banner">
        <Sparkles size={16} />
        <div className="grow">
          <p>{i.wake?.reason ?? '它等的条件满足了。'}</p>
          <div className="quick-replies">
            <button type="button" onClick={() => dispatchUndoable({ type: 'ideaPromote', id: i.id }, '转成待办了')}>
              转成待办
            </button>
            <button type="button" onClick={() => dispatchUndoable({ type: 'ideaSnooze', id: i.id, days: 7 }, '好，再放一周')}>
              再放放
            </button>
            <button type="button" onClick={() => dispatchUndoable({ type: 'ideaDrop', id: i.id }, '已标为不做')}>
              不再推进
            </button>
          </div>
        </div>
      </div>
    )
  }

  if (i.status === 'promoted') {
    const task = state.tasks.find((t) => t.ideaId === i.id)
    return task ? (
      <div className="banner">
        <Check size={16} />
        <p>
          已经转成待办：<Link to={`/t/${task.id}`}>{task.title}</Link>
        </p>
      </div>
    ) : null
  }

  return (
    <>
      {canAct && (
        <div className="idea-action-bar" role="group" aria-label="想法推进">
          <button type="button" className="btn btn-primary btn-sm" onClick={() => void dispatchUndoable({ type: 'ideaPromote', id: i.id }, '已转为待办')}>
            转为待办
          </button>
          <button type="button" className="btn btn-sm" onClick={() => void dispatchUndoable({ type: 'ideaSnooze', id: i.id, days: 7 }, '好，延后一周')}>
            延后 7 天
          </button>
          <button type="button" className="btn btn-quiet btn-sm" onClick={() => void dispatchUndoable({ type: 'ideaDrop', id: i.id }, '已标为不做')}>
            不再推进
          </button>
        </div>
      )}
      {i.status === 'shelved' && i.conditions.length > 0 && (
        <section className="section">
          <div className="section-label">满足这些条件时，它会自己回来</div>
          <div className="group">
            {i.conditions.map((c) => (
              <div key={c.id} className="check-row">
                <span className={`cond-mark${c.met ? ' met' : ''}`} aria-hidden>
                  {c.met && <Check size={11} strokeWidth={3} />}
                </span>
                <span className={`text${c.met ? ' done' : ''}`}>{c.description}</span>
                <button
                  type="button"
                  className="btn btn-quiet btn-icon btn-sm del"
                  aria-label={`删掉条件：${c.description}`}
                  onClick={() => dispatchUndoable({ type: 'removeCondition', ideaId: i.id, conditionId: c.id }, '删掉了这个条件')}
                >
                  <X size={14} />
                </button>
              </div>
            ))}
          </div>
        </section>
      )}
    </>
  )
}

export function Checklist({ task }: { task: Task }) {
  const { dispatch, dispatchUndoable } = useStore()
  const [text, setText] = useState('')
  const done = task.checklist.filter((c) => c.done).length
  const total = task.checklist.length
  const pct = total > 0 ? Math.round((done / total) * 100) : 0

  return (
    <section className="section">
      <div className="section-head-bar">
        <div className="section-label">
          子任务{total > 0 && <span className="faint"> · {done}/{total}</span>}
        </div>
        {total > 0 && <span className="section-pct">{pct}%</span>}
      </div>
      <div className="group">
        {total > 0 && (
          <div className="checklist-meter" aria-hidden="true">
            <div style={{ width: `${pct}%` }} />
          </div>
        )}
        {task.checklist.map((c) => (
          <div key={c.id} className="check-row">
            <button
              type="button"
              className={`circle${c.done ? ' on' : ''}`}
              aria-label={c.done ? '标为未完成' : '完成'}
              onClick={() => dispatch({ type: 'toggleCheck', taskId: task.id, itemId: c.id })}
            >
              <Check size={12} strokeWidth={3} className="check-glyph" />
            </button>
            <span className={`text${c.done ? ' done' : ''}`}>{c.text}</span>
            <button
              type="button"
              className="btn btn-quiet btn-icon btn-sm del"
              aria-label={`删掉：${c.text}`}
              onClick={() => dispatchUndoable({ type: 'removeCheck', taskId: task.id, itemId: c.id }, '删掉了这一步')}
            >
              <X size={14} />
            </button>
          </div>
        ))}
        <form
          className="check-row"
          onSubmit={async (e) => {
            e.preventDefault()
            if (!text.trim()) return
            if (!(await dispatch({ type: 'addCheck', taskId: task.id, text: text.trim() }))) return
            setText('')
          }}
        >
          <span className="plus">
            <Plus size={16} />
          </span>
          <input className="add" value={text} onChange={(e) => setText(e.target.value)} placeholder="加一步…" aria-label="加一步" />
          {text.trim() && (
            <button type="submit" className="btn btn-sm btn-primary">
              添加
            </button>
          )}
        </form>
      </div>
    </section>
  )
}

/** One thing inside a project: the done circle, and the rest opens it. */
function ItemRow({ item }: { item: LineItem }) {
  const { state, dispatchUndoable } = useStore()
  const { thing } = item
  const timezone = state.settings.timezone ?? 'UTC'
  const task = thing.kind === 'task' ? thing.item : undefined
  const overdue = item.tone === 'late'
  const checkTotal = task?.checklist.length ?? 0
  const checkDone = task ? task.checklist.filter((c) => c.done).length : 0

  return (
    <div className="lrow item-row">
      {task ? (
        <button
          type="button"
          className={`circle${task.status === 'doing' ? ' doing' : ''}${task.status === 'waiting' ? ' waiting' : ''}`}
          aria-label={`做完了：${task.title}`}
          onClick={() => dispatchUndoable({ type: 'setTaskStatus', id: thing.id, status: 'done' }, '做完了')}
        >
          <Check size={11} strokeWidth={3} className="check-glyph" />
        </button>
      ) : (
        <span className="glyph-idea" aria-hidden>
          <Lightbulb size={17} />
        </span>
      )}
      <Link to={`/t/${thing.id}`} className="body">
        <span className="item-row-top">
          <span className="title">{thingTitle(thing)}</span>
          {task && (
            <span className="item-row-badges">
              {task.urgent && (
                <span className="item-badge urgent">
                  <Flame size={10} aria-hidden />
                  尽快
                </span>
              )}
              {task.status === 'doing' && <span className="item-badge doing">进行中</span>}
              {task.status === 'waiting' && <span className="item-badge waiting">{task.waitingFor ? `等 ${task.waitingFor}` : '等待中'}</span>}
              {task.due && (
                <span className={`item-badge${overdue ? ' late' : ''}`}>
                  <CalendarClock size={10} aria-hidden />
                  {formatShortWhen(task.due, timezone)}
                </span>
              )}
              {checkTotal > 0 && (
                <span className="item-badge">
                  {checkDone}/{checkTotal}
                </span>
              )}
            </span>
          )}
        </span>
        {item.reason && <span className={`reason ${item.tone}`}>{item.reason}</span>}
      </Link>
    </div>
  )
}

export function ProjectItems({ projectId }: { projectId: string }) {
  const { state, dispatch, dispatchUndoable } = useStore()
  const [text, setText] = useState('')
  const [showParked, setShowParked] = useState(false)
  const [showDone, setShowDone] = useState(false)
  const mine = (i: { thing: Thing }) => thingProjectId(i.thing) === projectId
  const urgent = urgentLine(state).filter(mine)
  const { active, parked } = ongoingLine(state)
  const items = [...urgent, ...active.filter(mine)]
  const shelved = parked.filter(mine)
  const doneTasks = state.tasks
    .filter((t) => t.projectId === projectId && t.status === 'done')
    .sort((a, b) => b.updatedAt.localeCompare(a.updatedAt))

  return (
    <section className="section">
      <div className="section-head-bar">
        <div className="section-label">
          里面的事{items.length > 0 && <span className="faint"> · {items.length} 件进行中</span>}
        </div>
        {doneTasks.length > 0 && (
          <button type="button" className="section-toggle-btn" aria-expanded={showDone} onClick={() => setShowDone((v) => !v)}>
            {showDone ? '收起已完成' : `已完成 ${doneTasks.length} 件`}
          </button>
        )}
      </div>
      <div className="group">
        {items.map((i) => (
          <ItemRow key={i.thing.id} item={i} />
        ))}
        {shelved.length > 0 && (
          <>
            <button type="button" className="disclosure" onClick={() => setShowParked((v) => !v)} aria-expanded={showParked}>
              {showParked ? '收起放着的想法' : `还有 ${shelved.length} 个想法放着`}
            </button>
            {showParked && shelved.map((i) => <ItemRow key={i.thing.id} item={i} />)}
          </>
        )}
        {showDone &&
          doneTasks.map((t) => (
            <div key={t.id} className="lrow item-row item-row-done">
              <button
                type="button"
                className="circle on"
                aria-label={`改回未完成：${t.title}`}
                onClick={() => dispatchUndoable({ type: 'setTaskStatus', id: t.id, status: 'todo' }, '已改回未完成')}
              >
                <Check size={11} strokeWidth={3} />
              </button>
              <Link to={`/t/${t.id}`} className="body">
                <span className="title">{t.title}</span>
              </Link>
            </div>
          ))}
        <form
          className="check-row"
          onSubmit={async (e) => {
            e.preventDefault()
            if (!text.trim()) return
            if (!(await dispatch({ type: 'addTask', title: text.trim(), projectId }))) return
            setText('')
          }}
        >
          <span className="plus">
            <Plus size={16} />
          </span>
          <input className="add" value={text} onChange={(e) => setText(e.target.value)} placeholder="加一件事…" aria-label="加一件事" />
          {text.trim() && (
            <button type="submit" className="btn btn-sm btn-primary">
              添加
            </button>
          )}
        </form>
      </div>
    </section>
  )
}
