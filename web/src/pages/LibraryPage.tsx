import { RecallSheet } from '../components/RecallSheet'
import { SourceSheet } from '../components/SourceSheet'
import { KnowledgeRepoView, type KnowledgeTreeEntry } from '../components/KnowledgeRepoView'
import { GlobalKnowledgeGraph } from '../components/GlobalKnowledgeGraph'
import { api, downloadExport } from '../store/api'
import { useCallback, useEffect, useRef, useState } from 'react'
import { Link, Navigate, useSearchParams } from 'react-router'
import { ChevronRight, CircleAlert, Download, History, Info, RotateCw, Search, Trash2, Upload } from 'lucide-react'
import { Checkbox, Chip } from '../components/controls'
import { EventTime, Fade, FromLine, Groups, Mentions, ProjectLink, SaidAt, TrustMark, TrustTag } from '../components/Marks'
import { ConfirmModal, SideSheet } from '../components/Overlay'
import { NowPanel } from '../components/NowPanel'
import { UnsureSheet } from '../components/UnsureSheet'
import { Button, Empty, Seg, Sheet, Spinner, Switch, Tag } from '../components/ui'
import { memoryCategoryLabel, memoryKindLabel, memoryTrustLabel, trustOf, sampleStateLabel, sourceStatusLabel } from '../domain/labels'
import { formatAgo, formatShortWhen } from '../domain/time'
import type { Memory, MemoryFacet, MemoryGroup, MemoryGroupEntry, MemoryKind, MemoryMention, MemoryTrust, Source, TrainingSample } from '../domain/types'
import { useStore } from '../store/context'
import { type MemoryList, useMemory, useMemoryFacets, useMemoryGroups, useMemoryList, useMergedInto, useRequirements, useWholeGroups } from '../store/memories'
import { useToast } from '../store/toast'

type Tab = 'graph' | 'repo' | 'memory' | 'sources' | 'training'

const actor = { user: '你', ai: 'AI', import: '导入', system: '系统' } as const

const hasEventTime = (m: Memory) => Boolean(m.eventFrom && m.eventPrecision && m.eventPrecision !== 'unknown')
/** What a memory is, once it has been sorted; nothing before that. */
const categoryOf = (m: Memory) => (m.category && m.category !== 'unknown' ? memoryCategoryLabel[m.category] : undefined)

export function MemorySheet({ memory, entity, group, onClose, onPick, onPickGroup, onDeleted, onOpen, onRestored, showMerged = false }: {
  memory: Memory
  /** The person or place the list is narrowed to, if any. */
  entity: string
  /** The group the list is narrowed to, if any. */
  group: string
  onClose: () => void
  onPick: (mention: MemoryMention) => void
  onPickGroup: (group: MemoryGroup) => void
  onDeleted: () => void
  /** Opens another memory in this one's place: the one that replaced it, say. */
  onOpen?: (id: string) => void
  /** After this memory, or one merged into it, was brought back. */
  onRestored?: (id: string) => void
  /** Start at the memories merged into this one. */
  showMerged?: boolean
}) {
  const { state, dispatch } = useStore()
  const toast = useToast()
  const [text, setText] = useState(memory.text)
  const [reason, setReason] = useState('')
  const [deleting, setDeleting] = useState(false)
  const [includeSources, setIncludeSources] = useState(false)
  const runs = state.runs.filter((r) => r.contextMemoryIds.includes(memory.id))
  const samples = state.samples.filter((s) => s.origin.memoryId === memory.id)
  const changed = text.trim() !== memory.text
  const mentions = memory.mentions ?? []
  const people = mentions.filter((m) => m.role === 'person')
  const places = mentions.filter((m) => m.role === 'place')
  const others = mentions.filter((m) => m.role !== 'person' && m.role !== 'place')
  const groups = memory.groups ?? []
  const category = categoryOf(memory)

  return (
    <SideSheet
      title={category ?? memoryKindLabel[memory.kind]}
      onClose={onClose}
      top={
        <>
          <TrustMark memory={memory} />
          {memory.epistemic === 'confirmed' && <Tag tone="success">已确认</Tag>}
          <ProjectLink id={memory.projectId} />
        </>
      }
    >
      <div className="stack">
        {memory.retired && (
          <div className="mem-retired">
            <RetiredNote memory={memory} onOpen={onOpen} />
            <RestoreButton id={memory.id} onRestored={onRestored} />
          </div>
        )}
        <div className="stack-sm">
          <textarea className="textarea" style={{ minHeight: 84 }} value={text} onChange={(e) => setText(e.target.value)} aria-label="内容" />
          {memory.contextDependent && <p className="callout">这条记忆含有指代，请在「从哪来的」里查看当时对话，核对对象和限定。</p>}
          {changed && (
            <input className="input" value={reason} onChange={(e) => setReason(e.target.value)} placeholder="为什么改？（会记成一次纠正）" />
          )}
          <div className="row">
            <Button
              size="sm"
              variant="primary"
              disabled={!changed || !text.trim()}
              onClick={async () => {
                if (!(await dispatch({ type: 'editMemory', id: memory.id, text: text.trim(), reason: reason.trim() }))) return
                setReason('')
                toast.show('改好了，旧版本也留着')
              }}
            >
              存为新版本
            </Button>
            {memory.epistemic !== 'confirmed' && !changed && (
              <Button size="sm" onClick={() => dispatch({ type: 'confirmMemory', id: memory.id })}>
                没错
              </Button>
            )}
          </div>
          <div className="row small muted">
            <Fade value={memory.exposure} />
            <Button size="sm" variant="quiet" onClick={() => dispatch({ type: 'pinMemory', id: memory.id })}>{memory.pinned ? '取消固定保留' : '固定保留'}</Button>
            <span>{memory.exposure < 0.4 ? '很久没用到，已经变淡，但还在' : `最近用到：${formatAgo(memory.lastUsedAt, state.settings.timezone ?? 'UTC')}`}</span>
          </div>
        </div>

        {(hasEventTime(memory) || memory.expressedAt || mentions.length > 0 || groups.length > 0) && (
          <dl className="mem-facts">
            {groups.length > 0 && (
              <div>
                <dt>分组</dt>
                <dd className="mem-marks"><Groups groups={groups} active={group} onPick={onPickGroup} /></dd>
              </div>
            )}
            {hasEventTime(memory) && (
              <div>
                <dt>说的是哪天的事</dt>
                <dd><EventTime bare from={memory.eventFrom} to={memory.eventTo} precision={memory.eventPrecision} /></dd>
              </div>
            )}
            {memory.expressedAt && (
              <div>
                <dt>什么时候说的</dt>
                <dd><SaidAt full at={memory.expressedAt} /></dd>
              </div>
            )}
            {people.length > 0 && (
              <div>
                <dt>提到的人</dt>
                <dd className="mem-marks"><Mentions mentions={people} active={entity} onPick={onPick} /></dd>
              </div>
            )}
            {places.length > 0 && (
              <div>
                <dt>地点</dt>
                <dd className="mem-marks"><Mentions mentions={places} active={entity} onPick={onPick} /></dd>
              </div>
            )}
            {others.length > 0 && (
              <div>
                <dt>还提到</dt>
                <dd className="mem-marks"><Mentions mentions={others} active={entity} onPick={onPick} /></dd>
              </div>
            )}
          </dl>
        )}

        <div className="stack-sm">
          <h3 className="sheet-subtitle">谁能看到</h3>
          <div className="row" style={{ gap: 6 }}>
            {state.agents.map((agent) => {
              const on = memory.visibleTo.includes(agent.id)
              return (
                <Chip
                  key={agent.id}
                  on={on}
                  onToggle={() =>
                    dispatch({
                      type: 'setMemoryVisibility',
                      id: memory.id,
                      agentIds: on ? memory.visibleTo.filter((a) => a !== agent.id) : [...memory.visibleTo, agent.id],
                    })
                  }
                >
                  {agent.name}
                </Chip>
              )
            })}
          </div>
        </div>

        <div className="stack-sm">
          <h3 className="sheet-subtitle">改过的版本</h3>
          <ol className="timeline">
            {memory.versions.map((v, i) => (
              <li key={`${v.at}-${i}`}>
                <span className={`tl-dot${i === memory.versions.length - 1 ? ' done' : ''}`}>{i + 1}</span>
                <div>
                  <div className={i === memory.versions.length - 1 ? 'ink' : 'faint'} style={i === memory.versions.length - 1 ? undefined : { textDecoration: 'line-through' }}>
                    {v.text}
                  </div>
                  <div className="tl-when">
                    {actor[v.by]} · {formatAgo(v.at, state.settings.timezone ?? 'UTC')}
                    {v.reason && ` · “${v.reason}”`}
                  </div>
                </div>
              </li>
            ))}
          </ol>
        </div>

        {(memory.mergedFrom ?? 0) > 0 && <MergedInto memory={memory} focus={showMerged} onRestored={onRestored} />}

        {memory.sources.length > 0 && (
          <div className="stack-sm">
            <h3 className="sheet-subtitle">从哪来的</h3>
            {memory.sources.map((s, i) => (
              <FromLine key={i} source={s} />
            ))}
          </div>
        )}

        <div className="stack-sm">
          <p className="small muted">
            AI 用过它 {runs.length} 次，{samples.length} 条训练样本来自它。
          </p>
          <div>
            <Button size="sm" variant="danger" icon={<Trash2 size={14} />} onClick={() => setDeleting(true)}>
              删掉这条
            </Button>
          </div>
        </div>
      </div>

      {deleting && (
        <ConfirmModal
          title="删掉这条记忆？"
          onClose={() => setDeleting(false)}
          onConfirm={async () => {
            if (!(await dispatch({ type: 'deleteMemory', id: memory.id, includeSources }))) return
            onDeleted()
            onClose()
            toast.show('删掉了')
          }}
        >
          <p className="muted">删除这条结构化记忆及其派生内容。保留的原文仍可被检索。</p>
          <Checkbox checked={includeSources} onChange={(e) => setIncludeSources(e.target.checked)}>
            同时删除来源原文及从这些来源提取的其他记忆
          </Checkbox>
          {(runs.length > 0 || samples.length > 0) && (
            <p className="small muted">
              {runs.length > 0 && `${runs.length} 次相关 AI 结果及由其采纳的副本会删除。`}
              {samples.length > 0 && `${samples.length} 条由它来的训练样本会删除。`}
            </p>
          )}
        </ConfirmModal>
      )}
    </SideSheet>
  )
}

/** Brings a replaced or merged memory back among the current ones; the toast can take that back. */
function RestoreButton({ id, onRestored }: { id: string; onRestored?: (id: string) => void }) {
  const { dispatchUndoable } = useStore()
  const [busy, setBusy] = useState(false)
  return (
    <Button
      size="sm"
      disabled={busy}
      onClick={async (e) => {
        e.stopPropagation()
        setBusy(true)
        const ok = await dispatchUndoable({ type: 'restoreMemory', id }, '恢复了，它回到现在的记忆里')
        setBusy(false)
        if (ok) onRestored?.(id)
      }}
    >
      恢复
    </Button>
  )
}

/** Which memory took this one's place, or took it in. */
function RetiredNote({ memory, onOpen }: { memory: Memory; onOpen?: (id: string) => void }) {
  const by = useMemory(memory.retiredBy ?? null)
  return (
    <p className="mem-retired-by">
      <span>{memory.retired === 'duplicate' ? '和这条说的是一回事，已经并进去：' : '被后来的这条替代：'}</span>
      {by.memory ? (
        onOpen ? (
          <button type="button" className="link-btn" onClick={(e) => { e.stopPropagation(); onOpen(by.memory!.id) }}>{by.memory.text}</button>
        ) : (
          <span className="ink">{by.memory.text}</span>
        )
      ) : (
        <span className="muted">{by.phase === 'loading' ? '读取中…' : by.phase === 'failed' ? `没读出来（${by.problem}）` : '那条已经不在了'}</span>
      )}
    </p>
  )
}

/** The memories that were merged into this one, each with what was originally said. */
function MergedInto({ memory, focus, onRestored }: { memory: Memory; focus: boolean; onRestored?: (id: string) => void }) {
  const merged = useMergedInto(memory.id)
  const top = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (focus) top.current?.scrollIntoView({ block: 'start' })
  }, [focus])
  return (
    <div className="stack-sm" ref={top} role="group" aria-label={`合并了 ${memory.mergedFrom} 条`}>
      <h3 className="sheet-subtitle">合并了 {memory.mergedFrom} 条</h3>
      <p className="small muted">这几条和它说的是一回事，所以只留了这一条。并错了的可以恢复。</p>
      {merged.phase === 'loading' && <p className="row muted"><Spinner />读取中…</p>}
      {merged.phase === 'failed' && (
        <p className="form-error" role="alert">
          <CircleAlert size={14} />并进来的那几条没读出来：{merged.problem}{' '}
          <button type="button" className="link-btn" onClick={merged.retry}>再读一次</button>
        </p>
      )}
      {merged.phase === 'ready' && merged.items.length === 0 && <p className="small muted">并进来的那几条已经不在了。</p>}
      <ul className="mem-merged">
        {merged.items.map((m) => (
          <li key={m.id}>
            <div className="mem-merged-head">
              <span className="ink">{m.text}</span>
              <RestoreButton id={m.id} onRestored={onRestored} />
            </div>
            {m.sources.map((s, i) => (
              <FromLine key={i} source={s} />
            ))}
          </li>
        ))}
      </ul>
    </div>
  )
}

const natures = Object.keys(memoryKindLabel) as MemoryKind[]
const trusts = (Object.keys(memoryTrustLabel) as MemoryTrust[]).map((value) => ({ value, label: memoryTrustLabel[value] }))
/** The rows of the directory, in the order they are offered. */
const groupRows: { kind: MemoryGroupEntry['kind']; label: string }[] = [
  { kind: 'self', label: '你本人' },
  { kind: 'person', label: '人' },
  { kind: 'project', label: '项目' },
  { kind: 'topic', label: '主题' },
  { kind: 'area', label: '领域' },
]

/** What the narrowed list holds, said by the person or place and the group it is narrowed to. */
function summaryOf(entityName: string, groupName: string): string {
  if (entityName && groupName) return `「${groupName}」下面提到「${entityName}」的记忆`
  if (entityName) return `提到「${entityName}」的记忆`
  if (groupName) return `「${groupName}」下面的记忆`
  return '符合的记忆'
}

/** How many of one row (people, places, or one kind of group) are offered before 「更多」. */
const FACETS_SHOWN = 6

interface FacetEntry {
  /** What the list is narrowed by when this one is picked. */
  id: string
  name: string
  /** Left out where the server does not count. */
  count?: number
}

/**
 * One row of things to narrow the list by: one kind of group from the
 * directory, or the places memories mention. While a name is being searched for,
 * every match is shown; otherwise the first few and the one in use.
 */
function FacetRow({ label, entries, active, find, onPick }: { label: string; entries: FacetEntry[]; active: string[]; find: string; onPick: (id: string) => void }) {
  const [all, setAll] = useState(false)
  const matching = find ? entries.filter((e) => e.name.toLowerCase().includes(find)) : entries
  if (!matching.length) return null
  // The ones in use stay in sight even when they are far down the list.
  const shown = all || find ? matching : matching.filter((e, i) => i < FACETS_SHOWN || active.includes(e.id))
  return (
    <div className="mem-facet" role="group" aria-label={label}>
      <span className="mem-facet-label">{label}</span>
      <div className="mem-facet-chips">
        {shown.map((e) => (
          <button
            key={e.id}
            type="button"
            className={`chip chip-toggle${active.includes(e.id) ? ' on' : ''}`}
            aria-pressed={active.includes(e.id)}
            onClick={() => onPick(e.id)}
          >
            <span className="mem-facet-name">{e.name}</span>
            {e.count !== undefined && <span className="n">{e.count}</span>}
          </button>
        ))}
        {!find && matching.length > FACETS_SHOWN && (
          <button type="button" className="link-btn mem-facet-more" onClick={() => setAll((v) => !v)}>
            {all ? '收起' : `更多 ${matching.length - shown.length}`}
          </button>
        )}
      </div>
    </div>
  )
}

const facetEntries = (facets: MemoryFacet[]): FacetEntry[] => facets.map((f) => ({ id: f.entityId, name: f.name, count: f.count }))
const groupEntries = (groups: MemoryGroupEntry[]): FacetEntry[] => groups.map((g) => ({ id: g.key, name: g.name, count: g.count }))

function MemoryTab() {
  const [params, setParams] = useSearchParams()
  // The filters live in the address, so a reload or the back button keeps them.
  const q = params.get('q') ?? ''
  const entity = params.get('entity') ?? ''
  const group = params.get('group') ?? ''
  const nature = natures.find((n) => n === params.get('nature')) ?? ''
  const trust = trusts.find((t) => t.value === params.get('trust'))?.value ?? ''
  // The memories that were replaced or merged away are a view of their own.
  const retired = params.get('retired') === '1'
  // Groups from the directory, by key: the memories under every one of them.
  const within = params.getAll('in')
  const inGroups = within.length > 0 && !retired
  const openId = params.get('m')
  const change = (patch: Record<string, string | null>, replace = false) =>
    setParams((current) => {
      const next = new URLSearchParams(current)
      for (const [name, value] of Object.entries(patch)) {
        if (value) next.set(name, value)
        else next.delete(name)
      }
      return next
    }, { replace })

  const [typed, setTyped] = useState({ text: q, from: q })
  // Back and forward change the address without going through the input.
  if (typed.from !== q) setTyped({ text: q, from: q })
  const searchRef = useRef<HTMLInputElement>(null)
  const typing = useRef<number | undefined>(undefined)
  useEffect(() => () => window.clearTimeout(typing.current), [])

  // Pressing "/" outside inputs focuses the memory search box immediately.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== '/' || e.metaKey || e.ctrlKey || e.altKey) return
      const el = e.target as HTMLElement | null
      if (!el || ['INPUT', 'TEXTAREA', 'SELECT'].includes(el.tagName) || el.isContentEditable) return
      e.preventDefault()
      searchRef.current?.focus()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])
  const type = (text: string) => {
    setTyped((t) => ({ ...t, text }))
    window.clearTimeout(typing.current)
    typing.current = window.setTimeout(() => {
      setTyped({ text, from: text.trim() })
      change({ q: text.trim() }, true)
    }, 250)
  }

  // The server lists one group and takes nothing else with it. One group and
  // no other filter is read a page at a time; anything more is worked out
  // here, over everything under the groups.
  const narrowedHere = inGroups && (within.length > 1 || Boolean(q || entity || nature || trust))
  const paged = useMemoryList(retired
    ? { q, entity: '', group: '', nature: '', within: '', epistemic: '', trust: '', retired: '1' }
    : inGroups
      ? { q: '', entity: '', group: '', nature: '', within: within[0], epistemic: '', trust: '', retired: '' }
      : { q, entity, group, nature, within: '', epistemic: '', trust, retired: '' }, !narrowedHere)
  const whole = useWholeGroups(within, narrowedHere)
  const words = q.toLowerCase()
  const narrowed = narrowedHere
    ? whole.items.filter((m) =>
      (!words || m.text.toLowerCase().includes(words))
      && (!nature || m.kind === nature)
      && (!trust || trustOf(m) === trust)
      && (!entity || (m.mentions ?? []).some((x) => x.entityId === entity)))
    : []
  const list: MemoryList = narrowedHere
    ? { phase: whole.phase, problem: whole.problem, items: narrowed, total: narrowed.length, hasMore: false, more: 'idle', moreProblem: '', loadMore: () => undefined, retry: whole.retry, remove: () => undefined }
    : paged
  const directory = useMemoryGroups()
  const { facets, problem: facetsProblem, retry: retryFacets } = useMemoryFacets()
  const opened = useMemory(openId, list.items.find((m) => m.id === openId))
  const [recalling, setRecalling] = useState(false)
  const { organize } = useStore().state
  const filtered = retired ? Boolean(q) : Boolean(inGroups || q || entity || group || nature || trust)
  const setWithin = (keys: string[], patch: Record<string, null> = {}) =>
    setParams((now) => {
      const next = new URLSearchParams(now)
      next.delete('in')
      for (const key of keys) next.append('in', key)
      for (const name of ['m', 'group', ...Object.keys(patch)]) next.delete(name)
      return next
    })
  const clearAll = () => { window.clearTimeout(typing.current); setWithin([], { q: null, entity: null, nature: null, trust: null }) }
  const pick = (entityId: string) => change({ entity: entityId === entity ? null : entityId, m: null })
  const pickGroup = (entityId: string) => change({ in: null, group: entityId === group ? null : entityId, m: null })
  const pickWithin = (key: string) => setWithin(within.includes(key) ? within.filter((k) => k !== key) : [...within, key])
  const listed = directory.groups ?? []
  // In the order they were picked.
  const current = [...new Set(within)].flatMap((key) => listed.find((g) => g.key === key) ?? [])
  // The address names a group the directory does not have: it is gone, or it never was one.
  const gone = inGroups && Boolean(directory.groups) && current.length < new Set(within).size
  /** The directory's entry for a group or person named on a memory, when exactly one has that kind and name. */
  const entryFor = (kind: MemoryGroupEntry['kind'], name: string) => {
    const same = listed.filter((g) => g.kind === kind && g.name === name)
    return same.length === 1 ? same[0] : undefined
  }
  const pickNamedGroup = (g: MemoryGroup) => {
    const entry = entryFor(g.type, g.name)
    if (entry) pickWithin(entry.key)
    else pickGroup(g.entityId)
  }
  const pickMention = (mention: MemoryMention) => {
    const entry = mention.role === 'person' ? entryFor('person', mention.name) : undefined
    if (entry) pickWithin(entry.key)
    else pick(mention.entityId)
  }
  const onMemory = { groups: current.filter((g) => g.kind !== 'person' && g.kind !== 'self').map((g) => g.name), people: current.filter((g) => g.kind === 'person').map((g) => g.name) }
  const requirements = useRequirements(current.some((g) => g.kind === 'self'))
  const groups = facets?.groups ?? []
  const places = facets?.places ?? []
  // Looks only at the names on offer, to find one among hundreds; it decides nothing about what a memory means.
  const [named, setNamed] = useState('')
  const find = named.trim().toLowerCase()
  const offered = [...listed, ...places]
  const noneNamed = Boolean(find) && !offered.some((e) => e.name.toLowerCase().includes(find))
  const groupName = group
    ? groups.find((g) => g.entityId === group)?.name
      ?? list.items.flatMap((m) => m.groups ?? []).find((g) => g.entityId === group)?.name
    : undefined
  const entityName = entity
    ? [...(facets?.people ?? []), ...(facets?.places ?? [])].find((f) => f.entityId === entity)?.name
      ?? (narrowedHere ? whole.items : list.items).flatMap((m) => m.mentions ?? []).find((m) => m.entityId === entity)?.name
    : undefined

  // Reading on is automatic: the next page is fetched as the end of the list comes into view.
  const end = useRef<HTMLDivElement>(null)
  const { hasMore, more, loadMore } = list
  const count = list.items.length
  useEffect(() => {
    const el = end.current
    if (!el || !hasMore || more !== 'idle') return
    const observer = new IntersectionObserver((entries) => { if (entries.some((e) => e.isIntersecting)) loadMore() }, { rootMargin: '600px' })
    observer.observe(el)
    return () => observer.disconnect()
  }, [hasMore, more, loadMore, count])

  return (
    <>
      {recalling && <RecallSheet query={typed.text} onClose={() => setRecalling(false)} />}
      {!retired && <NowPanel onOpen={(id) => change({ m: id, merged: null })} />}
      <div className="mem-controls">
        <div className="toolbar">
          <label className="search">
            <Search size={15} />
            <input ref={searchRef} placeholder="搜记忆里的字…（按 / 快捷聚焦）" value={typed.text} onChange={(e) => type(e.target.value)} aria-label="搜索记忆" />
          </label>
          <Button icon={<History size={14} />} onClick={() => setRecalling(true)}>
            深入查找
          </Button>
        </div>
        {retired && (
          <p className="mem-summary" style={{ margin: 0 }} role="status" aria-label="已被替代或合并的">
            <span className="ink">已被替代或合并的记忆</span>
            <span>它们不再用于回答和办事。判断错了的可以恢复。</span>
            <button type="button" className="link-btn" onClick={() => change({ retired: null, m: null })}>
              回到现在的记忆
            </button>
          </p>
        )}
        {!retired && (
          <div className="toolbar">
            <Seg
              label="类型"
              value={nature || 'all'}
              onChange={(v) => change({ nature: v === 'all' ? null : v })}
              items={[{ value: 'all', label: '全部' }, ...natures.map((k) => ({ value: k, label: memoryKindLabel[k] }))]}
            />
            <Seg
              label="可信度"
              value={trust || 'all'}
              onChange={(v) => change({ trust: v === 'all' ? null : v })}
              items={[{ value: 'all', label: '都看' }, ...trusts]}
            />
          </div>
        )}
        {!retired && (
          <div className="mem-facets">
            {offered.length > FACETS_SHOWN && (
              <label className="search mem-facet-find">
                <Search size={14} />
                <input type="search" placeholder="搜分组的名字：人、项目、主题、领域…" value={named} onChange={(e) => setNamed(e.target.value)} aria-label="搜索分组" />
              </label>
            )}
            {groupRows.map((row) => (
              <FacetRow key={row.kind} label={row.label} entries={groupEntries(listed.filter((g) => g.kind === row.kind))} active={within} find={find} onPick={pickWithin} />
            ))}
            <FacetRow label="地点" entries={facetEntries(places)} active={[entity]} find={find} onPick={pick} />
            {noneNamed && <p className="mem-facet-none" role="status">没有名字里带「{named.trim()}」的分组。</p>}
          </div>
        )}
      </div>
      {!retired && directory.problem && (
        <p className="hint-line" role="alert">
          <CircleAlert size={13} />
          <span>
            分组没读出来：{directory.problem}{' '}
            <button type="button" className="link-btn" onClick={directory.retry}>再读一次</button>
          </span>
        </p>
      )}
      {!retired && facetsProblem && (
        <p className="hint-line" role="alert">
          <CircleAlert size={13} />
          <span>
            地点没读出来：{facetsProblem}{' '}
            <button type="button" className="link-btn" onClick={retryFacets}>再读一次</button>
          </span>
        </p>
      )}
      {!retired && (
        <p className="hint-line">
          <Info size={13} />
          <span>
            波浪下划线的是推断出来的，不是你的原话。说法变了、或者几条说的是一回事时，只留最新最全的那条；长期不用的记忆会变淡。{' '}
            <button type="button" className="link-btn" onClick={() => change({ retired: '1', m: null })}>看已被替代或合并的</button>
          </span>
        </p>
      )}
      {filtered && !retired && (
        <p className="mem-summary" role="status">
          {inGroups
            ? !gone && list.phase === 'ready' && (
              <span>
                {within.length > 1 && '同时在'}
                {current.map((g) => `「${g.name}」`).join('')}名下
                {entity && `、提到「${entityName ?? '它'}」`}
                {(q || nature || trust) && '、符合其余条件'}的记忆有 {list.total} 条
              </span>
            )
            : list.phase === 'ready' && <span>{summaryOf(entity && (entityName ?? '它'), group && (groupName ?? '它'))}有 {list.total} 条</span>}
          <button type="button" className="link-btn" onClick={clearAll}>
            清掉筛选
          </button>
        </p>
      )}
      {!retired && organize && organize.done < organize.total && (
        <p className="mem-summary" role="status" aria-label="整理进度">
          已整理 {organize.done} / {organize.total}
        </p>
      )}
      <Sheet>
        {gone ? (
          <Empty>没有这个分组，或者它名下已经没有记忆了。</Empty>
        ) : list.phase === 'loading' ? (
          <div className="mem-state" role="status">
            <Spinner />
            {narrowedHere && whole.total > 0 ? `正在读这${within.length > 1 ? '几个' : '个'}分组的全部记忆，已读 ${whole.read} / ${whole.total} 条…` : '正在读取记忆…'}
          </div>
        ) : list.phase === 'failed' ? (
          <div className="mem-state failed" role="alert">
            <CircleAlert size={15} />
            <span>记忆没读出来：{list.problem}</span>
            <Button size="sm" icon={<RotateCw size={13} />} onClick={list.retry}>
              重试
            </Button>
          </div>
        ) : count === 0 ? (
          <Empty>{filtered ? '没找到符合的记忆。' : retired ? '没有被替代或合并的记忆。' : '还没有记忆。跟秘书说点什么，或者导入资料，就会有了。'}</Empty>
        ) : (
          <div className="list">
            {list.items.map((m) => (
              <div key={m.id} className="mem-entry" style={{ opacity: 0.5 + m.exposure * 0.5 }} onClick={() => change({ m: m.id })}>
                <div className="grow">
                  {/* The click is handled by the row; the button gives the keyboard the same way in. */}
                  <button type="button" className={`mem-text${trustOf(m) === 'inferred' ? ' guess' : ''}`}>{m.text}</button>
                  {requirements.has(m.id) && (
                    <span className="mem-applies">{requirements.get(m.id)!.unrestricted ? '不限范围，每一轮都带' : `范围：${requirements.get(m.id)!.scope}`}</span>
                  )}
                  {m.retired && <RetiredNote memory={m} onOpen={(id) => change({ m: id })} />}
                  {(hasEventTime(m) || (m.mentions?.length ?? 0) > 0 || (m.groups?.length ?? 0) > 0) && (
                    <div className="mem-marks">
                      <EventTime from={m.eventFrom} to={m.eventTo} precision={m.eventPrecision} />
                      <Groups groups={m.groups} active={inGroups ? m.groups?.find((g) => onMemory.groups.includes(g.name))?.entityId : group} onPick={pickNamedGroup} />
                      <Mentions mentions={m.mentions} active={entity} limit={6} onPick={pickMention} />
                    </div>
                  )}
                  <div className="meta">
                    {/* Once sorted, its type stands in for the older, coarser nature. */}
                    {categoryOf(m) ? <Tag>{categoryOf(m)}</Tag> : <span>{memoryKindLabel[m.kind]}</span>}
                    <TrustMark memory={m} />
                    {(m.mergedFrom ?? 0) > 0 && (
                      <button type="button" className="link-btn" onClick={(e) => { e.stopPropagation(); change({ m: m.id, merged: '1' }) }}>
                        合并了 {m.mergedFrom} 条
                      </button>
                    )}
                    <SaidAt at={m.expressedAt} />
                    {m.versions.length > 1 && <span>改过 {m.versions.length - 1} 次</span>}
                    <span>{m.visibleTo.length ? `${m.visibleTo.length} 个 AI 能看` : '只有你能看'}</span>
                    <ProjectLink id={m.projectId} />
                  </div>
                </div>
                {m.retired ? <RestoreButton id={m.id} onRestored={list.remove} /> : <Fade value={m.exposure} />}
              </div>
            ))}
            {hasMore && (
              <div ref={end} className={`mem-state${more === 'failed' ? ' failed' : ''}`} role={more === 'failed' ? 'alert' : 'status'}>
                {more === 'failed' ? (
                  <>
                    <CircleAlert size={15} />
                    <span>后面的没读出来：{list.moreProblem}</span>
                    <Button size="sm" icon={<RotateCw size={13} />} onClick={loadMore}>
                      接着读
                    </Button>
                  </>
                ) : (
                  <>
                    <Spinner />
                    正在读后面的…
                  </>
                )}
              </div>
            )}
          </div>
        )}
      </Sheet>
      {openId && opened.memory && (
        <MemorySheet
          key={opened.memory.id}
          memory={opened.memory}
          entity={entity}
          group={group}
          onClose={() => change({ m: null, merged: null })}
          onPick={pickMention}
          onPickGroup={pickNamedGroup}
          onDeleted={() => list.remove(opened.memory!.id)}
          onOpen={(id) => change({ m: id, merged: null })}
          onRestored={(id) => { if (retired) list.remove(id) }}
          showMerged={params.has('merged')}
        />
      )}
      {openId && !opened.memory && (
        <SideSheet title="记忆" onClose={() => change({ m: null })}>
          {opened.phase === 'loading' && <p className="row muted"><Spinner />读取中…</p>}
          {opened.phase === 'gone' && <p className="muted">这条记忆已经不在了：它被删掉了，或者记下它的那一步被撤销了。</p>}
          {opened.phase === 'failed' && (
            <div className="stack-sm">
              <p className="form-error" role="alert"><CircleAlert size={14} />这条记忆没读出来：{opened.problem}</p>
              <div><Button size="sm" icon={<RotateCw size={13} />} onClick={opened.retry}>重试</Button></div>
            </div>
          )}
        </SideSheet>
      )}
    </>
  )
}

const sourceKindMark: Record<Source['kind'], string> = { said: '说', note: '记', capture: '记', telegram: 'T', import: '聊', email: '邮', connector: '接', file: '文' }
const sourceKindText: Record<Source['kind'], string> = { said: '你在这里说过的每一句', note: '手动添加记忆时写下的', capture: '随手记下的', telegram: '发给机器人的消息', import: '导入的聊天记录', email: '同步或导入的邮件', connector: '实时接入通道同步的内容', file: '单份资料' }
const roleText: Record<string, string> = { user: '你', assistant: 'AI', system: '系统', tool: '工具' }

interface SourceItem { id: string; title: string; excerpt: string; role?: string; at: string }

/** The originals behind one library entry, newest first, a page at a time. */
function SourceGroupSheet({ group, onOpen, onClose }: { group: Source; onOpen: (id: string) => void; onClose: () => void }) {
  const { state } = useStore()
  const [items, setItems] = useState<SourceItem[]>([])
  const [next, setNext] = useState('')
  const [busy, setBusy] = useState(true)
  const [error, setError] = useState('')
  const [typed, setTyped] = useState('')
  const [find, setFind] = useState('')
  // Search a moment after typing stops, not on every key.
  useEffect(() => {
    const t = window.setTimeout(() => setFind(typed.trim()), 300)
    return () => window.clearTimeout(t)
  }, [typed])
  const load = useCallback(async (cursor: string) => {
    setBusy(true); setError('')
    try {
      const page = await api<{ items: SourceItem[]; next: string }>(`/v1/workspace/source-groups/${encodeURIComponent(group.id)}/items?limit=50${find ? `&q=${encodeURIComponent(find)}` : ''}${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ''}`)
      setItems((old) => (cursor ? [...old, ...page.items] : page.items))
      setNext(page.next)
    } catch (e) { setError(e instanceof Error ? e.message : '没读到，请重试') } finally { setBusy(false) }
  }, [group.id, find])
  // The list is fetched after the sheet opens; nothing is shown from a previous entry.
  // eslint-disable-next-line react-hooks/set-state-in-effect
  useEffect(() => { void load('') }, [load])
  return (
    <SideSheet title={group.name} top={<span className="tiny muted">共 {group.itemCount} 条，新的在前</span>} onClose={onClose}>
      {group.itemCount > 10 && <input className="input" type="search" aria-label="在这里面搜" placeholder="搜这里面的字…" value={typed} onChange={(e) => setTyped(e.target.value)} />}
      <div className="list">
        {items.map((item) => (
          <button key={item.id} type="button" className="item source-item" onClick={() => onOpen(item.id)} aria-label={`查看原文：${[item.title, item.excerpt].filter(Boolean).join(' · ')}`}>
            <div className="grow stack-sm" style={{ gap: 4 }}>
              <span className="item-title">{item.excerpt || item.title || '（没有文字）'}</span>
              <div className="meta" style={{ marginTop: 0 }}>
                {item.role && roleText[item.role] && <span>{roleText[item.role]}</span>}
                {group.kind === 'import' && item.title && <span>{item.title}</span>}
                <span>{formatShortWhen(item.at, state.settings.timezone ?? 'UTC')}</span>
              </div>
            </div>
            <ChevronRight size={14} />
          </button>
        ))}
      </div>
      {error && <p className="form-error" role="alert">{error}</p>}
      {!busy && !error && items.length === 0 && <p className="hall-empty">{find ? '没有搜到。' : '这里现在没有内容。'}</p>}
      {(next || busy) && <Button disabled={busy} onClick={() => void load(next)}>{busy ? '正在读取…' : '再看 50 条'}</Button>}
    </SideSheet>
  )
}

function SourcesTab() {
  const [sourceId, setSourceId] = useState<string | null>(null)
  const [group, setGroup] = useState<Source | null>(null)
  const { state } = useStore()
  const failed = state.jobs.filter((j) => j.status === 'failed').length
  const active = state.jobs.filter((j) => j.status === 'running' || j.status === 'queued' || j.status === 'waiting').length
  return (
    <div className="stack">
      <div className="spread">
        <p className="small muted">资料从哪来。同一个出处的合在一起，点开再逐条看。</p>
        <Link className="btn btn-primary btn-sm" to="/inputs?tab=import">
          <Upload size={14} /> 导入资料
        </Link>
      </div>
      {sourceId && <SourceSheet id={sourceId} onClose={() => setSourceId(null)} />}
      {group && <SourceGroupSheet group={group} onOpen={setSourceId} onClose={() => setGroup(null)} />}
      {state.sources.length === 0 && <p className="hall-empty">还没有资料。跟秘书说话、导入聊天记录或文件之后，会出现在这里。</p>}
      <div className="sources-grid">
        {state.sources.map((s) => (
          <button key={s.id} type="button" className="source-card" onClick={() => (s.single ? setSourceId(s.id) : setGroup(s))} aria-label={s.single ? `查看原文：${s.name}` : `查看：${s.name}，共 ${s.itemCount} 条`}>
            <div className="source-card-head">
              <span className={`stamp kind-${s.kind}`}>{sourceKindMark[s.kind] ?? s.name.slice(0, 1)}</span>
              <div className="grow">
                <div className="source-name">{s.name}</div>
                <div className="tiny muted">{sourceKindText[s.kind]}</div>
              </div>
              {s.status !== 'connected' && <Tag tone={sourceStatusLabel[s.status].tone}>{sourceStatusLabel[s.status].text}</Tag>}
            </div>
            {s.note && <p className="source-note">{s.note}</p>}
            <div className="source-card-foot">
              {!s.single && <span>{s.itemCount} 条</span>}
              {s.lastSyncAt && <span>{s.single ? `${formatAgo(s.lastSyncAt, state.settings.timezone ?? 'UTC')}更新` : `最近 ${formatAgo(s.lastSyncAt, state.settings.timezone ?? 'UTC')}`}</span>}
              <span className="source-open">
                {s.single ? '查看原文' : '逐条查看'}
                <ChevronRight size={13} />
              </span>
            </div>
          </button>
        ))}
      </div>

      {(failed > 0 || active > 0 || state.jobs.length > 0) && (
        <Sheet>
          <div className="setting">
            <div className="setting-text">
              <div className="ink">
                {failed > 0 ? `后台处理有 ${failed} 项失败` : active > 0 ? `后台正在处理 ${active} 项资料` : '后台处理记录与阶段状态'}
              </div>
              <div className="small muted">后台任务队列、小时限额与失败重试已统一归入观察面板。</div>
            </div>
            <Link className="btn btn-sm" to="/observe?tab=background">
              去观察面板查看
            </Link>
          </div>
        </Sheet>
      )}
    </div>
  )
}

const sampleKind: Record<TrainingSample['kind'], string> = { correction: '你的纠正', 'adopted-result': '采纳的结果', conversation: '对话' }

function exportable(s: TrainingSample, confirmedOnly: boolean) {
  return s.state === 'included' && !s.stale && (!confirmedOnly || s.epistemic === 'confirmed')
}


function TrainingTab() {
  const { state, dispatch } = useStore()
  const toast = useToast()
  const [confirmedOnly, setConfirmedOnly] = useState(true)
  const ready = state.samples.filter((s) => exportable(s, confirmedOnly))
  return (
    <div className="stack">
      <Sheet pad>
        <div className="spread" style={{ flexWrap: 'wrap' }}>
          <div className="row-nowrap">
            <Switch label="只导出已确认的内容" checked={confirmedOnly} onChange={setConfirmedOnly} />
            <span>只导出已确认的内容</span>
          </div>
          <div className="row-nowrap">
            <span className="small muted">{ready.length} 条可以导出</span>
            <Button variant="primary" size="sm" icon={<Download size={14} />} disabled={!ready.length} onClick={() => void downloadExport(true, confirmedOnly).catch((e: Error) => toast.show(e.message))}>
              导出 JSONL
            </Button>
          </div>
        </div>
      </Sheet>
      <Sheet>
        {state.samples.length === 0 ? (
          <Empty>还没有样本。采纳一次交接结果，或者纠正一条记忆，就会有了。</Empty>
        ) : (
          <div className="list">
            {state.samples.map((s) => (
              <div key={s.id} className="item">
                <div className="grow stack-sm" style={{ gap: 6 }}>
                  <div className="row">
                    <Tag tone={sampleStateLabel[s.state].tone}>{sampleStateLabel[s.state].text}</Tag>
                    <Tag>{sampleKind[s.kind]}</Tag>
                    <TrustTag value={s.epistemic} />
                    {s.stale && <Tag tone="danger">来源变了</Tag>}
                  </div>
                  <div className="ink">问：{s.prompt}</div>
                  <div className="quote pre">{s.response}</div>
                  <div className="meta" style={{ marginTop: 0 }}>
                    <span>{s.origin.label}</span>
                    <span>第 {s.version} 版</span>
                    <span>{formatAgo(s.createdAt, state.settings.timezone ?? 'UTC')}</span>
                  </div>
                </div>
                <div className="stack-sm" style={{ flex: 'none' }}>
                  {s.state !== 'included' && (
                    <Button size="sm" disabled={s.stale} onClick={() => dispatch({ type: 'setSampleState', id: s.id, state: 'included' })}>
                      纳入
                    </Button>
                  )}
                  {s.state !== 'excluded' && (
                    <Button size="sm" variant="quiet" onClick={() => dispatch({ type: 'setSampleState', id: s.id, state: 'excluded' })}>
                      排除
                    </Button>
                  )}
                </div>
              </div>
            ))}
          </div>
        )}
      </Sheet>
    </div>
  )
}

/**
 * The address of the page this used to have to itself. A link to one of its
 * cards lands on the same group here: the directory's keys are the cards' keys.
 */
export function FormerAbout() {
  const [params] = useSearchParams()
  const next = new URLSearchParams()
  for (const [from, to] of [['card', 'in'], ['m', 'm']]) {
    const value = params.get(from)
    if (value) next.set(to, value)
  }
  const query = next.toString()
  return <Navigate to={`/library${query ? `?${query}` : ''}`} replace />
}

export function LibraryPage() {
  const { state } = useStore()
  const [params, setParams] = useSearchParams()
  const tab = (params.get('tab') as Tab) || 'memory'
  const failed = state.jobs.filter((j) => j.status === 'failed').length
  const pending = state.candidates.filter((c) => c.state === 'pending').length
  // The sheet's open state lives in the URL, so the settings page can link straight to it.
  const sorting = params.has('pending')
  const setSorting = (on: boolean) =>
    setParams((current) => {
      const next = new URLSearchParams(current)
      if (on) next.set('pending', '1')
      else next.delete('pending')
      return next
    }, { replace: true })

  const openRepoMemoryId = tab === 'repo' || tab === 'graph' ? params.get('m') : null
  const openedRepoMemory = useMemory(openRepoMemoryId)

  const openGraphNode = (key: string) =>
    setParams((current) => {
      const next = new URLSearchParams(current)
      next.set('tab', 'graph')
      if (key) next.set('node', key)
      else next.delete('node')
      next.delete('m')
      return next
    }, { replace: true })

  const openRepoNode = (key: string) =>
    setParams((current) => {
      const next = new URLSearchParams(current)
      next.set('tab', 'repo')
      next.set('node', key)
      next.delete('m')
      return next
    })

  const filterRepoNodeInList = (entry: KnowledgeTreeEntry) => {
    const next = new URLSearchParams()
    if (entry.kind === 'place' && entry.entityId) next.set('entity', entry.entityId)
    else next.set('in', entry.key)
    setParams(next)
  }

  const primaryTab: 'graph' | 'repo' | 'memory' = tab === 'graph' ? 'graph' : tab === 'repo' ? 'repo' : 'memory'

  return (
    <main className={tab === 'graph' ? 'page page-graph-wide' : 'page page-narrow'}>
      <div className="page-head">
        <div>
          <h1>知识库</h1>
          <p>PCAS 记住了什么：全景知识图谱、结构化目录，以及可追溯、可编辑、可导出的记忆与原始来源。</p>
        </div>
        <Link className="btn btn-quiet btn-sm" to="/inputs?tab=import">
          <Upload size={13} /> 导入资料
        </Link>
      </div>
      {pending > 0 && (
        <div className="sheet" style={{ marginBottom: 18 }}>
          <div className="setting">
            <div>
              <div className="ink">待确认内容 · {pending} 条</div>
              <div className="small muted">从资料里读到，但拿不准是待办、想法还是记忆。</div>
            </div>
            <Button size="sm" variant="primary" onClick={() => setSorting(true)}>
              逐条处理
            </Button>
          </div>
        </div>
      )}
      <div className="spread" style={{ marginBottom: 18, gap: 12, flexWrap: 'wrap' }}>
        <Seg
          label="知识库视图"
          value={primaryTab}
          onChange={(v) => setParams(v === 'memory' ? {} : { tab: v })}
          items={[
            { value: 'graph', label: '知识图谱' },
            { value: 'repo', label: '知识目录' },
            { value: 'memory', label: '记忆与来源', count: state.memoryTotal ?? state.memories.length },
          ]}
        />
        {primaryTab === 'memory' && (
          <Seg
            label="记忆与来源分区"
            value={tab}
            onChange={(v) => setParams(v === 'memory' ? {} : { tab: v })}
            items={[
              { value: 'memory', label: '记忆', count: state.memoryTotal ?? state.memories.length },
              { value: 'sources', label: failed ? `来源 · ${failed} 项出错` : '来源' },
              { value: 'training', label: '训练数据', count: state.samples.length },
            ]}
          />
        )}
      </div>
      {tab === 'graph' && (
        <>
          <GlobalKnowledgeGraph
            selectedKey={params.get('node') ?? ''}
            onSelectKey={openGraphNode}
            onOpenRepoNode={openRepoNode}
            onOpenMemory={(id) =>
              setParams((current) => {
                const next = new URLSearchParams(current)
                next.set('tab', 'graph')
                next.set('m', id)
                return next
              })
            }
            onFilterInList={filterRepoNodeInList}
          />
          {openRepoMemoryId && openedRepoMemory.memory && (
            <MemorySheet
              key={openedRepoMemory.memory.id}
              memory={openedRepoMemory.memory}
              entity=""
              group=""
              onClose={() =>
                setParams((current) => {
                  const next = new URLSearchParams(current)
                  next.delete('m')
                  return next
                })
              }
              onPick={(mention) => setParams({ entity: mention.entityId })}
              onPickGroup={(g) => setParams({ group: g.entityId })}
              onDeleted={() =>
                setParams((current) => {
                  const next = new URLSearchParams(current)
                  next.delete('m')
                  return next
                })
              }
              onOpen={(id) =>
                setParams((current) => {
                  const next = new URLSearchParams(current)
                  next.set('m', id)
                  return next
                })
              }
            />
          )}
        </>
      )}
      {tab === 'memory' && <MemoryTab />}
      {tab === 'repo' && (
        <>
          <KnowledgeRepoView
            selectedKey={params.get('node') ?? ''}
            onSelectKey={openRepoNode}
            onOpenMemory={(id) =>
              setParams((current) => {
                const next = new URLSearchParams(current)
                next.set('tab', 'repo')
                next.set('m', id)
                return next
              })
            }
            onFilterInList={filterRepoNodeInList}
          />
          {openRepoMemoryId && openedRepoMemory.memory && (
            <MemorySheet
              key={openedRepoMemory.memory.id}
              memory={openedRepoMemory.memory}
              entity=""
              group=""
              onClose={() =>
                setParams((current) => {
                  const next = new URLSearchParams(current)
                  next.delete('m')
                  return next
                })
              }
              onPick={(mention) => setParams({ entity: mention.entityId })}
              onPickGroup={(g) => setParams({ group: g.entityId })}
              onDeleted={() =>
                setParams((current) => {
                  const next = new URLSearchParams(current)
                  next.delete('m')
                  return next
                })
              }
              onOpen={(id) =>
                setParams((current) => {
                  const next = new URLSearchParams(current)
                  next.set('m', id)
                  return next
                })
              }
            />
          )}
        </>
      )}
      {tab === 'sources' && <SourcesTab />}
      {tab === 'training' && <TrainingTab />}
      {sorting && <UnsureSheet onClose={() => setSorting(false)} />}
    </main>
  )
}
