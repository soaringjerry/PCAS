import { overlaps, type MapSize } from './graphFocus'
import { memo, type PointerEvent, type RefObject } from 'react'
import {
  ArrowLeft,
  CalendarClock,
  Compass,
  Maximize2,
  Minimize2,
  Minus,
  Moon,
  Plus,
  RotateCcw,
  Sparkles,
  Sun,
} from 'lucide-react'
import { Spinner } from '../ui'
import { GraphEdgeSheet } from '../GraphEdgeSheet'
import {
  KIND_META,
  curvedEdgeGeometry,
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
        <g key={`comm-${cb.id}`} transform={`translate(${cb.x}, ${cb.y})`} opacity={focusKey ? 0 : 1}>
          <text
            textAnchor="middle"
            fontSize={11.5}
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
  visibleLabelMap,
  secondEdges,
  showSecond,
  focusKey,
  pathResultFound,
  pathEdgeKeys,
  selectedEdgeKey,
  zoom,
  onSelectEdge,
}: {
  visibleEdges: KnowledgeGraphEdge[]
  nodeByKey: Map<string, PositionedNode>
  activeMaxWeight: number
  showAllEdges: boolean
  visibleLabelMap: Map<string, LabelSpec>
  secondEdges: Set<string>
  showSecond: boolean
  focusKey: string
  pathResultFound: boolean
  pathEdgeKeys: Set<string>
  selectedEdgeKey: string
  zoom: number
  onSelectEdge: (edge: KnowledgeGraphEdge | null) => void
}) {
  const occupied = Array.from(nodeByKey.values()).flatMap(n => {
    const boxes = [{ x: n.x, y: n.y, w: n.r * 2 + 6, h: n.r * 2 + 6 }]
    const label = visibleLabelMap.get(n.key)
    if (label) boxes.push({ x: n.x + label.x, y: n.y + label.y, w: estimateTextWidth(label.text, label.fontSize) + 6, h: label.fontSize * 1.4 })
    return boxes
  })
  const labels: React.ReactNode[] = []
  return (
    <>
      {visibleEdges.map((edge) => {
        const a = nodeByKey.get(edge.source)
        const b = nodeByKey.get(edge.target)
        if (!a || !b) return null
        const uniq = edgeUniqueKey(edge)
        const isPathEdge = pathEdgeKeys.has(uniq)
        const isEdgeSelected = selectedEdgeKey !== '' && selectedEdgeKey === uniq
        const isLit = isPathEdge || isEdgeSelected || (!pathResultFound && focusKey !== '' && (edge.source === focusKey || edge.target === focusKey))
        const isOuter = showSecond && secondEdges.has(uniq)
        const isDim = !isLit && !isOuter && (pathResultFound || Boolean(focusKey))
        const isHierarchy = edge.kind === 'hierarchy'
        const isRelation = edge.kind === 'relation'
        const isFact = isRelation && edge.epistemicTier === 'fact'
        const isInferred = isRelation && edge.epistemicTier === 'inferred'
        const isSelector = edge.kind === 'selector'
        const isHypothesis = edge.kind === 'hypothesis' || edge.epistemicTier === 'hypothesis'
        const isConversation = edge.kind === 'conversation'
        const isDirectional = isRelation || isSelector || isHypothesis || isPathEdge
        const wRatio = Math.log1p(edge.weight) / Math.log1p(activeMaxWeight)
        const baseWidth = isPathEdge ? 2.3 : isLit ? 1.8 : isDirectional ? 1.4 : .7 + wRatio * 1
        const strokeWidth = baseWidth / Math.sqrt(Math.max(.65, zoom))
        const opacity = isLit ? .9
          : isDirectional ? .65
          : isHierarchy ? .52
          : showAllEdges ? .14 + wRatio * .21
          : .22 + wRatio * .25

        const geom = curvedEdgeGeometry(
          a.x,
          a.y,
          b.x,
          b.y,
          b.r,
          hashSeed(uniq),
          isDirectional,
        )
        const marker = isPathEdge ? 'path' : isHypothesis ? 'hypothesis' : isLit ? 'accent' : isFact || isSelector ? 'fact' : 'relation'
        const markerEnd = isDirectional ? 'url(#gkg-arrow-' + marker + ')' : undefined

        const labelSize = 11.5 / zoom ** .84
        const label = (edge.label ?? '').slice(0, 24)
        const box = { x: geom.lx, y: geom.ly, w: estimateTextWidth(label, labelSize) + 12 / zoom, h: labelSize * 1.75 }
        const showVerbPill = label && (isEdgeSelected || (isLit && labels.length < 6 && !occupied.some(other => overlaps(box, other))))
        if (showVerbPill) {
          occupied.push(box)
          labels.push(
              <g key={uniq}
                transform={`translate(${geom.lx.toFixed(1)}, ${geom.ly.toFixed(1)})`}
                className="gkg-edge-pill-g"
                role="button" tabIndex={0}
                aria-label={a.name + ' · ' + edge.label + ' · ' + b.name}
                onKeyDown={e => {
                  if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); onSelectEdge(edge) }
                }}
                onClick={(ev) => {
                  ev.stopPropagation()
                  onSelectEdge(edge)
                }}
              >
                <rect
                  x={-box.w / 2}
                  y={-box.h / 2}
                  width={box.w}
                  height={box.h}
                  rx={4 / zoom}
                  className={`gkg-edge-pill-bg${isHypothesis ? ' hypothesis' : isFact ? ' fact' : isSelector ? ' selector' : isPathEdge ? ' path' : ''}`}
                />
                <text
                  textAnchor="middle"
                  dominantBaseline="central"
                  fontSize={labelSize}
                  fontWeight={600}
                  className={`gkg-edge-pill-txt${isHypothesis ? ' hypothesis' : ''}`}
                >
                  {label}
                </text>
              </g>
          )
        }

        return (
          <g key={uniq}>
            <path
              d={geom.d}
              fill="none"
              className={`gkg-edge${isHierarchy ? ' hierarchy' : ''}${isRelation ? ' relation' : ''}${isFact ? ' fact' : ''}${isInferred ? ' inferred' : ''}${isSelector ? ' selector' : ''}${isHypothesis ? ' hypothesis' : ''}${isConversation ? ' conversation' : ''}${isPathEdge ? ' path-lit' : ''}${isLit ? ' lit' : isOuter ? ' secondary' : isDim ? ' dim' : ''}`}
              strokeWidth={strokeWidth}
              strokeDasharray={isHypothesis ? '6 4' : isConversation ? '3 4' : undefined}
              markerEnd={markerEnd}
              opacity={opacity}
            />
            <path
              d={geom.d}
              fill="none"
              stroke="transparent"
              strokeWidth={Math.max(8, 10 / Math.sqrt(Math.max(0.6, zoom)))}
              className="gkg-edge-hit"
              onClick={(ev) => {
                ev.stopPropagation()
                onSelectEdge(edge)
              }}
            >
              <title>{`${a.name} — ${edge.label || edge.relationType || '关联'} → ${b.name}`}</title>
            </path>
          </g>
        )
      })}
      {labels}
    </>
  )
})

const NodeLayer = memo(function NodeLayer({
  visibleNodes,
  selectedKey,
  hoveredKey,
  focusKey,
  focusNeighbors,
  showSecond,
  secondNeighbors,
  onFlyToNode,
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
  showSecond: boolean
  secondNeighbors: Set<string>
  onFlyToNode: (key: string) => void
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
        const outer = showSecond && secondNeighbors.has(n.key)
        const isDim = !isHovered && !isSelected && ((pathResultFound && !isPathNode) || (!pathResultFound && focusKey !== '' && !isNeighbor && !outer))
        const color = isPathNode ? 'var(--map-path)' : meta.color
        const labelSpec = visibleLabelMap.get(n.key)
        return (
          <g
            key={n.key}
            className={`gkg-node${isSelected ? ' selected' : ''}${isDim ? ' dim' : outer ? ' secondary' : ''}`}
            data-hop={n.key === focusKey ? 0 : isNeighbor ? 1 : outer ? 2 : undefined}
            tabIndex={0}
            role="button"
            aria-pressed={isSelected}
            aria-label={n.name + ' · ' + meta.label + ' · ' + n.count + ' 条记忆'}
            onFocus={() => onHoverKey(n.key)}
            onBlur={() => onHoverKey('')}
            onKeyDown={e => {
              if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); onFlyToNode(n.key) }
            }}
            transform={`translate(${n.x}, ${n.y})`}
            onPointerDown={(e) => onNodePointerDown(e, n)}
            onMouseEnter={e => { if (!e.buttons) onHoverKey(n.key) }}
            onMouseLeave={() => onHoverKey('')}
          >
            <title>{`${n.name}（${meta.label}${n.parentName ? ' · 属于 ' + n.parentName : ''} · ${n.count} 条记忆 · ${n.degree} 条关联）`}</title>
            <circle r={Math.max(12, n.r + 3)} fill="transparent" />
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
            {(isSelected || isHovered || isPathNode) && (
              <circle r={n.r + (n.hasAlert ? 9 : 3)} fill="none" stroke={color} strokeWidth={1.5} />
            )}
            <circle className="gkg-node-circle" r={n.r} fill={color} stroke="var(--map-surface)" strokeWidth={1.3} />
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
                x={labelSpec.x}
                y={labelSpec.y}
                dominantBaseline="central"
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
  plotRef: RefObject<HTMLDivElement | null>
  size: MapSize
  secondNeighbors: Set<string>
  secondEdges: Set<string>
  showSecond: boolean
  onToggleTwoHops: () => void
  onClearSelection: () => void
  onNudge: (x: number, y: number) => void
  svgRef: RefObject<SVGSVGElement | null>
  darkStage: boolean
  onToggleDarkStage: () => void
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
  pathEdgeKeys: Set<string>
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
  plotRef, size, secondNeighbors, secondEdges, showSecond, onToggleTwoHops, onClearSelection, onNudge,
  svgRef,
  darkStage,
  onToggleDarkStage,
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
  pathEdgeKeys,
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
      <div className="gkg-lens">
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
          {selectedKey && focusKey && !pathResultFound ? (
            <>
              <strong className="gkg-current-name">{nodeByKey.get(selectedKey)?.name}</strong>
              <span>一跳 <strong>{Math.max(0, focusNeighbors.size - 1)}</strong></span>
              <button type="button" aria-pressed={showSecond} className="gkg-toggle-outer"
                title="切换当前图中的二度关联" onClick={onToggleTwoHops}>二跳 {secondNeighbors.size}</button>
            </>
          ) : (
            <>
              <span><strong>{visibleNodes.length}</strong> / {data.totalNodes} 节点</span>
              <span><strong>{visibleEdges.length}</strong> 条{showAllEdges ? '连线' : '主干连线'}</span>
              <span className="gkg-metric-extra"><strong>{data.stats.totalMemories}</strong> 条记忆</span>
            </>
          )}
        </div>
      ) : null}

      {subgraphError && (
        <div className="gkg-hover-pill" role="alert" style={{ borderColor: 'var(--red)', color: 'var(--red)' }}>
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

      <div ref={plotRef} className="gkg-plot">
      {loading && !data ? (
        <div className="gkg-empty">
          <Spinner />
          <span>正在加载知识图谱…</span>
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
          viewBox={`0 0 ${size.width} ${size.height}`}
          tabIndex={0}
          onKeyDown={e => {
            if (e.key === 'Escape' && (selectedEdge || selectedKey)) {
              e.stopPropagation()
              if (selectedEdge) onSelectEdge(null)
              else onClearSelection()
            }
            if (e.ctrlKey || e.metaKey || e.altKey) return
            switch (e.key) {
              case 'ArrowLeft': onNudge(44, 0); break
              case 'ArrowRight': onNudge(-44, 0); break
              case 'ArrowUp': onNudge(0, 44); break
              case 'ArrowDown': onNudge(0, -44); break
              case '+': case '=': onZoomIn(); break
              case '-': onZoomOut(); break
              case '0': onResetCamera(); break
              default: return
            }
            e.preventDefault()
          }}
          preserveAspectRatio="xMidYMid meet"
          role="img"
          aria-label="全景交互知识图谱"
          onPointerDown={onCanvasPointerDown}
          onPointerMove={onPointerMove}
          onPointerUp={onPointerUp}
          onPointerCancel={onPointerUp}
        >
          <defs>
            {['accent', 'relation', 'fact', 'hypothesis', 'path'].map(key => (
              <marker key={key} id={'gkg-arrow-' + key} viewBox="0 0 10 10" refX="8" refY="5"
                markerWidth="5" markerHeight="5" orient="auto-start-reverse">
                <path d="M 0 1 L 10 5 L 0 9 z" fill={'var(--map-' + key + ')'} />
              </marker>
            ))}
          </defs>

          <g transform={`translate(${pan.x}, ${pan.y}) scale(${zoom})`}>
            {!subgraph && !pathResultFound && zoom <= 1.3 && (
              <CommunityBadgeLayer badges={communityBadges} focusKey={focusKey} />
            )}

            <EdgeLayer
              visibleEdges={visibleEdges}
              nodeByKey={nodeByKey}
              activeMaxWeight={activeMaxWeight}
              showAllEdges={showAllEdges}
              visibleLabelMap={visibleLabelMap}
              secondEdges={secondEdges}
              showSecond={showSecond}
              focusKey={focusKey}
              pathResultFound={pathResultFound}
              pathEdgeKeys={pathEdgeKeys}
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
              onFlyToNode={onFlyToNode}
              showSecond={showSecond}
              secondNeighbors={secondNeighbors}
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

      </div>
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
          aria-label={darkStage ? '切换浅色画布' : '切换深色画布'}
          title={darkStage ? '切换浅色画布' : '切换深色画布'}
          onClick={onToggleDarkStage}
        >
          {darkStage ? <Sun size={14} /> : <Moon size={14} />}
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

      <div className="gkg-hint">拖动节点或画布 · 点击连线查看证据</div>
      </div>
    </>
  )
}
