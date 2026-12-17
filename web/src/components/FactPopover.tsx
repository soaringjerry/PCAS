import { useEffect, useState, type ReactNode, type RefObject } from 'react'
import { createPortal } from 'react-dom'
import { Clock, Flame, Folder, MessageSquare, X } from 'lucide-react'
import type { ProjectStatus, TaskStatus } from '../domain/types'
import { isOpenTask, thingProjectId, type Thing } from '../domain/things'
import { useStore } from '../store/context'
import { useShell } from '../store/shell'
import { DateTimePicker, Popover, Select } from './controls'
import { useEscape } from './useEscape'

export type FactEditorKind = 'status' | 'due' | 'project' | 'urgent' | 'secretary' | 'more'

export interface ActiveFactEditor {
  kind: FactEditorKind
  title: string
  say?: string
  hint?: string
}

const TASK_STATUS_OPTIONS: { value: TaskStatus; label: string }[] = [
  { value: 'todo', label: '待办' },
  { value: 'doing', label: '进行中' },
  { value: 'waiting', label: '在等' },
  { value: 'done', label: '已完成' },
  { value: 'cancelled', label: '已取消' },
]

const PROJECT_STATUS_OPTIONS: { value: ProjectStatus; label: string }[] = [
  { value: 'active', label: '进行中' },
  { value: 'paused', label: '暂停' },
  { value: 'done', label: '已完成' },
]

function useIsNarrow(): boolean {
  const [narrow, setNarrow] = useState(() => window.matchMedia('(max-width: 640px)').matches)
  useEffect(() => {
    const mq = window.matchMedia('(max-width: 640px)')
    const onChange = () => setNarrow(mq.matches)
    mq.addEventListener('change', onChange)
    return () => mq.removeEventListener('change', onChange)
  }, [])
  return narrow
}

function BottomDrawer({ title, onClose, children }: { title: string; onClose: () => void; children: ReactNode }) {
  useEscape(onClose)
  return createPortal(
    <div className="fact-sheet-backdrop" onClick={onClose}>
      <div
        className="fact-sheet"
        role="dialog"
        aria-modal="true"
        aria-label={title}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="fact-sheet-head">
          <strong>{title}</strong>
          <button type="button" className="btn btn-quiet btn-icon btn-sm" aria-label="关闭" onClick={onClose}>
            <X size={15} />
          </button>
        </div>
        {children}
      </div>
    </div>,
    document.body,
  )
}

/**
 * Single authoritative property editor for /t/:id.
 * Renders an inline Popover on desktop and a bottom drawer on <=640px mobile,
 * giving instant direct controls with a quiet "或者跟秘书说 ›" fallback.
 */
export function FactPopover({
  thing,
  editor,
  anchor,
  onClose,
}: {
  thing: Thing
  editor: ActiveFactEditor
  anchor: RefObject<HTMLElement | null>
  onClose: () => void
}) {
  const { state, dispatchUndoable } = useStore()
  const { prefill } = useShell()
  const narrow = useIsNarrow()
  const [expectedItemVersion] = useState(thing.item.recordVersion)
  const [subKind, setSubKind] = useState<FactEditorKind>(editor.kind)

  const sayToSecretary = (sentence: string) => {
    onClose()
    prefill(thing.id, sentence)
  }

  const projectOptions = [
    { value: '', label: '未归入项目' },
    ...state.projects.map((p) => ({ value: p.id, label: p.name })),
  ]

  const renderBody = () => {
    if (subKind === 'status') {
      if (thing.kind === 'task') {
        const t = thing.item
        return (
          <div className="fact-pop-body">
            <div className="fact-pop-label">切换状态</div>
            <div className="rail-pills" role="group" aria-label="切换任务阶段">
              {TASK_STATUS_OPTIONS.map((opt) => {
                const on = t.status === opt.value
                return (
                  <button
                    key={opt.value}
                    type="button"
                    className={`rail-pill${on ? ` on tone-${opt.value}` : ''}`}
                    aria-pressed={on}
                    onClick={() => {
                      if (!on) {
                        void dispatchUndoable({ type: 'setTaskStatus', expectedItemVersion, id: t.id, status: opt.value }, `已改为「${opt.label}」`)
                      }
                      onClose()
                    }}
                  >
                    {opt.label}
                  </button>
                )
              })}
            </div>
            <button type="button" className="fact-pop-say" onClick={() => sayToSecretary(editor.say || '把状态改成：')}>
              <MessageSquare size={12} aria-hidden="true" />
              <span>或者跟秘书说 ›</span>
            </button>
          </div>
        )
      }
      if (thing.kind === 'project') {
        const p = thing.item
        return (
          <div className="fact-pop-body">
            <div className="fact-pop-label">切换项目阶段</div>
            <div className="rail-pills" role="group" aria-label="切换项目阶段">
              {PROJECT_STATUS_OPTIONS.map((opt) => {
                const on = p.status === opt.value
                return (
                  <button
                    key={opt.value}
                    type="button"
                    className={`rail-pill${on ? ` on tone-${opt.value}` : ''}`}
                    aria-pressed={on}
                    onClick={() => {
                      if (!on) {
                        void dispatchUndoable({ type: 'updateProject', expectedItemVersion, id: p.id, patch: { status: opt.value } }, `已改为「${opt.label}」`)
                      }
                      onClose()
                    }}
                  >
                    {opt.label}
                  </button>
                )
              })}
            </div>
            <button type="button" className="fact-pop-say" onClick={() => sayToSecretary(editor.say || '把这个项目的状态改成：')}>
              <MessageSquare size={12} aria-hidden="true" />
              <span>或者跟秘书说 ›</span>
            </button>
          </div>
        )
      }
    }

    if (subKind === 'due' && thing.kind === 'task') {
      const t = thing.item
      const open = isOpenTask(t)
      return (
        <div className="fact-pop-body">
          <div className="fact-pop-label">截止时间</div>
          <DateTimePicker
            label="设定到期时间"
            variant="field"
            placeholder="设定日期与时间"
            value={t.due}
            onChange={(due) => {
              void dispatchUndoable(
                { type: 'updateTask', expectedItemVersion, id: t.id, patch: { due: due ?? undefined }, summary: due ? '修改了截止时间' : '清除了截止时间' },
                due ? '已更新到期时间' : '已清除到期时间',
              )
              onClose()
            }}
          />
          {open && t.due && (
            <div className="rail-defer-row">
              <span className="rail-defer-hint">
                <Clock size={12} aria-hidden="true" />
                顺延
              </span>
              {[
                { days: 1, label: '+1 天' },
                { days: 3, label: '+3 天' },
                { days: 7, label: '+1 周' },
              ].map((d) => (
                <button
                  key={d.days}
                  type="button"
                  className="rail-micro-btn"
                  onClick={() => {
                    void dispatchUndoable({ type: 'deferTask', expectedItemVersion, id: t.id, days: d.days }, `已顺延 ${d.days} 天`)
                    onClose()
                  }}
                >
                  {d.label}
                </button>
              ))}
            </div>
          )}
          <button type="button" className="fact-pop-say" onClick={() => sayToSecretary(editor.say || '把截止时间改到：')}>
            <MessageSquare size={12} aria-hidden="true" />
            <span>或者跟秘书说 ›</span>
          </button>
        </div>
      )
    }

    if (subKind === 'project' && (thing.kind === 'task' || thing.kind === 'idea')) {
      const curProject = thingProjectId(thing) ?? ''
      return (
        <div className="fact-pop-body">
          <div className="fact-pop-label">归属项目</div>
          <Select
            label="归属位置"
            variant="field"
            icon={<Folder size={13} />}
            value={curProject}
            options={projectOptions}
            onChange={(projectId) => {
              void dispatchUndoable(
                { type: 'moveThing', expectedItemVersion, id: thing.id, projectId: projectId || undefined },
                projectId ? '已移入项目' : '已移出项目',
              )
              onClose()
            }}
          />
          <button type="button" className="fact-pop-say" onClick={() => sayToSecretary(editor.say || '把这件事挪到项目：')}>
            <MessageSquare size={12} aria-hidden="true" />
            <span>或者跟秘书说 ›</span>
          </button>
        </div>
      )
    }

    if (subKind === 'urgent' && thing.kind === 'task') {
      const t = thing.item
      return (
        <div className="fact-pop-body">
          <div className="fact-pop-label">紧急程度</div>
          <button
            type="button"
            className={`rail-toggle${t.urgent ? ' on' : ''}`}
            aria-pressed={Boolean(t.urgent)}
            onClick={() => {
              void dispatchUndoable(
                {
                  type: 'updateTask', expectedItemVersion,
                  id: t.id,
                  patch: { urgent: !t.urgent },
                  summary: t.urgent ? '取消了尽快标记' : '标为尽快处理',
                },
                t.urgent ? '已取消尽快' : '已标为尽快',
              )
              onClose()
            }}
          >
            <Flame size={14} aria-hidden="true" />
            {t.urgent ? '取消「尽快」标记' : '标为「尽快」处理'}
          </button>
          <button type="button" className="fact-pop-say" onClick={() => sayToSecretary(t.urgent ? '这件事不急了' : '这件事要尽快')}>
            <MessageSquare size={12} aria-hidden="true" />
            <span>或者跟秘书说 ›</span>
          </button>
        </div>
      )
    }

    if (subKind === 'more' && thing.kind === 'task') {
      const t = thing.item
      const hasRemind = Boolean(t.triggers.find((tr) => tr.id === 'due-reminder' && tr.active && tr.nextAt))
      return (
        <div className="fact-pop-body">
          <div className="fact-pop-label">补充设置</div>
          <div className="fact-more-list">
            {!t.due && (
              <button type="button" className="fact-more-item" onClick={() => setSubKind('due')}>
                定个截止时间
              </button>
            )}
            {!hasRemind && state.settings.followUps && (
              <button type="button" className="fact-more-item" onClick={() => sayToSecretary('到这个时间提醒我：')}>
                加个提醒（跟秘书说）
              </button>
            )}
            {!t.projectId && state.projects.length > 0 && (
              <button type="button" className="fact-more-item" onClick={() => setSubKind('project')}>
                归到项目
              </button>
            )}
            {!t.urgent && (
              <button
                type="button"
                className="fact-more-item"
                onClick={() => {
                  void dispatchUndoable(
                    { type: 'updateTask', expectedItemVersion, id: t.id, patch: { urgent: true }, summary: '标为尽快处理' },
                    '已标为尽快',
                  )
                  onClose()
                }}
              >
                标成尽快
              </button>
            )}
          </div>
        </div>
      )
    }

    // Secretary-only property (e.g. effort estimate or reminder adjustment)
    return (
      <div className="fact-pop-body">
        <div className="fact-pop-label">{editor.title}</div>
        <p className="small muted" style={{ margin: 0 }}>
          {editor.hint || '这项由秘书结合当前排期与提醒规则帮你更新。'}
        </p>
        {editor.say && (
          <button type="button" className="btn btn-primary btn-sm" onClick={() => sayToSecretary(editor.say!)}>
            <MessageSquare size={13} aria-hidden="true" />
            跟秘书说 ›
          </button>
        )}
      </div>
    )
  }

  if (narrow) {
    return (
      <BottomDrawer title={editor.title} onClose={onClose}>
        {renderBody()}
      </BottomDrawer>
    )
  }

  return (
    <Popover anchor={anchor} onClose={onClose} className="fact-popover">
      {renderBody()}
    </Popover>
  )
}
