import { memo, type PointerEvent, type RefObject } from 'react'
import {
  ArrowLeft,
  CalendarClock,
  Compass,
  Maximize2,
  Minimize2,
  Minus,
  Plus,
  RotateCcw,
  Sparkles,
} from 'lucide-react'
import { Spinner } from '../ui'
import { GraphEdgeSheet } from '../GraphEdgeSheet'
import {
  KIND_META,
  VB_H,
  VB_W,
  curvedEdgeGeometry,
  edgePairKey,
  edgeUniqueKey,
  estimateTextWidth,
  hashSeed,
} from './layout'
import type {
  CommunityBadge,
  KnowledgeGraphData,
  KnowledgeGraphEdge,
  KnowledgePathData,
  KnowledgeSubgraphData,
  LabelSpec,
  PositionedNode,
} from './types'

const CommunityBadgeLayer = memo(function CommunityBadgeLayer({
  badges,
  focusKey,
}: {
  badges: CommunityBadge[]
  focusKey: string
}) {
  return (
    <>
      {badges.map((cb) => (
        <g key={`comm-${cb.id}`} transform={`translate(${cb.x}, ${cb.y})`} opacity={focusKey ? 0.25 : 0.72}>
          <text
            textAnchor="middle"
            fontSize={10.5}
            fontWeight={600}
            fill={cb.color}
            className="gkg-comm-label"
          >
            {cb.name}
          </text>
        </g>
      ))}
    </>
  )
})

const EdgeLayer = memo(function EdgeLayer({
  visibleEdges,
  nodeByKey,
  activeMaxWeight,
  showAllEdges,
  subgraphActive,
  focusKey,
  pathResultFound,
  pathEdgePairs,
  selectedEdgeKey,
  zoom,
  onSelectEdge,
}: {
  visibleEdges: KnowledgeGraphEdge[]
  nodeByKey: Map<string, PositionedNode>
  activeMaxWeight: number
  showAllEdges: boolean
  subgraphActive: boolean
  focusKey: string
  pathResultFound: boolean
  pathEdgePairs: Set<string>
  selectedEdgeKey: string
  zoom: number
  onSelectEdge: (edge: KnowledgeGraphEdge | null) => void
}) {
  return (
    <>
      {visibleEdges.map((edge) => {
        const a = nodeByKey.get(edge.source)
        const b = nodeByKey.get(edge.target)
        if (!a || !b) return null
        const uniq = edgeUniqueKey(edge)
        const isPathEdge = pathEdgePairs.has(edgePairKey(edge.source, edge.target))
        const isEdgeSelected = selectedEdgeKey !== '' && selectedEdgeKey === uniq
        const isLit = isPathEdge || isEdgeSelected || (focusKey !== '' && (edge.source === focusKey || edge.target === focusKey))
        const isDim = (pathResultFound && !isPathEdge) || (!pathResultFound && focusKey !== '' && !isLit)
        const isHierarchy = edge.kind === 'hierarchy'
        const isRelation = edge.kind === 'relation'
        const isFact = isRelation && edge.epistemicTier === 'fact'
        const isInferred = isRelation && edge.epistemicTier === 'inferred'
        const isSelector = edge.kind === 'selector'
        const isHypothesis = edge.kind === 'hypothesis' || edge.epistemicTier === 'hypothesis'
        const isConversation = edge.kind === 'conversation'
        const isDirectional = isRelation || isSelector || isHypothesis || isPathEdge
        const wRatio = Math.log1p(edge.weight) / Math.log1p(activeMaxWeight)
        const baseWidth = isPathEdge
          ? 2.8
          : isFact
            ? 2.05
            : isRelation || isSelector
              ? 1.85
              : isHypothesis
                ? 1.85
                : isHierarchy
                  ? 1.6
                  : 0.75 + wRatio * 1.6
        const strokeWidth = baseWidth / Math.sqrt(Math.max(0.65, zoom))
        const opacity =
          isPathEdge || isEdgeSelected
            ? 0.96
            : isLit
              ? 0.88
              : isHypothesis
                ? 0.76
                : isFact
                  ? 0.78
                  : isRelation || isSelector
                    ? 0.66
                    : isHierarchy
                      ? 0.46
                      : showAllEdges
                        ? 0.12 + wRatio * 0.22
                        : isConversation
                          ? 0.16 + wRatio * 0.18
                          : 0.2 + wRatio * 0.24

        const geom = curvedEdgeGeometry(
          a.x,
          a.y,
          b.x,
          b.y,
          b.r,
          hashSeed(uniq),
          isDirectional,
        )
        const markerEnd = isPathEdge
          ? 'url(#gkg-arrow-path)'
          : isHypothesis
            ? 'url(#gkg-arrow-hyp)'
            : isSelector
              ? 'url(#gkg-arrow-sel)'
              : isFact
                ? 'url(#gkg-arrow-fact)'
                : isRelation
                  ? 'url(#gkg-arrow-rel)'
                  : undefined

        const showVerbPill =
          Boolean(edge.label) &&
          (isPathEdge || isEdgeSelected || isLit || subgraphActive || isHypothesis)

        return (
          <g key={uniq}>
            <path
              d={geom.d}
              fill="none"
              className={`gkg-edge${isHierarchy ? ' hierarchy' : ''}${isRelation ? ' relation' : ''}${isFact ? ' fact' : ''}${isInferred ? ' inferred' : ''}${isSelector ? ' selector' : ''}${isHypothesis ? ' hypothesis' : ''}${isConversation ? ' conversation' : ''}${isPathEdge ? ' path-lit' : ''}${isLit ? ' lit' : isDim ? ' dim' : ''}`}
              strokeWidth={strokeWidth}
              strokeDasharray={isHypothesis ? '6 4' : isConversation ? '3 4' : undefined}
              markerEnd={markerEnd}
              opacity={opacity}
            />
            {(isLit || isPathEdge) && (
              <path
                d={geom.d}
                fill="none"
                className={`gkg-edge-current${isPathEdge ? ' path' : isHypothesis ? ' hypothesis' : ''}`}
                strokeWidth={Math.max(1.6, strokeWidth * 0.92)}
              />
            )}
            <path
              d={geom.d}
              fill="none"
              stroke="transparent"
              strokeWidth={Math.max(10, 12 / Math.sqrt(Math.max(0.6, zoom)))}
              className="gkg-edge-hit"
              onClick={(ev) => {
                ev.stopPropagation()
                onSelectEdge(edge)
              }}
            >
              <title>{`${a.name} — ${edge.label || edge.relationType || '关联'} → ${b.name}`}</title>
            </path>
            {showVerbPill && edge.label && (
              <g
                transform={`translate(${geom.lx.toFixed(1)}, ${geom.ly.toFixed(1)})`}
                className="gkg-edge-pill-g"
                onClick={(ev) => {
                  ev.stopPropagation()
                  onSelectEdge(edge)
                }}
              >
                <rect
                  x={-(estimateTextWidth(edge.label, 9.5) + 12) / 2}
                  y={-9}
                  width={estimateTextWidth(edge.label, 9.5) + 12}
                  height={18}
                  rx={9}
                  className={`gkg-edge-pill-bg${isHypothesis ? ' hypothesis' : isFact ? ' fact' : isSelector ? ' selector' : isPathEdge ? ' path' : ''}`}
                />
                <text
                  textAnchor="middle"
                  dominantBaseline="central"
                  fontSize={9.5}
                  fontWeight={600}
                  className={`gkg-edge-pill-txt${isHypothesis ? ' hypothesis' : ''}`}
                >
                  {edge.label}
                </text>
              </g>
            )}
          </g>
        )
      })}
    </>
  )
})

const NodeLayer = memo(function NodeLayer({
  visibleNodes,
  selectedKey,
  hoveredKey,
  focusKey,
  focusNeighbors,
  pathResultFound,
  pathNodeKeys,
  collapseChildren,
  visibleLabelMap,
  onNodePointerDown,
  onHoverKey,
}: {
  visibleNodes: PositionedNode[]
  selectedKey: string
  hoveredKey: string
  focusKey: string
  focusNeighbors: Set<string>
  pathResultFound: boolean
  pathNodeKeys: Set<string>
  collapseChildren: boolean
  visibleLabelMap: Map<string, LabelSpec>
  onNodePointerDown: (e: PointerEvent<SVGGElement>, n: PositionedNode) => void
  onHoverKey: (key: string) => void
}) {
  return (
    <>
      {visibleNodes.map((n) => {
        const meta = KIND_META[n.kind] ?? KIND_META.topic
        const isSelected = n.key === selectedKey
        const isHovered = n.key === hoveredKey
        const isPathNode = pathNodeKeys.has(n.key)
        const isNeighbor = focusKey !== '' && focusNeighbors.has(n.key)
        const isDim =
          (pathResultFound && !isPathNode) || (!pathResultFound && focusKey !== '' && !isNeighbor)
        const labelSpec = visibleLabelMap.get(n.key)
        return (
          <g
            key={n.key}
            className={`gkg-node${isSelected ? ' selected' : ''}${isDim ? ' dim' : ''}`}
            transform={`translate(${n.x}, ${n.y})`}
            onPointerDown={(e) => onNodePointerDown(e, n)}
            onMouseEnter={() => onHoverKey(n.key)}
            onMouseLeave={() => onHoverKey('')}
          >
            <title>{`${n.name}（${meta.label}${n.parentName ? ' · 属于 ' + n.parentName : ''} · ${n.count} 条记忆 · ${n.degree} 条关联）`}</title>
            {n.hasAlert && (
              <circle
                r={n.r + 5.2}
                fill="none"
                stroke="#f59e0b"
                strokeWidth={1.8}
                strokeDasharray="3.5 2.5"
                opacity={0.9}
              />
            )}
            {(isSelected || isPathNode) && (
              <circle
                r={n.r + 9.5}
                className={`gkg-node-orbit${isPathNode ? ' path' : ''}`}
                stroke={isPathNode ? '#f59e0b' : meta.color}
              />
            )}
            {(isSelected || isHovered || isPathNode || n.r >= 10.5) && (
              <circle
                r={n.r + (isSelected || isPathNode ? 7 : isHovered ? 5.5 : 4.2)}
                fill={isPathNode ? '#f59e0b' : meta.color}
                opacity={isSelected || isPathNode ? 0.24 : isHovered ? 0.18 : 0.11}
              />
            )}
            <circle
              className="gkg-node-circle"
              r={n.r}
              fill={meta.color}
              stroke={isSelected || isPathNode ? '#ffffff' : 'var(--elevated)'}
              strokeWidth={isSelected || isPathNode ? 2.4 : 1.5}
            />
            {n.projectId && (
              <circle cx={n.r * 0.78} cy={-n.r * 0.78} r={2.7} fill="#22c55e" stroke="var(--elevated)" strokeWidth={1.1} />
            )}
            {collapseChildren && (n.childrenCount ?? 0) > 0 && (
              <g transform={`translate(${n.r + 3}, ${-n.r + 2})`}>
                <circle r={7} fill="var(--label)" stroke="var(--elevated)" strokeWidth={1.2} />
                <text textAnchor="middle" dominantBaseline="central" fontSize={8.5} fontWeight={700} fill="var(--bg)">
                  +{n.childrenCount}
                </text>
              </g>
            )}
            {labelSpec && (
              <text
                className={`gkg-node-label${isSelected || isHovered || isPathNode ? ' emphasized' : ''}`}
                y={n.r + labelSpec.fontSize + 3}
                textAnchor="middle"
                fontSize={labelSpec.fontSize}
              >
                {labelSpec.text}
              </text>
            )}
          </g>
        )
      })}
    </>
  )
})

interface GraphCanvasProps {
  svgRef: RefObject<SVGSVGElement | null>
  data: KnowledgeGraphData | null
  subgraph: KnowledgeSubgraphData | null
  subgraphBusy: boolean
  subgraphError: string
  loading: boolean
  error: string
  visibleNodes: PositionedNode[]
  visibleEdges: KnowledgeGraphEdge[]
  nodeByKey: Map<string, PositionedNode>
  activeMaxWeight: number
  showAllEdges: boolean
  collapseChildren: boolean
  selectedKey: string
  hoveredKey: string
  focusKey: string
  hoveredNode: PositionedNode | null
  focusNeighbors: Set<string>
  pathResult: KnowledgePathData | null
  pathNodeKeys: Set<string>
  pathEdgePairs: Set<string>
  selectedEdge: KnowledgeGraphEdge | null
  communityBadges: CommunityBadge[]
  visibleLabelMap: Map<string, LabelSpec>
  zoom: number
  pan: { x: number; y: number }
  fullscreen: boolean
  months: string[]
  untilMonth: string
  monthIndex: number
  onExitSubgraph: () => void
  onExpandSubgraph: (key: string, hops: 1 | 2) => void
  onCanvasPointerDown: (e: PointerEvent<SVGSVGElement>) => void
  onNodePointerDown: (e: PointerEvent<SVGGElement>, n: PositionedNode) => void
  onPointerMove: (e: PointerEvent<SVGSVGElement>) => void
  onPointerUp: (e: PointerEvent<SVGSVGElement>) => void
  onHoverKey: (key: string) => void
  onSelectEdge: (edge: KnowledgeGraphEdge | null) => void
  onFlyToNode: (key: string) => void
  onRunPathSearch: (a: string, b: string) => void
  onOpenInsights: () => void
  onOpenMemory: (claimId: string) => void
  onMutated: () => void
  onZoomIn: () => void
  onZoomOut: () => void
  onResetCamera: () => void
  onToggleFullscreen: () => void
  onUntilMonthChange: (month: string) => void
}

export function GraphCanvas({
  svgRef,
  data,
  subgraph,
  subgraphBusy,
  subgraphError,
  loading,
  error,
  visibleNodes,
  visibleEdges,
  nodeByKey,
  activeMaxWeight,
  showAllEdges,
  collapseChildren,
  selectedKey,
  hoveredKey,
  focusKey,
  hoveredNode,
  focusNeighbors,
  pathResult,
  pathNodeKeys,
  pathEdgePairs,
  selectedEdge,
  communityBadges,
  visibleLabelMap,
  zoom,
  pan,
  fullscreen,
  months,
  untilMonth,
  monthIndex,
  onExitSubgraph,
  onExpandSubgraph,
  onCanvasPointerDown,
  onNodePointerDown,
  onPointerMove,
  onPointerUp,
  onHoverKey,
  onSelectEdge,
  onFlyToNode,
  onRunPathSearch,
  onOpenInsights,
  onOpenMemory,
  onMutated,
  onZoomIn,
  onZoomOut,
  onResetCamera,
  onToggleFullscreen,
  onUntilMonthChange,
}: GraphCanvasProps) {
  const selectedEdgeKey = selectedEdge ? edgeUniqueKey(selectedEdge) : ''
  const pathResultFound = Boolean(pathResult?.found)

  return (
    <>
      {subgraph ? (
        <div className="gkg-subgraph-banner" role="status">
          <button type="button" className="gkg-pill active" onClick={onExitSubgraph}>
            <ArrowLeft size={12} /> 返回全景星图
          </button>
          <span>
            <Compass size={13} style={{ verticalAlign: -2, marginRight: 4 }} />
            案板侦查：<strong>{subgraph.centerName}</strong>（全库 {subgraph.hops} 跳 ·{' '}
            <strong>{subgraph.nodes.length}</strong> 节点 · <strong>{subgraph.edges.length}</strong> 边）
          </span>
          <div className="gkg-density">
            <button
              type="button"
              className={subgraph.hops === 1 ? 'active' : ''}
              disabled={subgraphBusy}
              onClick={() => onExpandSubgraph(subgraph.centerKey, 1)}
            >
              1 跳
            </button>
            <button
              type="button"
              className={subgraph.hops === 2 ? 'active' : ''}
              disabled={subgraphBusy}
              onClick={() => onExpandSubgraph(subgraph.centerKey, 2)}
            >
              2 跳
            </button>
          </div>
        </div>
      ) : data ? (
        <div className="gkg-hud-stats">
          <span>
            <strong>{data.stats.totalMemories}</strong> 条结构化记忆
          </span>
          <span>
            <strong>{visibleNodes.length}</strong> / {data.totalNodes} 节点
          </span>
          <span>
            <strong>{visibleEdges.length}</strong> 条{showAllEdges ? '全部' : '主干'}连线
          </span>
          {((data.typedEdgeCount ?? 0) + (data.selectorEdgeCount ?? 0)) > 0 && (
            <span>
              实证关系 <strong>{(data.typedEdgeCount ?? 0) + (data.selectorEdgeCount ?? 0)}</strong>
            </span>
          )}
          {(data.hypothesisEdgeCount ?? 0) > 0 && (
            <span style={{ color: '#7c3aed' }}>
              侦探暗线 <strong>{data.hypothesisEdgeCount}</strong>
            </span>
          )}
          {(data.hierarchyEdgeCount ?? 0) > 0 && (
            <span>
              层级 <strong>{data.hierarchyEdgeCount}</strong>
            </span>
          )}
          <span>
            语义 <strong>{data.stats.semanticCount}</strong> · 情节 <strong>{data.stats.episodicCount}</strong>
          </span>
        </div>
      ) : null}

      {subgraphError && (
        <div className="gkg-hover-pill" style={{ borderColor: 'var(--red)', color: 'var(--red)' }}>
          {subgraphError}
        </div>
      )}

      {hoveredNode && !selectedKey && !subgraphError && (
        <div className="gkg-hover-pill" aria-live="polite">
          <span className="gkg-dot" style={{ background: (KIND_META[hoveredNode.kind] ?? KIND_META.topic).color }} />
          <strong>{hoveredNode.name}</strong>
          <span className="muted">
            {(KIND_META[hoveredNode.kind] ?? KIND_META.topic).label}
            {hoveredNode.communityName ? ` · ${hoveredNode.communityName}` : ''}
            {hoveredNode.parentName ? ` · 属于 ${hoveredNode.parentName}` : ''}
            {` · ${hoveredNode.count} 条记忆 · ${hoveredNode.degree} 条关联`}
          </span>
        </div>
      )}

      {loading && !data ? (
        <div className="gkg-empty">
          <Spinner />
          <span>正在从记忆核心实时编织全景知识图谱…</span>
        </div>
      ) : error ? (
        <div className="gkg-empty">
          <span>图谱暂时没读出来：{error}</span>
        </div>
      ) : visibleNodes.length === 0 ? (
        <div className="gkg-empty">
          <Sparkles size={26} />
          <strong>图谱还没有可展示的节点</strong>
          <span className="small muted">随着你和秘书对话或导入资料，人物、机构、项目、领域和地点会自动在这里连成网。</span>
        </div>
      ) : (
        <svg
          ref={svgRef}
          className="gkg-svg"
          viewBox={`0 0 ${VB_W} ${VB_H}`}
          preserveAspectRatio="xMidYMid meet"
          role="img"
          aria-label="全景交互知识图谱"
          onPointerDown={onCanvasPointerDown}
          onPointerMove={onPointerMove}
          onPointerUp={onPointerUp}
          onPointerCancel={onPointerUp}
        >
          <defs>
            <marker id="gkg-arrow-fact" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
              <path d="M 0 1 L 10 5 L 0 9 z" fill="#059669" />
            </marker>
            <marker id="gkg-arrow-rel" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
              <path d="M 0 1 L 10 5 L 0 9 z" fill="#2563eb" />
            </marker>
            <marker id="gkg-arrow-sel" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
              <path d="M 0 1 L 10 5 L 0 9 z" fill="#0d9488" />
            </marker>
            <marker id="gkg-arrow-hyp" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
              <path d="M 0 1 L 10 5 L 0 9 z" fill="#7c3aed" />
            </marker>
            <marker id="gkg-arrow-path" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
              <path d="M 0 1 L 10 5 L 0 9 z" fill="#f59e0b" />
            </marker>
            <filter id="gkg-chip-glow" x="-30%" y="-30%" width="160%" height="160%">
              <feGaussianBlur stdDeviation="2.2" result="blur" />
              <feMerge>
                <feMergeNode in="blur" />
                <feMergeNode in="SourceGraphic" />
              </feMerge>
            </filter>
          </defs>

          <g transform={`translate(${pan.x}, ${pan.y}) scale(${zoom})`}>
            {!subgraph && zoom <= 1.3 && (
              <CommunityBadgeLayer badges={communityBadges} focusKey={focusKey} />
            )}

            <EdgeLayer
              visibleEdges={visibleEdges}
              nodeByKey={nodeByKey}
              activeMaxWeight={activeMaxWeight}
              showAllEdges={showAllEdges}
              subgraphActive={Boolean(subgraph)}
              focusKey={focusKey}
              pathResultFound={pathResultFound}
              pathEdgePairs={pathEdgePairs}
              selectedEdgeKey={selectedEdgeKey}
              zoom={zoom}
              onSelectEdge={onSelectEdge}
            />

            <NodeLayer
              visibleNodes={visibleNodes}
              selectedKey={selectedKey}
              hoveredKey={hoveredKey}
              focusKey={focusKey}
              focusNeighbors={focusNeighbors}
              pathResultFound={pathResultFound}
              pathNodeKeys={pathNodeKeys}
              collapseChildren={collapseChildren}
              visibleLabelMap={visibleLabelMap}
              onNodePointerDown={onNodePointerDown}
              onHoverKey={onHoverKey}
            />
          </g>
        </svg>
      )}

      {selectedEdge && (
        <GraphEdgeSheet
          edge={selectedEdge}
          sourceNode={nodeByKey.get(selectedEdge.source)}
          targetNode={nodeByKey.get(selectedEdge.target)}
          onClose={() => onSelectEdge(null)}
          onFocusNode={(k) => onFlyToNode(k)}
          onFindPath={(a, b) => {
            onSelectEdge(null)
            onRunPathSearch(a, b)
          }}
          onOpenInsights={() => {
            onSelectEdge(null)
            onOpenInsights()
          }}
          onOpenMemory={onOpenMemory}
          onMutated={onMutated}
        />
      )}

      <div className="gkg-hud-controls" role="group" aria-label="图谱缩放与全屏控制">
        <button type="button" className="gkg-ctrl-btn" aria-label="缩小图谱" onClick={onZoomOut}>
          <Minus size={15} />
        </button>
        <span className="gkg-zoom-pct">{Math.round(zoom * 100)}%</span>
        <button type="button" className="gkg-ctrl-btn" aria-label="放大图谱" onClick={onZoomIn}>
          <Plus size={15} />
        </button>
        <button type="button" className="gkg-ctrl-btn" aria-label="重置视角" title="重置视角" onClick={onResetCamera}>
          <RotateCcw size={14} />
        </button>
        <button
          type="button"
          className="gkg-ctrl-btn"
          aria-label={fullscreen ? '退出全屏' : '沉浸全屏'}
          title={fullscreen ? '退出全屏' : '沉浸全屏'}
          onClick={onToggleFullscreen}
        >
          {fullscreen ? <Minimize2 size={14} /> : <Maximize2 size={14} />}
        </button>
      </div>

      {!subgraph && months.length >= 2 && !selectedEdge && (
        <div className="gkg-time-scrubber" role="group" aria-label="知识图谱时间演化回放">
          <CalendarClock size={13} aria-hidden />
          <span className="gkg-time-lbl">{untilMonth ? `截至 ${untilMonth}` : '全时段'}</span>
          <input
            type="range"
            aria-label="选择截止月份"
            min={0}
            max={months.length}
            value={monthIndex < 0 ? months.length : monthIndex}
            onChange={(e) => {
              const idx = Number(e.target.value)
              onUntilMonthChange(idx >= months.length ? '' : months[idx])
            }}
          />
          {untilMonth && (
            <button type="button" className="gkg-mini-clear" onClick={() => onUntilMonthChange('')}>
              全部
            </button>
          )}
        </div>
      )}

      <div className="gkg-hint">点击节点展开档案 · 点击连线看证据 · 展开全库案板看 1–2 跳关联</div>
    </>
  )
}
