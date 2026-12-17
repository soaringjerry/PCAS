import { VersionHistoryButton } from '../components/VersionHistorySheet'
import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { Check, ChevronDown, ChevronLeft, ChevronUp, Pencil, Trash2 } from 'lucide-react'
import { OriginLine } from '../components/DossierSheet'
import { FactPopover, type ActiveFactEditor, type FactEditorKind } from '../components/FactPopover'
import { ConfirmModal } from '../components/Overlay'
import { SaveMark, type SaveState } from '../components/ui'
import { Markdown } from '../components/Markdown'
import { isAwake, staleDays } from '../domain/hall'
import { projectStatusLabel, taskStatusLabel } from '../domain/labels'
import { effortText } from '../domain/studio'
import type { TaskDossier } from '../domain/team'
import { isOpenTask, thingProjectId, thingTitle, type Thing } from '../domain/things'
import { clockTime, dayOffset, formatShortWhen } from '../domain/time'
import type { Task } from '../domain/types'
import { useStore } from '../store/context'
import { useShell } from '../store/shell'

/** True when notes contain rich Markdown structure or long multi-paragraph text that reads far better rendered. */
function isRichNotes(text: string): boolean {
  const t = text.trim()
  if (!t) return false
  if (/^\s*#{1,4}\s+/m.test(t)) return true
  if (/^\s*\|?(\s*:?-{2,}:?\s*\|)+/m.test(t)) return true
  if (/```/.test(t)) return true
  if (t.length > 360 || t.split('\n').length > 8) return true
  return false
}

/* ---------- Header ---------- */

/** When the reminder set by the secretary goes off (contracts §3), if it will. */
function reminderAt(task: Task): string | undefined {
  const t = task.triggers.find((t) => t.id === 'due-reminder')
  return t?.active && t.nextAt ? t.nextAt : undefined
}

const ideaStatusText = { active: '想法', awakened: '刚被唤醒', shelved: '放着', promoted: '已转成待办', dropped: '不做了' } as const

type Fact = {
  text: string
  tone?: 'late' | 'owed'
  /** Editor opened on click (direct control + "或者跟秘书说 ›" fallback). */
  editor?: FactEditorKind
  editorTitle?: string
  hint?: string
  /** The sentence this fact starts in the secretary's input. */
  say?: string
  /** Compact "+ 设置" trigger for unset optional properties. */
  add?: boolean
  /** Where the fact is decided, when that is not this page. */
  to?: string
}

/** Single unified property bar for a thing (replaces duplicate right-rail controls). */
function facts(state: ReturnType<typeof useStore>['state'], thing: Thing): Fact[] {
  const timezone = state.settings.timezone ?? 'UTC'
  const project = state.projects.find((p) => p.id === thingProjectId(thing))?.name
  const inProject: Fact[] = project
    ? [{ text: project, editor: 'project', editorTitle: '归属项目', say: '把这件事挪到项目：' }]
    : []
  if (thing.kind === 'task') {
    const t = thing.item
    const open = isOpenTask(t)
    const remind = state.settings.followUps ? reminderAt(t) : undefined
    const late = t.due && open && new Date(t.due).getTime() < Date.now()
    const hasMoreToSet =
      open &&
      (!t.due || (!remind && state.settings.followUps) || (!project && state.projects.length > 0) || !t.urgent)
    return [
      {
        text: t.status === 'waiting' && t.waitingFor ? `在等${t.waitingFor}` : taskStatusLabel[t.status].text,
        editor: 'status',
        editorTitle: '任务状态',
        say: '把状态改成：',
      },
      ...(t.due
        ? [
            {
              text: `${formatShortWhen(t.due, timezone)} 截止`,
              tone: late ? ('late' as const) : undefined,
              editor: 'due' as const,
              editorTitle: '截止时间',
              say: '把截止时间改到：',
            },
          ]
        : []),
      ...(t.estimatedHours != null
        ? [
            {
              text: effortText(t.estimatedHours),
              editor: 'secretary' as const,
              editorTitle: '调整工作量估算',
              hint: '工作量估算会影响建议开工日，说一句新的时长即可更新。',
              say: '这件事的工作量改成：',
            },
          ]
        : []),
      ...(open && t.startDate ? [{ text: `${Number(t.startDate.slice(5, 7))}月${Number(t.startDate.slice(8, 10))}日 开工` }] : []),
      ...inProject,
      ...(remind
        ? [
            {
              text: `${t.due && dayOffset(remind, timezone) === dayOffset(t.due, timezone) ? clockTime(remind, timezone) : formatShortWhen(remind, timezone)} 提醒`,
              editor: 'secretary' as const,
              editorTitle: '调整提醒时间',
              hint: '提醒由秘书按你的时区设置触发时间。',
              say: '把提醒改到：',
            },
          ]
        : []),
      ...(t.owedTo ? [{ text: `${t.owedTo.who}在等你`, tone: 'owed' as const }] : []),
      ...(open && t.urgent
        ? [{ text: '尽快', tone: 'owed' as const, editor: 'urgent' as const, editorTitle: '紧急程度', say: '这件事不急了' }]
        : []),
      ...(open && !state.settings.followUps && reminderAt(t) ? [{ text: '提醒已在设置里停了', to: '/settings' }] : []),
      ...(hasMoreToSet ? [{ text: '＋ 设置', add: true, editor: 'more' as const, editorTitle: '补充设置' }] : []),
    ]
  }
  if (thing.kind === 'idea') {
    const canAssignProject = !project && state.projects.length > 0
    return [
      { text: thing.item.status === 'awakened' && !isAwake(thing.item) ? '已暂缓提醒' : ideaStatusText[thing.item.status] },
      ...inProject,
      ...(canAssignProject ? [{ text: '归到项目', add: true, editor: 'project' as const, editorTitle: '归属项目', say: '把这件事归到项目：' }] : []),
    ]
  }
  const p = thing.item
  const open = state.tasks.filter((t) => t.projectId === p.id && isOpenTask(t)).length
  return [
    { text: projectStatusLabel[p.status].text, editor: 'status', editorTitle: '项目阶段', say: '把这个项目的状态改成：' },
    ...(open ? [{ text: `${open} 件没做完` }] : []),
  ]
}

/** Single unified property bar: click any pill to edit directly (desktop Popover / mobile drawer), with a "或者跟秘书说" fallback. */
function InfoLine({ thing }: { thing: Thing }) {
  const { state, dispatchUndoable } = useStore()
  const { prefill } = useShell()
  const [active, setActive] = useState<{ index: number; editor: ActiveFactEditor } | null>(null)
  const anchorRef = useRef<HTMLElement | null>(null)
  const list = facts(state, thing)

  return (
    <div className="info-line" role="group" aria-label="这件事的情况">
      {list.map((f, i) =>
        f.to ? (
          <Link key={i} to={f.to} className="fact off">
            {f.text}
          </Link>
        ) : f.editor ? (
          <button
            key={i}
            type="button"
            className={`fact${f.add ? ' add' : ''}${f.tone ? ` ${f.tone}` : ''}${active?.index === i ? ' open' : ''}`}
            aria-expanded={f.editor === 'secretary' ? undefined : active?.index === i}
            title={f.editor === 'secretary' ? '点一下告诉秘书' : '点一下直接修改，或交给秘书'}
            onClick={(e) => {
              if (f.editor === 'secretary' && f.say) {
                setActive(null)
                prefill(thing.id, f.say)
                return
              }
              if (active?.index === i) {
                setActive(null)
                return
              }
              anchorRef.current = e.currentTarget
              setActive({
                index: i,
                editor: {
                  kind: f.editor!,
                  title: f.editorTitle || f.text,
                  say: f.say,
                  hint: f.hint,
                },
              })
            }}
          >
            {f.text}
          </button>
        ) : (
          <span key={i} className={`fact plain${f.tone ? ` ${f.tone}` : ''}`}>
            {f.text}
          </span>
        ),
      )}
      {thing.kind === 'task' && isOpenTask(thing.item) && (
        <button type="button" className="fact" onClick={() => dispatchUndoable({ type: 'taskDemoteToIdea', id: thing.id }, '已退回想法')}>
          退回想法
        </button>
      )}
      {thing.kind !== 'project' && staleDays(thing.item) > 0 && (
        <button type="button" className="fact" onClick={() => dispatchUndoable({ type: 'archiveItem', id: thing.id }, '已归档关闭')}>
          归档关闭
        </button>
      )}
      <VersionHistoryButton kind="work_item" id={thing.id} />
      {thing.kind === 'project' && <VersionHistoryButton kind="project_handover" id={thing.id} label="交接历史版本" />}
      {active && (
        <FactPopover
          key={`${thing.id}-${active.index}-${active.editor.kind}`}
          thing={thing}
          editor={active.editor}
          anchor={anchorRef}
          onClose={() => setActive(null)}
        />
      )}
    </div>
  )
}

function DoneCircle({ task }: { task: Task }) {
  const { dispatchUndoable } = useStore()
  const done = task.status === 'done'
  return (
    <button
      type="button"
      className={`circle title-check${done ? ' on' : ''}`}
      aria-label={done ? '改回没做完' : '做完了'}
      aria-pressed={done}
      onClick={() => dispatchUndoable({ type: 'setTaskStatus', id: task.id, expectedItemVersion: task.recordVersion, status: done ? 'todo' : 'done' }, done ? '改回没做完了' : '做完了')}
    >
      {done && <Check size={14} strokeWidth={3} />}
    </button>
  )
}

/** Saves a field when it is left, and keeps what was typed when the save is refused. */
function useFieldSave(saved: string, save: (text: string) => Promise<boolean>) {
  const [state, setState] = useState<SaveState>('idle')
  const timer = useRef<number>(undefined)
  /** What the server has or is being sent: the last text dispatched, else the saved one. */
  const sent = useRef(saved)
  const current = useRef(saved)
  const flying = useRef(0)
  const turn = useRef(0)
  useEffect(() => {
    current.current = saved
    if (!flying.current) sent.current = saved
  }, [saved])
  useEffect(() => () => window.clearTimeout(timer.current), [])
  const commit = async (text: string) => {
    if (text === sent.current) {
      // Typed back to what is saved: there is nothing left to warn about.
      if (!flying.current) setState((s) => (s === 'failed' ? 'idle' : s))
      return
    }
    window.clearTimeout(timer.current)
    const mine = ++turn.current
    sent.current = text
    flying.current++
    setState('saving')
    const ok = await save(text)
    flying.current--
    // An edit made while this one was on its way owns the state now.
    if (mine !== turn.current) return
    if (!ok) sent.current = current.current
    setState(ok ? 'saved' : 'failed')
    if (ok) timer.current = window.setTimeout(() => setState('idle'), 2500)
  }
  return { state, commit, reset: () => setState('idle') }
}

/** The field's box and a way to put text in it. It shows a change made elsewhere (the secretary, an undo, another window) unless it holds the user's own text. */
function useFollowSaved(saved: string, state: SaveState) {
  const box = useRef<HTMLTextAreaElement>(null)
  const put = (text: string) => {
    if (box.current) box.current.value = text
  }
  useEffect(() => {
    const field = box.current
    if (!field || field.value === saved) return
    if (document.activeElement === field || state === 'saving' || state === 'failed') return
    field.value = saved
  }, [saved, state])
  return [box, put] as const
}

/** Under a field whose save was refused: what is shown is the draft, with the way back. */
function Unsaved({ what, onRetry, onRevert }: { what: string; onRetry: () => void; onRevert: () => void }) {
  return (
    <p className="unsaved" role="alert">
      <span>{what}没保存上，上面是你刚写的。</span>
      <button type="button" className="act-btn" onClick={onRetry}>
        再存一次
      </button>
      <button type="button" className="act-btn" onClick={onRevert}>
        改回原来的
      </button>
    </p>
  )
}

export function Header({
  thing,
  dossier,
  onOpenDossier,
}: {
  thing: Thing
  dossier: TaskDossier | null
  onOpenDossier: () => void
}) {
  const { state, dispatch } = useStore()
  const { draft, prefill, registerSlash } = useShell()
  const project = state.projects.find((p) => p.id === thingProjectId(thing))
  const saved = thingTitle(thing)
  const notes = thing.kind === 'project' ? thing.item.goal : thing.kind === 'idea' ? thing.item.body : (thing.item.notes ?? '')
  const titleBase = useRef(thing.item.recordVersion)
  const noteBase = useRef(thing.item.recordVersion)
  const title = useFieldSave(saved, (text) => dispatch({ type: 'renameThing', id: thing.id, expectedItemVersion: titleBase.current, title: text }))
  const note = useFieldSave(notes, (text) =>
    thing.kind === 'project'
      ? dispatch({ type: 'updateProject', id: thing.id, expectedItemVersion: noteBase.current, patch: { goal: text } })
      : dispatch({ type: 'setNotes', id: thing.id, expectedItemVersion: noteBase.current, text }),
  )
  const [titleBox, putTitle] = useFollowSaved(saved, title.state)
  const [notesBox, putNotes] = useFollowSaved(notes, note.state)
  const navigate = useNavigate()
  const [deleting, setDeleting] = useState(false)
  const [editingRich, setEditingRich] = useState(false)
  const [richExpanded, setRichExpanded] = useState(false)
  const busy = title.state === 'saving' || note.state === 'saving'
  const done = title.state === 'saved' || note.state === 'saved'
  /** What each box held when the caret went in, to tell an edit from a visit. */
  const entered = useRef({ title: saved, notes })

  const showRichPreview = isRichNotes(notes) && !editingRich && note.state !== 'failed'

  // Auto-focus notes textarea when switching from rich preview into edit mode.
  useEffect(() => {
    if (editingRich && notesBox.current) {
      notesBox.current.focus()
      entered.current.notes = notesBox.current.value
    }
  }, [editingRich, notesBox])

  // Pressing "/" anywhere outside inputs jumps straight to this thing's bottom secretary.
  useLayoutEffect(() => registerSlash(() => prefill(thing.id, draft(thing.id))), [draft, prefill, registerSlash, thing.id])

  /** A title cannot be empty: leaving it blank puts the saved one back. */
  const commitTitle = () => {
    const text = titleBox.current?.value.trim()
    if (text === undefined) return
    if (!text) putTitle(saved)
    void title.commit(text || saved)
  }
  // Leaving a box nothing was typed in saves nothing: the screen may be behind a change made
  // elsewhere, and sending it would undo that change. A refused draft stays as it is.
  const leaveTitle = () => {
    if (titleBox.current?.value !== entered.current.title) return commitTitle()
    if (title.state !== 'failed') putTitle(saved)
  }
  const leaveNotes = () => {
    const text = notesBox.current?.value
    if (text === undefined) return
    if (text !== entered.current.notes) {
      entered.current.notes = text
      void note.commit(text)
      return
    }
    if (note.state !== 'failed') putNotes(notes)
  }

  return (
    <header className="thing-hero">
      <div className="head-row">
        <Link to={project ? `/t/${project.id}` : '/'} className="back">
          <ChevronLeft size={16} />
          {project ? project.name : '大厅'}
        </Link>
        <div className="row" style={{ gap: 8 }}>
          <SaveMark state={busy ? 'saving' : done ? 'saved' : 'idle'} />
          <span className={`thing-kind-badge kind-${thing.kind}`}>
            {thing.kind === 'project' ? '项目' : thing.kind === 'idea' ? '想法' : '待办'}
          </span>
        </div>
      </div>
      <div className="title-row">
        {thing.kind === 'task' && <DoneCircle task={thing.item} />}
        <textarea
          ref={titleBox}
          key={`title-${thing.id}`}
          className={`doc-title editable${thing.kind === 'task' && thing.item.status === 'done' ? ' done' : ''}${title.state === 'failed' ? ' unsaved-field' : ''}`}
          rows={1}
          defaultValue={saved}
          aria-label="标题"
          title="点一下直接改，离开就保存"
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
              e.preventDefault()
              e.currentTarget.blur()
            }
          }}
          onFocus={(e) => { entered.current.title = e.target.value; titleBase.current = thing.item.recordVersion }}
          onBlur={leaveTitle}
        />
        {/* Only a pointer target that shows the title can be edited; the field itself is what keyboards and readers reach. */}
        <button type="button" className="edit-hint" tabIndex={-1} aria-hidden onClick={() => titleBox.current?.focus()}>
          <Pencil size={14} />
        </button>
        <button type="button" className="edit-hint thing-delete" aria-label={`删除：${saved}`} title="删除" onClick={() => setDeleting(true)}>
          <Trash2 size={14} />
        </button>
      </div>
      {deleting && (
        <ConfirmModal
          title={`删除「${saved}」？`}
          onClose={() => setDeleting(false)}
          onConfirm={async () => {
            if (await dispatch({ type: 'deleteThing', id: thing.id })) navigate('/')
            else setDeleting(false)
          }}
        >
          <p>它的子任务、文档、提醒和副手的工作记录会一起删掉，删了找不回来。不想做了但想留个记录的话，改成「已取消」就行。</p>
        </ConfirmModal>
      )}
      {title.state === 'failed' && (
        <Unsaved
          what="标题"
          onRetry={commitTitle}
          onRevert={() => {
            putTitle(saved)
            title.reset()
          }}
        />
      )}
      <InfoLine key={thing.kind} thing={thing} />
      <OriginLine dossier={dossier} onOpenDossier={onOpenDossier} />
      {showRichPreview ? (
        <div className={`thing-notes-rich${richExpanded ? ' expanded' : ''}`}>
          <div className="thing-notes-rich-body">
            <Markdown text={notes} />
          </div>
          <div className="thing-notes-rich-bar">
            <button type="button" className="thing-notes-toggle" onClick={() => setRichExpanded((v) => !v)}>
              {richExpanded ? (
                <>
                  <ChevronUp size={13} aria-hidden />
                  收起说明
                </>
              ) : (
                <>
                  <ChevronDown size={13} aria-hidden />
                  展开全部说明
                </>
              )}
            </button>
            <button type="button" className="thing-notes-edit-btn" onClick={() => setEditingRich(true)}>
              <Pencil size={12} aria-hidden />
              编辑原文
            </button>
          </div>
        </div>
      ) : (
        <>
          <textarea
            ref={notesBox}
            key={`notes-${thing.id}`}
            className={`notes editable${note.state === 'failed' ? ' unsaved-field' : ''}`}
            defaultValue={notes}
            placeholder={thing.kind === 'project' ? '这个项目想做成什么（点这里直接写）' : '加点说明（点这里直接写）'}
            aria-label="说明"
            title="点一下直接改，离开就保存"
            onFocus={(e) => { entered.current.notes = e.target.value; noteBase.current = thing.item.recordVersion }}
            onBlur={leaveNotes}
            onKeyDown={(e) => {
              if (e.key === 'Escape' && editingRich) {
                e.currentTarget.blur()
                setEditingRich(false)
              }
            }}
          />
          {editingRich && (
            <div className="thing-notes-done-bar">
              <button
                type="button"
                className="thing-notes-edit-btn"
                onClick={() => {
                  leaveNotes()
                  setEditingRich(false)
                }}
              >
                <Check size={12} aria-hidden />
                完成编辑并预览
              </button>
            </div>
          )}
        </>
      )}
      {note.state === 'failed' && (
        <Unsaved
          what="说明"
          onRetry={() => void note.commit(notesBox.current?.value ?? notes)}
          onRevert={() => {
            putNotes(notes)
            note.reset()
          }}
        />
      )}
    </header>
  )
}
