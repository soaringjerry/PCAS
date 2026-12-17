import { VersionHistoryButton } from './VersionHistorySheet'
import { useState, type ReactNode } from 'react'
import { CalendarClock, ChevronDown, ChevronRight, CircleAlert, CircleHelp, Repeat, RotateCw, Sparkles } from 'lucide-react'
import { deadlineGroups, deadlineKindLabel, groupDeadlines, handoverSections, type DeadlineGroup } from '../domain/now'
import type { Deadline, Handover } from '../domain/status'
import { formatDateTime } from '../domain/time'
import { useStore } from '../store/context'
import { useDeadlines, useHandover, usePersona, type Read } from '../store/now'
import { SideSheet } from './Overlay'
import { PersonaPanel, type PersonaLinks } from './PersonaPanel'
import { Button, Seg, Spinner } from './ui'

/** Parts of the note shown before 「看全文」; the rest is one click away and counted on the button. */
const PARTS_SHOWN = 2
/** Dates shown in each part before 「还有 N 条」. */
const DATES_SHOWN = 5

function HandoverNote({ handover, retry }: { handover: Handover; retry: () => void }) {
  const timeZone = useStore().state.settings.timezone ?? 'UTC'
  const [all, setAll] = useState(false)
  const sections = handoverSections(handover.body)
  const written = handover.builtAt ? formatDateTime(handover.builtAt, timeZone) : ''
  return (
    <section className="now-block" aria-labelledby="now-handover">
      <div className="now-block-head">
        <h3 id="now-handover">交接说明</h3>
        <VersionHistoryButton kind="global_handover" id="self" onChanged={retry} />
        {sections.length > 0 && (
          <span className="now-written">
            {handover.stale ? '正在更新，下面是上一份' : ''}
            {handover.stale && written ? '，' : ''}
            {written && `写于 ${written}`}
          </span>
        )}
      </div>
      {sections.length === 0 ? (
        <p className="now-none">还没有交接说明。</p>
      ) : (
        <>
          <div className="now-handover">
            {(all ? sections : sections.slice(0, PARTS_SHOWN)).map((s, i) => (
              <div key={i} className="now-part">
                {s.title && <h4>{s.title}</h4>}
                {s.text && <p>{s.text}</p>}
              </div>
            ))}
          </div>
          {sections.length > PARTS_SHOWN && (
            <button type="button" className="link-btn now-more" aria-expanded={all} onClick={() => setAll((v) => !v)}>
              {all ? '收起' : `看全文（还有 ${sections.length - PARTS_SHOWN} 节）`}
            </button>
          )}
        </>
      )}
    </section>
  )
}

const groupIcon: Record<DeadlineGroup, ReactNode> = {
  upcoming: <CalendarClock size={13} />,
  overdue: <CalendarClock size={13} />,
  recurring: <Repeat size={13} />,
  unclear: <CircleHelp size={13} />,
}

function DateGroup({ group, label, items, onOpen }: { group: DeadlineGroup; label: string; items: Deadline[]; onOpen: (memoryId: string) => void }) {
  const timeZone = useStore().state.settings.timezone ?? 'UTC'
  const [all, setAll] = useState(false)
  const shown = all ? items : items.slice(0, DATES_SHOWN)
  return (
    <div className={`now-dates now-dates-${group}`} role="group" aria-label={label}>
      <h4>
        {label}
        <span className="n">{items.length}</span>
      </h4>
      <ul>
        {shown.map((d) => (
          <li key={d.id}>
            <button type="button" onClick={() => onOpen(d.memoryId)}>
              <span className="now-when">
                {groupIcon[group]}
                <span className="now-when-text">
                  {group === 'recurring' ? d.recurrence || '周期没说清' : group === 'unclear' || !d.at ? '日期没说清' : formatDateTime(d.at, timeZone)}
                </span>
              </span>
              <span className="now-what">
                {d.title}
                {d.timeNote && <span className="now-note">{d.timeNote}</span>}
                {group === 'unclear' && d.originalText && <span className="now-said">原话：{d.originalText}</span>}
              </span>
              {d.kind !== 'recurring' && <span className="now-kind">{deadlineKindLabel[d.kind]}</span>}
            </button>
          </li>
        ))}
      </ul>
      {items.length > DATES_SHOWN && (
        <button type="button" className="link-btn now-more" aria-expanded={all} onClick={() => setAll((v) => !v)}>
          {all ? '收起' : `还有 ${items.length - DATES_SHOWN} 条`}
        </button>
      )}
    </div>
  )
}

function Dates({ items, onOpen }: { items: Deadline[]; onOpen: (memoryId: string) => void }) {
  const groups = groupDeadlines(items)
  return (
    <section className="now-block" aria-labelledby="now-deadlines">
      <div className="now-block-head">
        <h3 id="now-deadlines">期限和固定安排</h3>
      </div>
      {items.length === 0 ? (
        <p className="now-none">没有记下期限或固定安排。</p>
      ) : (
        deadlineGroups.map(({ group, label }) => groups[group].length > 0 && <DateGroup key={group} group={group} label={label} items={groups[group]} onOpen={onOpen} />)
      )}
    </section>
  )
}

/** One part of the panel once it has been read; until then, that it is being read or why it could not be. */
function Part<T>({ read, what, children }: { read: Read<T>; what: string; children: (value: T) => ReactNode }) {
  if (read.value !== undefined) return children(read.value)
  if (read.phase === 'loading') {
    return (
      <div className="mem-state" role="status">
        <Spinner />
        正在读取{what}…
      </div>
    )
  }
  return (
    <div className="mem-state failed" role="alert">
      <CircleAlert size={15} />
      <span>{what}没读出来：{read.problem}</span>
      <Button size="sm" icon={<RotateCw size={13} />} onClick={read.retry}>
        重试
      </Button>
    </div>
  )
}

/**
 * Full schedule & global handover SideSheet opened from Home ("全部日程与交接 ›"),
 * replacing the inline NowPanel that previously sat atop the Knowledge Library.
 */
export function NowSheet({ onOpen, onClose }: { onOpen: (memoryId: string) => void; onClose: () => void }) {
  return (
    <SideSheet
      title="全部日程与交接"
      top={<span className="tiny muted">全局交接说明、全部期限、周期习惯与待澄清日期</span>}
      onClose={onClose}
    >
      <NowBody onOpen={onOpen} />
    </SideSheet>
  )
}

/** Mounted only while the sheet is open, so closed state reads nothing. */
function NowBody({ onOpen }: { onOpen: (memoryId: string) => void }) {
  const handover = useHandover()
  const deadlines = useDeadlines()
  return (
    <div className="now-body">
      <Part read={handover} what="交接说明">{(value) => <HandoverNote handover={value} retry={handover.retry} />}</Part>
      <Part read={deadlines} what="期限和固定安排">{(items) => <Dates items={items} onOpen={onOpen} />}</Part>
    </div>
  )
}

type ProfileTab = 'persona' | 'handover'

/** Only the current-memory tab needs the owner persona. */
export function HandoverSummaryCard({ onOpenSchedule, ...links }: PersonaLinks & { onOpenSchedule?: () => void }) {
  const timeZone = useStore().state.settings.timezone ?? 'UTC'
  const handover = useHandover()
  const persona = usePersona()
  const [selection, setSelection] = useState<ProfileTab>()
  const [collapsed, setCollapsed] = useState(false)
  const [expandedAll, setExpandedAll] = useState(false)

  const sections = handoverSections(handover.value?.body ?? '')
  const view = persona.value
  if (!sections.length && !view?.ready && !view?.stats.totalCount) return null

  // Follow independent reads until the owner explicitly selects a view.
  const hasMirror = view?.ready && view.mirror
  const active = selection ?? (hasMirror || !sections.length ? 'persona' : 'handover')
  const written = handover.value?.builtAt ? formatDateTime(handover.value.builtAt, timeZone) : ''
  const shown = expandedAll ? sections : sections.slice(0, PARTS_SHOWN)

  return (
    <section className="sheet lib-handover-card" aria-labelledby="lib-handover-title">
      <div className="lib-handover-head">
        <div className="lib-handover-title-row">
          <Sparkles size={15} className="lib-handover-icon" aria-hidden="true" />
          <h2 id="lib-handover-title">我的记忆总结</h2>
          {persona.phase === 'ready' && !collapsed && (
            <Seg<ProfileTab> label="记忆总结视图" value={active} onChange={setSelection} items={[
              { value: 'persona', label: '深层画像' },
              { value: 'handover', label: '交接底本' },
            ]} />
          )}
        </div>
        <div className="lib-handover-actions">
          {active === 'handover' && <VersionHistoryButton kind="global_handover" id="self" onChanged={handover.retry} />}
          {active === 'handover' && written && (
            <span className="now-written">
              {handover.value?.stale ? '正在更新，下面是上一份，' : ''}
              写于 {written}
            </span>
          )}
          {onOpenSchedule && (
            <button type="button" className="link-btn tiny" onClick={onOpenSchedule}>
              全部日程与交接 ›
            </button>
          )}
          <button
            type="button"
            className="link-btn tiny"
            aria-expanded={!collapsed}
            onClick={() => setCollapsed((v) => !v)}
          >
            {collapsed ? <><ChevronRight size={13} /> 展开</> : <><ChevronDown size={13} /> 收起</>}
          </button>
        </div>
      </div>
      {!collapsed && active === 'persona' && view && (
        <PersonaPanel key={view.builtAt} view={view} timeZone={timeZone} refresh={persona.refresh} refreshing={persona.refreshing} {...links} />
      )}
      {!collapsed && active === 'handover' && (
        <div className="lib-handover-body">
          {sections.length === 0 && <Part read={handover} what="交接说明">{() => <p className="now-none">还没有交接说明。</p>}</Part>}
          <div className="now-handover">
            {shown.map((s, i) => (
              <div key={i} className="now-part">
                {s.title && <h4>{s.title}</h4>}
                {s.text && <p>{s.text}</p>}
              </div>
            ))}
          </div>
          {sections.length > PARTS_SHOWN && (
            <button
              type="button"
              className="link-btn now-more"
              aria-expanded={expandedAll}
              onClick={() => setExpandedAll((v) => !v)}
            >
              {expandedAll ? '收起其余章节' : `看全文（还有 ${sections.length - PARTS_SHOWN} 节）`}
            </button>
          )}
        </div>
      )}
    </section>
  )
}
