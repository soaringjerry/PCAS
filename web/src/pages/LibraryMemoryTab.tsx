import { MemoryRecallActions } from '../components/MemoryRecallActions'
import { RecallSheet } from '../components/RecallSheet'
import { SourceSheet } from '../components/SourceSheet'
import { HandoverSummaryCard } from '../components/NowPanel'
import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'
import { CircleAlert, History, Info, RotateCw, Search } from 'lucide-react'
import { EventTime, Fade, Groups, Mentions, ProjectLink, SaidAt, TrustMark } from '../components/Marks'
import { SideSheet } from '../components/Overlay'
import { Button, Empty, Seg, Sheet, Spinner, Tag } from '../components/ui'
import { DrawerBadge, SensitivityMeter } from '../components/PrivacyDrawerControls'
import { memoryKindLabel, memoryTrustLabel, trustOf } from '../domain/labels'
import { PRIVACY_DRAWER_LABEL, PRIVACY_DRAWERS } from '../domain/memoryPolicy'
import type { MemoryFacet, MemoryGroup, MemoryGroupEntry, MemoryKind, MemoryMention, MemoryTrust } from '../domain/types'
import { useStore } from '../store/context'
import { useShell } from '../store/shell'
import {
  type MemoryList,
  useMemory,
  useMemoryFacets,
  useMemoryGroups,
  useMemoryList,
  useRequirements,
  useWholeGroups,
} from '../store/memories'
import { hasEventTime, categoryOf } from './libraryMemory'
import { MemorySheet, RetiredNote, RestoreButton } from './MemorySheet'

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

export function MemoryTab({ onOpenSchedule }: { onOpenSchedule?: () => void }) {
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
  // Narrows what is already read; the server lists every drawer together.
  const drawer = PRIVACY_DRAWERS.find((d) => d === params.get('drawer')) ?? ''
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

  const { registerSlash } = useShell()
  // Pressing "/" outside inputs focuses the memory search box immediately.
  useLayoutEffect(() => registerSlash(() => searchRef.current?.focus()), [registerSlash])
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
  const [source, setSource] = useState<{ id: string; version: number; excerpt: string }>()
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
  const clearAll = () => { window.clearTimeout(typing.current); setWithin([], { q: null, entity: null, nature: null, trust: null, drawer: null }) }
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
  const shown = drawer ? list.items.filter((m) => m.privacyDrawer === drawer) : list.items
  const drawerCount = (d: string) => list.items.filter((m) => m.privacyDrawer === d).length
  // Older servers do not sort memories into drawers; then there is nothing to filter by.
  const hasDrawers = Boolean(drawer) || list.items.some((m) => m.privacyDrawer)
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
      {source && <SourceSheet id={source.id} version={source.version} conversation={{ excerpt: source.excerpt }} onClose={() => setSource(undefined)} />}
      {!retired && (
        <HandoverSummaryCard
          onOpenSchedule={onOpenSchedule}
          onOpenMemory={(id) => change({ m: id, merged: null })}
          onOpenSource={(id, version, excerpt) => setSource({ id, version, excerpt })}
        />
      )}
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
        {!retired && hasDrawers && (
          <div className="mem-drawer-row" role="group" aria-label="隐私抽屉">
            <span className="mem-drawer-label">隐私抽屉</span>
            <div className="mem-facet-chips">
              {PRIVACY_DRAWERS.map((d) => (
                <button
                  key={d}
                  type="button"
                  className={`chip chip-toggle pd-chip pd-${d}${drawer === d ? ' on' : ''}`}
                  aria-pressed={drawer === d}
                  onClick={() => change({ drawer: drawer === d ? null : d, m: null })}
                >
                  {PRIVACY_DRAWER_LABEL[d]}
                  <span className="n">{drawerCount(d)}</span>
                </button>
              ))}
            </div>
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
        ) : count === 0 || (drawer && shown.length === 0 && !hasMore) ? (
          <Empty>{filtered || drawer ? '没找到符合的记忆。' : retired ? '没有被替代或合并的记忆。' : '还没有记忆。跟秘书说点什么，或者导入资料，就会有了。'}</Empty>
        ) : (
          <div className="list">
            {shown.map((m) => (
              <div key={m.id} className="mem-entry" data-privacy-drawer={m.privacyDrawer} onClick={() => change({ m: m.id })}>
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
                    {m.privacyDrawer && <DrawerBadge drawer={m.privacyDrawer} manual={m.privacyManual} />}
                    {typeof m.sensitivityScore === 'number' && <SensitivityMeter score={m.sensitivityScore} />}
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
                  {!m.retired && <MemoryRecallActions memory={m} />}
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
