import {
  ArrowRight,
  Download,
  EyeOff,
  GitBranch,
  Radar,
  Route,
  Search,
  Sparkles,
  UserCheck,
  UserX,
} from 'lucide-react'
import { Button, Tag } from '../ui'
import { KIND_META } from './layout'
import type {
  KnowledgeGraphData,
  KnowledgeGraphNode,
  KnowledgePathData,
  KnowledgeSubgraphData,
  PositionedNode,
} from './types'

interface GraphToolbarProps {
  data: KnowledgeGraphData | null
  subgraph: KnowledgeSubgraphData | null
  activeNodesRaw: KnowledgeGraphNode[]
  search: string
  searchHits: PositionedNode[]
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
  return (
    <>
      <div className="gkg-toolbar">
        <div className="gkg-toolbar-left">
          <div className="gkg-search-wrap">
            <Search size={14} className="gkg-search-icon" aria-hidden />
            <input
              className="gkg-search"
              aria-label="搜索图谱节点"
              value={search}
              onChange={(e) => onSearchChange(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && searchHits.length > 0) {
                  onFlyToNode(searchHits[0].key)
                }
              }}
              placeholder="定位节点：项目、机构、领域、人、地点…"
            />
            {searchHits.length > 0 && (
              <div className="gkg-search-hits" role="listbox">
                {searchHits.map((hit) => {
                  const meta = KIND_META[hit.kind] ?? KIND_META.topic
                  return (
                    <button key={hit.key} type="button" className="gkg-search-hit" onClick={() => onFlyToNode(hit.key)}>
                      <span style={{ display: 'inline-flex', alignItems: 'center', gap: 7 }}>
                        <span className="gkg-dot" style={{ background: meta.color }} />
                        {hit.name}
                      </span>
                      <span style={{ fontSize: 11.5, color: 'var(--label-3)' }}>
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
              return (
                <button
                  key={k}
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
            title="默认展示显式关系边 + 主干脉络；点击可切换全部共现边"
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
                  ? '点击隐藏本人节点，防止所有实体都被吸向“本人”黑洞'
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
          <button
            type="button"
            className={`gkg-pill${pathBarOpen ? ' active' : ''}`}
            onClick={onTogglePathBar}
          >
            <Route size={13} /> 查暗线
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
          <button type="button" className="gkg-pill gkg-curator-btn" onClick={onOpenCurator}>
            <Sparkles size={13} /> 智能整理
            {(data?.pendingProposalCount ?? 0) > 0 && (
              <span className="gkg-badge">{data?.pendingProposalCount}</span>
            )}
          </button>
          <a className="btn btn-sm" href="/v1/workspace/knowledge/export.zip" download="pcas-knowledge-repo.zip">
            <Download size={13} /> 导出仓库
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
              {activeNodesRaw.map((n) => (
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
              {activeNodesRaw.map((n) => (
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
                      <strong>{n.name}</strong>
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
