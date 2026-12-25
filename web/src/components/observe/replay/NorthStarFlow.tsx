import { useState, type ReactNode } from 'react'
import {
  AudioWaveform,
  CheckCircle2,
  FileText,
  Globe,
  Layers,
  Lock,
  Search,
  Sparkles,
  Tag,
} from 'lucide-react'
import { formatReplayMs, type PreparedReplay, type ReplayFrame } from './replayFrame'
import {
  deriveNorthStarView,
  formatBytesCompact,
  type FlowStepState,
  type SecondaryToolCategory,
} from './northStarData'
import { NorthStarConnectors } from './NorthStarConnectors'
import type { ObserveReplayBundle } from './types'
import './northStar.css'

function stateClass(s: FlowStepState): string {
  return ` ns-${s}`
}

function CategoryIcon({ category }: { category: SecondaryToolCategory }) {
  switch (category) {
    case 'vector':
      return <AudioWaveform size={13} />
    case 'structured':
      return <Tag size={13} />
    case 'source':
      return <FileText size={13} />
    case 'web':
      return <Globe size={13} />
    default:
      return <Search size={13} />
  }
}

export type NorthStarListKey =
  | 'retrieval'
  | 'graph'
  | 'jev'
  | 'tools'
  | 'self'
  | 'bp1'
  | 'bp2'
  | 'bp3'
  | 'assembly'
  | 'answer'
  | 'data'

export function NorthStarFlow({
  bundle,
  frame,
  prepared,
  playing,
  selectedId,
  answer,
  highlightDelivered,
  cache,
  onSelect,
  onOpenList,
  onOpenRoundInAssembly,
  children,
}: {
  bundle: ObserveReplayBundle
  frame: ReplayFrame
  prepared: PreparedReplay
  playing: boolean
  selectedId: string | null
  answer?: string
  highlightDelivered?: boolean
  cache?: ReactNode
  onSelect: (nodeId: string) => void
  onOpenList: (key: NorthStarListKey) => void
  onOpenRoundInAssembly?: (round: number) => void
  children?: ReactNode
}) {
  const [boardEl, setBoardEl] = useState<HTMLDivElement | null>(null)
  const vm = deriveNorthStarView(bundle, frame, prepared, selectedId, answer, playing)
  const st = vm.stageState
  const maxChips = 10
  const visibleChips = vm.retrieval.chips.slice(0, maxChips)
  const hiddenChips = Math.max(0, vm.retrieval.chips.length - maxChips)
  const jevKeptItems = vm.jev.items.filter((i) => i.verdict === 'keep' || i.verdict === 'open')

  const layoutKey = `${bundle.id}:${vm.retrieval.totalCount}:${jevKeptItems.length}:${vm.rn.rounds.length}:${vm.rn.totalCalls}:${vm.graphCore.nodes.length}`

  return (
    <div
      className={'ns-viewport' + (playing ? ' is-playing' : '') + (highlightDelivered ? ' is-focus-delivered' : '')}
      role="region"
      aria-label="记忆检索与多轮推理北极星视图"
    >
      <div className="ns-scroll">
        <div className="ns-canvas">
          {/* Legend */}
          <div className="ns-legend" aria-label="图例">
            <span className="ns-leg ns-leg-green">
              <i />
              记忆检索
            </span>
            <span className="ns-leg ns-leg-blue">
              <i />
              多轮推理
            </span>
            <span className="ns-leg ns-leg-orange">
              <i />
              按需查询
            </span>
            <span className="ns-leg ns-leg-purple">
              <i />
              结果回流
            </span>
          </div>

          {/* Measured board with live orthogonal SVG connectors + animated light pulses */}
          <div ref={setBoardEl} className="ns-board">
            <NorthStarConnectors
              boardEl={boardEl}
              layoutKey={layoutKey}
              state={{
                expand: st.expand,
                sieve: st.sieve,
                assemble: st.assemble,
                rounds: st.rounds,
                rnRounds: vm.rn.rounds,
                finalReady: vm.finalAnswer.ready,
                selfActive: vm.prefix.selfMode !== 'none',
                candidatesLabel:
                  vm.jev.candidates > 0
                    ? vm.jev.trimmedBeforeJev > 0
                      ? `送审 ${vm.jev.candidates} · 前置裁剪 ${vm.jev.trimmedBeforeJev}`
                      : `送审 ${vm.jev.candidates} 条`
                    : '直连',
                deliveredLabel: vm.r1.dynamicDeliveredCount > 0 ? `送入 ${vm.r1.dynamicDeliveredCount} 条` : '无新增',
                playing,
              }}
            />

            <div className="ns-board-content">
              {/* R1 第一轮 Container */}
              <section className="ns-r1-box" aria-label="R1 第一轮">
                <div className="ns-r1-head">
                  <span className="ns-badge-r1">R1</span>
                  <span className="ns-r1-title">第一轮</span>
                </div>

                {/* User Question Pill */}
                <div className="ns-question-row">
                  <button
                    type="button"
                    data-ns-anchor="question"
                    className={
                      'ns-question-pill' +
                      stateClass(st.origin) +
                      (vm.questionNodeId && selectedId === vm.questionNodeId ? ' is-selected' : '')
                    }
                    onClick={() => (vm.questionNodeId ? onSelect(vm.questionNodeId) : onOpenList('data'))}
                    title="点击查看提问详情与上下文"
                  >
                    <span className="ns-question-icon" aria-hidden="true">
                      <Sparkles size={15} />
                    </span>
                    <div className="ns-question-text">
                      <strong>用户问题</strong>
                      <span title={vm.question}>{vm.question}</span>
                    </div>
                  </button>
                </div>

                {/* Two-Column R1 Grid */}
                <div className="ns-r1-grid">
                  {/* LEFT COLUMN: Retrieval -> Results -> Graph Core -> JEV */}
                  <div className="ns-col-left">
                    <button
                      type="button"
                      data-ns-anchor="retrieval"
                      className={'ns-card ns-card-retrieval' + stateClass(st.expand)}
                      onClick={() => onOpenList('retrieval')}
                      title="点击查看全部检索命中记忆"
                    >
                      <div className="ns-card-head">
                        <span className="ns-icon-tile ns-tile-teal">
                          <AudioWaveform size={15} />
                        </span>
                        <div>
                          <div className="ns-card-title">混合检索</div>
                          <div className="ns-card-sub">
                            共召回 {vm.retrieval.totalCount} 条
                            {vm.retrieval.vectorCount > 0 || vm.graphCore.hopCount > 0
                              ? `（含${[
                                  vm.retrieval.vectorCount > 0 ? `向量 ${vm.retrieval.vectorCount}` : '',
                                  vm.graphCore.hopCount > 0 ? `图谱跳 ${vm.graphCore.hopCount}` : '',
                                ]
                                  .filter(Boolean)
                                  .join(' · ')}）`
                              : ''}
                          </div>
                        </div>
                      </div>
                    </button>

                    <div data-ns-anchor="results" className={'ns-card ns-card-results' + stateClass(st.expand)}>
                      <button
                        type="button"
                        className="ns-results-head ns-card-head-btn"
                        onClick={() => onOpenList('retrieval')}
                        title="点击查看全部检索结果明细"
                      >
                        <strong>检索命中结果</strong>
                        <span>
                          {vm.retrieval.visibleCount}/{vm.retrieval.totalCount} 条点亮
                        </span>
                      </button>
                      {visibleChips.length > 0 ? (
                        <div className="ns-chip-strip" aria-label="检索命中记忆">
                          {visibleChips.map((chip) => (
                            <button
                              key={chip.id}
                              type="button"
                              className={
                                'ns-num-chip' +
                                (chip.visible ? ' is-lit' : '') +
                                (chip.delivered ? ' is-delivered' : '') +
                                (chip.isHop ? ' is-hop' : '') +
                                (chip.selected ? ' is-selected' : '')
                              }
                              title={`${chip.alias ? `${chip.alias} · ` : ''}${chip.label}`}
                              onClick={() => onSelect(chip.id)}
                            >
                              {chip.index}
                            </button>
                          ))}
                          {hiddenChips > 0 && <span className="ns-chip-more">+{hiddenChips}</span>}
                        </div>
                      ) : (
                        <div className="ns-results-empty">本轮未命中动态检索记忆</div>
                      )}
                    </div>

                    <div data-ns-anchor="graph" className={'ns-card ns-card-graph' + stateClass(st.expand)}>
                      <button
                        type="button"
                        className="ns-card-head ns-head-between ns-card-head-btn"
                        onClick={() => onOpenList('graph')}
                        title="点击查看图谱联想展开的记忆列表"
                      >
                        <div>
                          <div className="ns-card-title">图谱联想</div>
                          <div className="ns-card-sub">
                            {vm.graphCore.hopCount > 0
                              ? `展开 ${vm.graphCore.hopCount} 条关系跳`
                              : '本轮无多跳扩展'}
                          </div>
                        </div>
                        <span className="ns-core-tag">Core</span>
                      </button>
                      <div className="ns-mini-graph-wrap">
                        {vm.graphCore.nodes.length > 0 ? (
                          <svg
                            className="ns-mini-graph"
                            viewBox="0 0 340 96"
                            role="img"
                            aria-label={`局部联想图谱：${vm.graphCore.nodes.length} 个节点，${vm.graphCore.hopCount} 条关联跳`}
                          >
                            {vm.graphCore.edges.map((e) => {
                              const mx = (e.x1 + e.x2) / 2
                              const my = (e.y1 + e.y2) / 2 - 12
                              return (
                                <path
                                  key={e.id}
                                  d={`M ${e.x1} ${e.y1} Q ${mx} ${my} ${e.x2} ${e.y2}`}
                                  fill="none"
                                  className={'ns-mg-edge' + (e.visible ? ' is-lit' : '')}
                                />
                              )
                            })}
                            {vm.graphCore.nodes.map((n) => (
                              <g
                                key={n.id}
                                className={
                                  'ns-mg-node' +
                                  (n.role === 'hop' ? ' is-hop' : ' is-seed') +
                                  (n.visible ? ' is-lit' : '') +
                                  (n.delivered ? ' is-delivered' : '') +
                                  (n.selected ? ' is-selected' : '')
                                }
                                onClick={() => onSelect(n.id)}
                              >
                                <title>{n.label}</title>
                                <circle cx={n.x} cy={n.y} r={n.role === 'seed' ? 6.5 : 5.5} />
                                <text x={n.x} y={n.role === 'seed' ? n.y - 11 : n.y + 16} className="ns-mg-label">
                                  {n.label.length > 5 ? n.label.slice(0, 5) + '…' : n.label}
                                </text>
                              </g>
                            ))}
                          </svg>
                        ) : (
                          <div className="ns-mini-empty">本轮未唤醒可关联的图谱记忆</div>
                        )}
                      </div>
                      <div className="ns-card-foot">
                        <span>
                          {vm.graphCore.hopCount > 0
                            ? `沿关系展开 ${vm.graphCore.hopCount} 条图谱联想（计入上方总召回）`
                            : '本轮无多跳关系扩展（仅直接命中）'}
                        </span>
                        {vm.privacy.blocks.length > 0 && (
                          <button
                            type="button"
                            className={'ns-privacy-pill' + stateClass(st.guard)}
                            onClick={() => (vm.guardNodeId ? onSelect(vm.guardNodeId) : onOpenList('data'))}
                            title="点击查看隐私锁拦截明细"
                          >
                            <Lock size={12} />
                            隐私锁拦截 {vm.privacy.totalBlocked}
                          </button>
                        )}
                      </div>
                    </div>

                    <div data-ns-anchor="jev" className={'ns-card ns-card-jev' + stateClass(st.sieve)}>
                      <button
                        type="button"
                        className="ns-card-head ns-head-between ns-card-head-btn"
                        onClick={() => onOpenList('jev')}
                        title="点击查看 JEV 筛选全部候选明细"
                      >
                        <div className="ns-card-head">
                          <span className="ns-icon-tile ns-tile-emerald">
                            <Layers size={15} />
                          </span>
                          <div>
                            <div className="ns-card-title">JEV 筛选</div>
                            <div className="ns-card-sub">
                              {vm.jev.candidates > 0
                                ? vm.jev.trimmedBeforeJev > 0
                                  ? `审阅 ${vm.jev.candidates} 条 · 前置裁剪 ${vm.jev.trimmedBeforeJev} 条`
                                  : `审阅 ${vm.jev.candidates} 条`
                                : '本轮跳过筛选'}
                            </div>
                          </div>
                        </div>
                        <span className="ns-link-btn">明细</span>
                      </button>
                      <div className="ns-jev-stats">
                        {vm.jev.candidates > 0 ? (
                          <>
                            <span className="ns-stat-keep">保留 {vm.jev.kept}</span>
                            <span className="ns-stat-open">调原文 {vm.jev.opened}</span>
                            <span className="ns-stat-drop">筛除 {vm.jev.dropped}</span>
                          </>
                        ) : (
                          <span className="ns-stat-muted">本轮候选较少，跳过 JEV 直接引用</span>
                        )}
                      </div>
                      {jevKeptItems.length > 0 && (
                        <div className="ns-jev-kept-list">
                          {jevKeptItems.slice(0, 6).map((item) => (
                            <button
                              key={item.id}
                              type="button"
                              className={
                                'ns-kept-pill' +
                                (item.verdict === 'open' ? ' is-open' : '') +
                                (item.selected ? ' is-selected' : '')
                              }
                              onClick={() => onSelect(item.id)}
                              title={item.label}
                            >
                              {item.alias && <b>{item.alias}</b>}
                              <span>{item.label}</span>
                            </button>
                          ))}
                        </div>
                      )}
                    </div>
                  </div>

                  {/* RIGHT COLUMN: Prefix 3 Cards -> Self Memory -> R1 Inference */}
                  <div className="ns-col-right">
                    <div className={'ns-prefix-row' + stateClass(st.assemble)}>
                      <button
                        type="button"
                        data-ns-anchor="prefix-dir"
                        className="ns-prefix-card"
                        onClick={() => onOpenList('bp2')}
                        title="点击查看 BP2 结构化目录与交接摘要"
                      >
                        <strong>目录 · 摘要</strong>
                        <span>BP2 静态底本</span>
                        <small>{formatBytesCompact(vm.prefix.directoryBytes)}</small>
                      </button>
                      <button
                        type="button"
                        data-ns-anchor="prefix-ctx"
                        className="ns-prefix-card"
                        onClick={() => onOpenList('bp3')}
                        title="点击查看 BP3 本对话历史分段"
                      >
                        <strong>对话历史</strong>
                        <span>BP3 上下文</span>
                        <small>{formatBytesCompact(vm.prefix.contextBytes)}</small>
                      </button>
                      <button
                        type="button"
                        data-ns-anchor="prefix-prompt"
                        className="ns-prefix-card"
                        onClick={() => onOpenList('bp1')}
                        title="点击查看 BP1 系统提示词与缓存状态"
                      >
                        <strong>系统提示词</strong>
                        <span>{vm.prefix.cacheHitPct !== null ? `缓存 ${vm.prefix.cacheHitPct}%` : 'BP1 指令'}</span>
                        <small>{formatBytesCompact(vm.prefix.promptBytes)}</small>
                      </button>
                    </div>

                    <div className="ns-merge-zone">
                      <button
                        type="button"
                        data-ns-anchor="self"
                        className={
                          'ns-self-card' +
                          (vm.prefix.selfMode !== 'none' ? ' is-active' : '') +
                          (vm.prefix.selfNodeId && selectedId === vm.prefix.selfNodeId ? ' is-selected' : '')
                        }
                        onClick={() =>
                          vm.prefix.selfNodeId ? onSelect(vm.prefix.selfNodeId) : onOpenList('self')
                        }
                      >
                        <strong>自我记忆</strong>
                        <span>
                          {vm.prefix.selfMode === 'tail'
                            ? `已注入 ${vm.prefix.selfCount} 条`
                            : vm.prefix.selfMode === 'tool'
                              ? `工具翻阅 ${vm.prefix.selfCount} 条`
                              : '本轮未触发'}
                        </span>
                      </button>
                    </div>

                    <button
                      type="button"
                      data-ns-anchor="r1-infer"
                      className={'ns-card ns-card-r1-infer' + stateClass(st.assemble)}
                      onClick={() =>
                        vm.r1.roundNodeId
                          ? onSelect(vm.r1.roundNodeId)
                          : vm.promptNodeId
                            ? onSelect(vm.promptNodeId)
                            : onOpenList('assembly')
                      }
                      title="点击查看首轮推理与提示词组装详情"
                    >
                      <div className="ns-card-head">
                        <span className="ns-icon-tile ns-tile-blue">
                          <FileText size={16} />
                        </span>
                        <div>
                          <div className="ns-card-title">首轮推理</div>
                          <div className="ns-card-sub">
                            {vm.r1.model}
                            {vm.r1.durationMs > 0 ? ` · ${formatReplayMs(vm.r1.durationMs)}` : ''}
                            {vm.r1.cacheHitPct !== null ? ` · 缓存 ${vm.r1.cacheHitPct}%` : ''}
                            {vm.r1.dynamicDeliveredCount > 0
                              ? ` · 动态召回 ${vm.r1.dynamicDeliveredCount} 条`
                              : ' · 仅常驻上下文'}
                          </div>
                        </div>
                      </div>
                    </button>
                  </div>
                </div>
              </section>

              {/* Dynamic Per-Round Agent Loop Cards (unfolds EVERY actual round!) */}
              {vm.rn.hasRN && (
                <section className="ns-rounds-stack" aria-label="多轮查证动态展开">
                  <div className="ns-rounds-banner">
                    <button
                      type="button"
                      className="ns-rounds-banner-left ns-banner-btn"
                      onClick={() => onOpenList('tools')}
                      title="点击查看全部逐轮查证与工具清单"
                    >
                      <span className="ns-badge-rn">多轮</span>
                      <strong>
                        {vm.rn.roundCount} 轮 · {vm.rn.totalCalls} 次工具
                        {vm.rn.totalOutputBytes > 0 ? ` · ${formatBytesCompact(vm.rn.totalOutputBytes)}` : ''}
                      </strong>
                    </button>
                  </div>

                  {vm.rn.rounds.map((rc, idx) => (
                    <article
                      key={`round-${rc.round}-${idx}`}
                      data-ns-anchor={`round-${idx}`}
                      className={
                        'ns-round-card' +
                        stateClass(rc.state) +
                        (rc.isSynthesisOnly ? ' is-synthesis' : '') +
                        (rc.nodeId && selectedId === rc.nodeId ? ' is-selected' : '')
                      }
                    >
                      <button
                        type="button"
                        className="ns-round-head ns-round-head-btn"
                        onClick={() => {
                          if (rc.nodeId) onSelect(rc.nodeId)
                          else if (onOpenRoundInAssembly) onOpenRoundInAssembly(rc.round)
                          else onOpenList('tools')
                        }}
                        title={`点击查看第 ${rc.round} 轮推理详情`}
                      >
                        <div className="ns-round-title-group">
                          <span className="ns-round-pill">{rc.badge}</span>
                          <strong>{rc.title}</strong>
                          <span className="ns-round-status">
                            {rc.state === 'active'
                              ? '正在执行'
                              : rc.state === 'done'
                                ? '已完成'
                                : '待到达'}
                          </span>
                        </div>
                        <div className="ns-round-meta">
                          {rc.tools.length > 0 && <span>派出 {rc.tools.length} 次工具</span>}
                          {rc.outputBytes > 0 && <span>{formatBytesCompact(rc.outputBytes)}</span>}
                          {rc.durationMs > 0 && <span>推理 {formatReplayMs(rc.durationMs)}</span>}
                          {rc.cacheHitPct !== null && <b>缓存 {rc.cacheHitPct}%</b>}
                        </div>
                      </button>

                      {rc.tools.length > 0 ? (
                        <div className="ns-round-tools-grid">
                          {rc.tools.map((t) => (
                            <button
                              key={t.id}
                              type="button"
                              className={
                                `ns-tool-card ns-cat-${t.category}` +
                                (t.visible ? ' is-lit' : '') +
                                (t.selected ? ' is-selected' : '') +
                                (t.error ? ' is-error' : '')
                              }
                              onClick={() => (t.nodeId ? onSelect(t.nodeId) : onOpenList('tools'))}
                              title={`点击查看「${t.label}」调用参数与返回结果`}
                            >
                              <div className="ns-tool-card-top">
                                <span className="ns-tool-cat-badge">
                                  <CategoryIcon category={t.category} />
                                  {t.categoryLabel}
                                </span>
                                {t.durationMs > 0 && <small>{formatReplayMs(t.durationMs)}</small>}
                              </div>
                              <div className="ns-tool-card-main">
                                <strong>{t.label}</strong>
                                <span>
                                  {t.countKnown ? `命中 ${t.count} 条` : '已执行'}
                                  {t.outputBytes > 0 ? ` · ${formatBytesCompact(t.outputBytes)}` : ''}
                                </span>
                              </div>
                            </button>
                          ))}
                        </div>
                      ) : (
                        <button
                          type="button"
                          className="ns-round-synth-note"
                          onClick={() => {
                            if (rc.nodeId) onSelect(rc.nodeId)
                            else if (onOpenRoundInAssembly) onOpenRoundInAssembly(rc.round)
                            else onOpenList('answer')
                          }}
                        >
                          本轮未再发起工具查询，基于前序回流证据完成最终综合推理。
                        </button>
                      )}
                    </article>
                  ))}
                </section>
              )}

              {/* Bottom Terminal Node: Final Answer */}
              <div className="ns-final-row">
                <button
                  type="button"
                  data-ns-anchor="final"
                  className={'ns-final-pill' + (vm.finalAnswer.ready ? ' is-lit' : '')}
                  onClick={() => onOpenList('answer')}
                  title="点击查看完整回答与送入主脑记忆明细"
                >
                  <CheckCircle2 size={18} />
                  <div>
                    <strong>
                      最终答案
                      {vm.finalAnswer.totalDurationMs > 0 && (
                        <small className="ns-final-dur"> · 总耗时 {formatReplayMs(vm.finalAnswer.totalDurationMs)}</small>
                      )}
                    </strong>
                    <span>{vm.finalAnswer.preview || vm.finalAnswer.status}</span>
                  </div>
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>

      {cache}
      {children}
    </div>
  )
}
