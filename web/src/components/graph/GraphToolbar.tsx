import { Link } from 'react-router'
import { useEffect, useMemo, useState, useId } from 'react'
import {
  ArrowRight,
  ArrowLeft,
  X,
  Compass,
  Download,
  EyeOff,
  GitBranch,
  HelpCircle,
  Radar,
  Route,
  Search,
  SlidersHorizontal,
  Sparkles,
  UserCheck,
  UserX,
} from 'lucide-react'
import { api } from '../../store/api'
import { Button, Tag } from '../ui'
import { KIND_META } from './layout'
import type {
  KnowledgeGraphData,
  KnowledgeGraphNode,
  KnowledgePathData,
  KnowledgeSearchHit,
  KnowledgeSubgraphData,
} from './types'

interface GraphToolbarProps {
  returnToReplay: string
  searchReady: boolean
  data: KnowledgeGraphData | null
  subgraph: KnowledgeSubgraphData | null
  activeNodesRaw: KnowledgeGraphNode[]
  search: string
  searchHits: KnowledgeSearchHit[]
  kindFilter: string
  limit: 50 | 90 | 150
  showAllEdges: boolean
  includeSelf: boolean
  collapseChildren: boolean
  hideOrphans: boolean
  pathBarOpen: boolean
  pathFromKey: string
  pathToKey: string
  pathResult: KnowledgePathData | null
  pathBusy: boolean
  pathError: string
  onSearchChange: (val: string) => void
  onFlyToNode: (key: string) => void
  onKindFilterChange: (kind: string) => void
  onLimitChange: (limit: 50 | 90 | 150) => void
  onToggleShowAllEdges: () => void
  onToggleIncludeSelf: () => void
  onToggleCollapseChildren: () => void
  onToggleHideOrphans: () => void
  onTogglePathBar: () => void
  onPathFromChange: (key: string) => void
  onPathToChange: (key: string) => void
  onRunPathSearch: (fromKey: string, toKey: string) => void
  onClearPath: () => void
  onOpenInsights: () => void
  onOpenCurator: () => void
}

export function GraphToolbar({
  returnToReplay,
  searchReady,
  data,
  subgraph,
  activeNodesRaw,
  search,
  searchHits,
  kindFilter,
  limit,
  showAllEdges,
  includeSelf,
  collapseChildren,
  hideOrphans,
  pathBarOpen,
  pathFromKey,
  pathToKey,
  pathResult,
  pathBusy,
  pathError,
  onSearchChange,
  onFlyToNode,
  onKindFilterChange,
  onLimitChange,
  onToggleShowAllEdges,
  onToggleIncludeSelf,
  onToggleCollapseChildren,
  onToggleHideOrphans,
  onTogglePathBar,
  onPathFromChange,
  onPathToChange,
  onRunPathSearch,
  onClearPath,
  onOpenInsights,
  onOpenCurator,
}: GraphToolbarProps) {
  const listId = useId()
  const [optionsOpen, setOptionsOpen] = useState(false)
  const [cursor, setCursor] = useState(0)
  const [dismissed, setDismissed] = useState(false)
  const index = Math.min(cursor, searchHits.length - 1)
  const open = Boolean(search.trim()) && !dismissed
  const [pathQuery, setPathQuery] = useState('')
  const [pathRemoteState, setPathRemoteState] = useState<{ q: string; items: KnowledgeSearchHit[] }>({ q: '', items: [] })
  const [extraPathOptions, setExtraPathOptions] = useState<Record<string, { key: string; kind: string; name: string }>>({})

  useEffect(() => {
    const q = pathQuery.trim()
    if (!pathBarOpen || !q) return
    const ctrl = new AbortController()
    const timer = window.setTimeout(() => {
      api<{ items: KnowledgeSearchHit[] }>(
        `/v1/workspace/knowledge/search?q=${encodeURIComponent(q)}&limit=8`,
        undefined,
        'GET',
        { signal: ctrl.signal },
      )
        .then((res) => setPathRemoteState({ q, items: res.items ?? [] }))
        .catch(() => {})
    }, 180)
    return () => {
      window.clearTimeout(timer)
      ctrl.abort()
    }
  }, [pathBarOpen, pathQuery])

  const pathRemoteHits =
    pathBarOpen && pathQuery.trim() && pathRemoteState.q === pathQuery.trim() ? pathRemoteState.items : []

  const pathOptions = useMemo(() => {
    const map = new Map<string, { key: string; kind: string; name: string }>()
    for (const n of activeNodesRaw) {
      map.set(n.key, { key: n.key, kind: n.kind, name: n.name })
    }
    for (const opt of Object.values(extraPathOptions)) {
      if (!map.has(opt.key)) map.set(opt.key, opt)
    }
    return [...map.values()]
  }, [activeNodesRaw, extraPathOptions])

  const assignPathEndpoint = (slot: 'from' | 'to', hit: KnowledgeSearchHit) => {
    setExtraPathOptions((prev) => ({
      ...prev,
      [hit.key]: { key: hit.key, kind: hit.kind, name: hit.name },
    }))
    if (slot === 'from') onPathFromChange(hit.key)
    else onPathToChange(hit.key)
    setPathQuery('')
  }

  return (
    <>
      <div className="gkg-toolbar" data-expanded={optionsOpen}>
        <button type="button" className="gkg-pill gkg-options" aria-expanded={optionsOpen}
          onClick={() => setOptionsOpen(v => !v)}>
          <SlidersHorizontal size={14} />图谱选项
          {(kindFilter !== 'all' || hideOrphans || collapseChildren) && <span className="gkg-dot" aria-label="已筛选" />}
        </button>
        <div className="gkg-toolbar-left">
          {returnToReplay && <Link className="gkg-back-to-replay" to={returnToReplay}><ArrowLeft size={14} />返回回放</Link>}
          <div className="gkg-search-wrap" onBlur={e => {
            if (!e.currentTarget.contains(e.relatedTarget)) setDismissed(true)
          }}>
            <Search size={14} className="gkg-search-icon" aria-hidden />
            <input
              className="gkg-search"
              aria-label="搜索图谱节点"
              role="combobox"
              autoComplete="off"
              aria-expanded={open}
              aria-controls={open ? listId : undefined}
              aria-activedescendant={open && index >= 0 ? listId + '-' + index : undefined}
              value={search}
              onFocus={() => setDismissed(false)}
              onChange={(e) => { setDismissed(false); setCursor(0); onSearchChange(e.target.value) }}
              onKeyDown={(e) => {
                if (e.nativeEvent.isComposing) return
                if (e.key === 'Escape') {
                  e.preventDefault()
                  e.stopPropagation()
                  if (open) setDismissed(true)
                  else onSearchChange('')
                } else if (e.key === 'Enter' && index >= 0) {
                  onFlyToNode(searchHits[index].key)
                  setCursor(0)
                } else if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && index >= 0) {
                  e.preventDefault()
                  setDismissed(false)
                  const next = (index + (e.key === 'ArrowDown' ? 1 : -1) + searchHits.length) % searchHits.length
                  setCursor(next)
                  document.getElementById(listId + '-' + next)?.scrollIntoView({ block: 'nearest' })
                }
              }}
              placeholder="搜索全库人物、项目、话题…"
            />
            {search && <button className="gkg-clear-search" aria-label="清空图谱搜索" type="button"
              onClick={() => { setCursor(0); onSearchChange('') }}><X size={14} /></button>}
            {open && (
              <div className="gkg-search-hits" role="listbox" id={listId}>
                {!searchHits.length && <span role="status">{searchReady ? '没有找到匹配的节点' : '正在搜索全库…'}</span>}
                {searchHits.map((hit, i) => {
                  const meta = KIND_META[hit.kind] ?? KIND_META.topic
                  return (
                    <button key={hit.key} id={listId + '-' + i} role="option" aria-selected={index === i}
                      type="button" className="gkg-search-hit" onPointerDown={e => e.preventDefault()}
                      onClick={() => { setCursor(0); onFlyToNode(hit.key) }}>
                      <span style={{ display: 'inline-flex', alignItems: 'center', gap: 7, minWidth: 0 }}>
                        <span className="gkg-dot" style={{ background: meta.color }} />
                        <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{hit.name}</span>
                        {hit.onCanvas === false && (
                          <span className="gkg-search-offcanvas">
                            <Compass size={10} /> 全库展开
                          </span>
                        )}
                      </span>
                      <span style={{ fontSize: 11.5, color: 'var(--label-3)', flexShrink: 0 }}>
                        {meta.label} · {hit.count}
                      </span>
                    </button>
                  )
                })}
              </div>
            )}
          </div>

          <div className="gkg-filter-pills" role="group" aria-label="按节点类型筛选">
            <button type="button" className={`gkg-pill${kindFilter === 'all' ? ' active' : ''}`} onClick={() => onKindFilterChange('all')}>
              全部 {activeNodesRaw.length}
            </button>
            {(['area', 'project', 'organization', 'person', 'place', 'topic'] as const).map((k) => {
              const meta = KIND_META[k]
              const cnt = activeNodesRaw.filter((n) => n.kind === k).length
              if (!cnt) return null
              return (
                <button
                  key={k}
                  aria-pressed={kindFilter === k}
                  type="button"
                  className={`gkg-pill${kindFilter === k ? ' active' : ''}`}
                  onClick={() => onKindFilterChange(kindFilter === k ? 'all' : k)}
                >
                  <span className="gkg-dot" style={{ background: meta.color }} />
                  {meta.label} {cnt}
                </button>
              )
            })}
          </div>
        </div>

        <div className="gkg-toolbar-right">
          {!subgraph && (
            <div className="gkg-density" role="group" aria-label="图谱节点密度">
              {([50, 90, 150] as const).map((n) => (
                <button
                  key={n}
                  aria-pressed={limit === n}
                  type="button"
                  className={limit === n ? 'active' : ''}
                  onClick={() => onLimitChange(n)}
                >
                  {n === 50 ? '精简' : n === 90 ? '标准' : '全景'} {n}
                </button>
              ))}
            </div>
          )}
          <button
            type="button"
            className={`gkg-pill${showAllEdges ? ' active' : ''}`}
            title="保留显式关系，切换是否显示所有共现连线"
            onClick={onToggleShowAllEdges}
          >
            {showAllEdges ? '全部连线' : '主干脉络'}
          </button>
          {(data?.selfNodeHidden || includeSelf) && !subgraph && (
            <button
              type="button"
              className={`gkg-pill${!includeSelf ? ' active' : ''}`}
              title={
                includeSelf
                  ? '隐藏本人节点，突出其他节点之间的关系'
                  : `已隐藏本人中心节点（${data?.selfNodeName || '我'}），点击可重新显示`
              }
              onClick={onToggleIncludeSelf}
            >
              {includeSelf ? <UserCheck size={12} /> : <UserX size={12} />}
              {includeSelf ? '显示本人' : '已去中心'}
            </button>
          )}
          {(data?.hierarchyEdgeCount ?? 0) > 0 && !subgraph && (
            <button
              type="button"
              className={`gkg-pill${collapseChildren ? ' active' : ''}`}
              title="折叠已归属上级的子节点，仅看顶层主干结构"
              onClick={onToggleCollapseChildren}
            >
              <GitBranch size={12} /> {collapseChildren ? '展开子项' : '层级聚合'}
            </button>
          )}
          {(data?.orphanCount ?? 0) > 0 && !subgraph && (
            <button
              type="button"
              className={`gkg-pill${hideOrphans ? ' active' : ''}`}
              title="隐藏全库确实零关联的孤立节点"
              onClick={onToggleHideOrphans}
            >
              <EyeOff size={12} /> {hideOrphans ? '显示孤立' : `隐藏孤立 (${data?.orphanCount})`}
            </button>
          )}
        </div>
        <div className="gkg-toolbar-actions">
          <button
            type="button"
            className={`gkg-pill${pathBarOpen ? ' active' : ''}`}
            onClick={() => { setOptionsOpen(false); onTogglePathBar() }}
          >
            <Route size={14} /> 查暗线
          </button>
          <button
            type="button"
            className="gkg-pill gkg-intel-btn"
            onClick={onOpenInsights}
          >
            <Radar size={13} /> 情报洞察
            {(data?.activeInsightCount ?? 0) > 0 && (
              <span className="gkg-badge gkg-badge-intel">{data?.activeInsightCount}</span>
            )}
          </button>
          {(data?.unknownEntityCount ?? 0) > 0 && !subgraph && (
            <button
              type="button"
              className="gkg-pill"
              title="有实体尚未定型归类，点击进入智能整理进行一键归类"
              onClick={onOpenCurator}
            >
              <HelpCircle size={12} /> 待定型 {data?.unknownEntityCount}
            </button>
          )}
          <button type="button" className="gkg-pill gkg-curator-btn" onClick={onOpenCurator}>
            <Sparkles size={13} /> 智能整理
            {(data?.pendingProposalCount ?? 0) > 0 && (
              <span className="gkg-badge">{data?.pendingProposalCount}</span>
            )}
          </button>
          <a className="gkg-pill gkg-export" title="导出仓库" aria-label="导出仓库" href="/v1/workspace/knowledge/export.zip" download="pcas-knowledge-repo.zip">
            <Download size={14} />
          </a>
        </div>
      </div>

      {pathBarOpen && (
        <div className="gkg-path-bar" role="region" aria-label="查两点暗线工具栏">
          <div className="gkg-path-controls">
            <Route size={14} aria-hidden />
            <select
              aria-label="暗线起点实体"
              className="gkg-select"
              value={pathFromKey}
              onChange={(e) => onPathFromChange(e.target.value)}
            >
              <option value="">选择起点实体…</option>
              {pathOptions.map((n) => (
                <option key={`from-${n.key}`} value={n.key}>
                  [{(KIND_META[n.kind] ?? KIND_META.topic).label}] {n.name}
                </option>
              ))}
            </select>
            <ArrowRight size={14} className="muted" aria-hidden />
            <select
              aria-label="暗线终点实体"
              className="gkg-select"
              value={pathToKey}
              onChange={(e) => onPathToChange(e.target.value)}
            >
              <option value="">选择终点实体…</option>
              {pathOptions.map((n) => (
                <option key={`to-${n.key}`} value={n.key}>
                  [{(KIND_META[n.kind] ?? KIND_META.topic).label}] {n.name}
                </option>
              ))}
            </select>
            <Button
              size="sm"
              variant="primary"
              disabled={!pathFromKey || !pathToKey || pathFromKey === pathToKey || pathBusy}
              onClick={() => onRunPathSearch(pathFromKey, pathToKey)}
            >
              {pathBusy ? '检索中…' : '查找关系链'}
            </Button>
            {pathResult && (
              <Button size="sm" onClick={onClearPath}>
                清除高亮
              </Button>
            )}
            <div className="gkg-path-search-wrap">
              <Search size={12} className="gkg-search-icon" aria-hidden />
              <input
                className="gkg-path-search"
                aria-label="全库检索暗线实体"
                value={pathQuery}
                onChange={(e) => setPathQuery(e.target.value)}
                placeholder="全库搜索任意节点设为起/终点…"
              />
              {pathRemoteHits.length > 0 && (
                <div className="gkg-search-hits" role="listbox">
                  {pathRemoteHits.map((hit) => {
                    const meta = KIND_META[hit.kind] ?? KIND_META.topic
                    return (
                      <div key={hit.key} className="gkg-path-hit-row">
                        <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, minWidth: 0 }}>
                          <span className="gkg-dot" style={{ background: meta.color }} />
                          <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{hit.name}</span>
                        </span>
                        <span style={{ display: 'inline-flex', gap: 4, flexShrink: 0 }}>
                          <button type="button" className="gkg-mini-clear" onClick={() => assignPathEndpoint('from', hit)}>
                            起点
                          </button>
                          <button type="button" className="gkg-mini-clear" onClick={() => assignPathEndpoint('to', hit)}>
                            终点
                          </button>
                        </span>
                      </div>
                    )
                  })}
                </div>
              )}
            </div>
          </div>
          {pathError && <span className="small" style={{ color: 'var(--red)' }}>{pathError}</span>}
          {pathResult && (
            <div className="gkg-path-result">
              {pathResult.found ? (
                <span>
                  找到 <strong>{pathResult.hops} 跳</strong>关系链：
                  {pathResult.nodes.map((n, i) => (
                    <span key={n.key}>
                      {i > 0 && ' → '}
                      <button className="gkg-path-stop" type="button" onClick={() => onFlyToNode(n.key)}>{n.name}</button>
                    </span>
                  ))}
                </span>
              ) : (
                <span>这两点在全库中暂无直接图谱路径。</span>
              )}
              {typeof pathResult.semanticSimilarity === 'number' && pathResult.semanticSimilarity > 0 && (
                <Tag tone={pathResult.semanticBridge ? 'warning' : 'info'}>
                  pgvector 语义相似度 {Math.round(pathResult.semanticSimilarity * 100)}%
                  {pathResult.semanticBridge ? ' · 跨界语义暗桥' : ''}
                </Tag>
              )}
            </div>
          )}
        </div>
      )}
    </>
  )
}
