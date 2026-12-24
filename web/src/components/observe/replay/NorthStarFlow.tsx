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
  type FlowToolChip,
  type SecondaryToolCategory,
} from './northStarData'
import { NorthStarConnectors } from './NorthStarConnectors'
import type { ObserveReplayBundle } from './types'
import './northStar.css'

function stateClass(s: FlowStepState): string {
  return ` ns-${s}`
}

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
  onOpenList: (key: 'jev' | 'tools' | 'self' | 'assembly' | 'data') => void
  children?: ReactNode
}) {
  const [boardEl, setBoardEl] = useState<HTMLDivElement | null>(null)
  const vm = deriveNorthStarView(bundle, frame, prepared, selectedId, answer)
  const st = vm.stageState
  const maxChips = 10
  const visibleChips = vm.retrieval.chips.slice(0, maxChips)
  const hiddenChips = Math.max(0, vm.retrieval.chips.length - maxChips)
  const jevKeptItems = vm.jev.items.filter((i) => i.verdict === 'keep' || i.verdict === 'open')

  const renderToolChips = (items: FlowToolChip[]) =>
    items.length === 0 ? null : (
      <div className="ns-tool-chips">
        {items.map((t) => (
          <button
            key={t.id}
            type="button"
            className={
              'ns-tool-chip' +
              (t.visible ? ' is-lit' : '') +
              (t.selected ? ' is-selected' : '') +
              (t.error ? ' is-error' : '')
            }
            disabled={!t.nodeId}
            onClick={() => t.nodeId && onSelect(t.nodeId)}
            title={`${t.label} · R${t.round}${t.durationMs ? ` · ${formatReplayMs(t.durationMs)}` : ''}`}
          >
            <span className="ns-tool-round">R{t.round}</span>
            <span>{t.label}</span>
            {t.countKnown && <em>{t.count}</em>}
            {t.durationMs > 0 && <small>{formatReplayMs(t.durationMs)}</small>}
          </button>
        ))}
      </div>
    )

  const hasCat = (cat: SecondaryToolCategory) => vm.rn.byCategory[cat].length > 0
  const layoutKey = `${bundle.id}:${vm.retrieval.totalCount}:${jevKeptItems.length}:${vm.rn.totalCalls}:${vm.graphCore.nodes.length}`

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

          {/* Measured board with live orthogonal SVG connectors */}
          <div ref={setBoardEl} className="ns-board">
            <NorthStarConnectors
              boardEl={boardEl}
              layoutKey={layoutKey}
              state={{
                expand: st.expand,
                sieve: st.sieve,
                assemble: st.assemble,
                rounds: st.rounds,
                hasRN: vm.rn.hasRN,
                finalReady: vm.finalAnswer.ready,
                selfActive: vm.prefix.selfMode !== 'none',
                candidatesLabel:
                  vm.jev.candidates > 0 ? `${vm.jev.candidates} 条候选记忆` : '最多 16 条候选记忆',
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
                  <div data-ns-anchor="question" className={'ns-question-pill' + stateClass(st.origin)}>
                    <span className="ns-question-icon" aria-hidden="true">
                      <Sparkles size={15} />
                    </span>
                    <div className="ns-question-text">
                      <strong>用户问题</strong>
                      <span title={vm.question}>{vm.question}</span>
                    </div>
                  </div>
                </div>

                {/* Two-Column R1 Grid */}
                <div className="ns-r1-grid">
                  {/* LEFT COLUMN: Retrieval -> Results -> Graph Core -> JEV */}
                  <div className="ns-col-left">
                    {/* 1. Hybrid Retrieval */}
                    <div data-ns-anchor="retrieval" className={'ns-card ns-card-retrieval' + stateClass(st.expand)}>
                      <div className="ns-card-head">
                        <span className="ns-icon-tile ns-tile-teal">
                          <AudioWaveform size={15} />
                        </span>
                        <div>
                          <div className="ns-card-title">混合检索（向量 + 全文）</div>
                          <div className="ns-card-sub">
                            找出语义与关键词相近的记忆
                            {vm.retrieval.vectorCount > 0 ? ` · 向量语义 ${vm.retrieval.vectorCount} 条` : ''}
                          </div>
                        </div>
                      </div>
                    </div>

                    {/* 2. Retrieval Results Strip */}
                    <div data-ns-anchor="results" className={'ns-card ns-card-results' + stateClass(st.expand)}>
                      <div className="ns-results-head">
                        <strong>检索命中结果</strong>
                        <span>{vm.retrieval.totalCount} 条</span>
                      </div>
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

                    {/* 3. Structured Memory / Graph Core */}
                    <div data-ns-anchor="graph" className={'ns-card ns-card-graph' + stateClass(st.expand)}>
                      <div className="ns-card-head ns-head-between">
                        <div>
                          <div className="ns-card-title">结构化记忆</div>
                          <div className="ns-card-sub">沿记忆图谱寻找直接和间接关联</div>
                        </div>
                        <span className="ns-core-tag">联想 Core</span>
                      </div>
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
                                <text x={n.x} y={n.y < 46 ? n.y - 11 : n.y + 16} className="ns-mg-label">
                                  {n.label.length > 7 ? n.label.slice(0, 6) + '…' : n.label}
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
                            ? `沿关系展开 ${vm.graphCore.hopCount} 条图谱联想`
                            : '本轮无多跳关系扩展（仅直接命中）'}
                        </span>
                        {vm.privacy.blocks.length > 0 && (
                          <button
                            type="button"
                            className={'ns-privacy-pill' + stateClass(st.guard)}
                            onClick={() => onOpenList('data')}
                          >
                            <Lock size={12} />
                            隐私锁拦截 {vm.privacy.totalBlocked}
                          </button>
                        )}
                      </div>
                    </div>

                    {/* 4. JEV Card (R1 Only) */}
                    <div data-ns-anchor="jev" className={'ns-card ns-card-jev' + stateClass(st.sieve)}>
                      <div className="ns-card-head ns-head-between">
                        <div className="ns-card-head">
                          <span className="ns-icon-tile ns-tile-emerald">
                            <Layers size={15} />
                          </span>
                          <div>
                            <div className="ns-card-title">
                              JEV <span className="ns-pill-r1only">仅限首轮</span>
                            </div>
                            <div className="ns-card-sub">摘要 ≤ 6 条 · 原文 ≤ 2 份</div>
                          </div>
                        </div>
                        <button type="button" className="ns-link-btn" onClick={() => onOpenList('jev')}>
                          明细
                        </button>
                      </div>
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
                        onClick={() => onOpenList('assembly')}
                        title="查看结构化目录与交接摘要分段"
                      >
                        <strong>结构化目录 · 摘要</strong>
                        <span>
                          {vm.prefix.directoryEntities > 0
                            ? `${vm.prefix.directoryEntities} 个定位实体`
                            : '定位条目 · 概览要点'}
                        </span>
                        <small>{formatBytesCompact(vm.prefix.directoryBytes)}</small>
                      </button>
                      <button
                        type="button"
                        data-ns-anchor="prefix-ctx"
                        className="ns-prefix-card"
                        onClick={() => onOpenList('assembly')}
                      >
                        <strong>上下文</strong>
                        <span>Context</span>
                        <small>{formatBytesCompact(vm.prefix.contextBytes)}</small>
                      </button>
                      <button
                        type="button"
                        data-ns-anchor="prefix-prompt"
                        className="ns-prefix-card"
                        onClick={() => onOpenList('assembly')}
                      >
                        <strong>提示词</strong>
                        <span>Prompt</span>
                        <small>
                          {formatBytesCompact(vm.prefix.promptBytes)}
                          {vm.prefix.cacheHitPct !== null ? ` · 缓存 ${vm.prefix.cacheHitPct}%` : ''}
                        </small>
                      </button>
                    </div>

                    {/* Mid zone: SVG blue collector trunk runs down center; dashed Self-Memory plugs in from the right */}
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
                        <strong>AI 自我记忆</strong>
                        <span>
                          {vm.prefix.selfMode === 'tail'
                            ? `心境摘要已注入 (${vm.prefix.selfCount})`
                            : vm.prefix.selfMode === 'tool'
                              ? `RN 按需翻阅 (${vm.prefix.selfCount})`
                              : 'Self-memory · 本轮未触发'}
                        </span>
                      </button>
                    </div>

                    {/* R1 Inference Card aligned across from JEV */}
                    <button
                      type="button"
                      data-ns-anchor="r1-infer"
                      className={'ns-card ns-card-r1-infer' + stateClass(st.assemble)}
                      onClick={() =>
                        vm.r1.roundNodeId ? onSelect(vm.r1.roundNodeId) : onOpenList('assembly')
                      }
                    >
                      <div className="ns-card-head">
                        <span className="ns-icon-tile ns-tile-blue">
                          <FileText size={16} />
                        </span>
                        <div>
                          <div className="ns-card-title">首轮推理 Inference</div>
                          <div className="ns-card-sub">
                            {vm.r1.model} · 确认送入 {vm.r1.deliveredCount} 条记忆
                            {vm.r1.durationMs > 0 ? ` · ${formatReplayMs(vm.r1.durationMs)}` : ''}
                          </div>
                        </div>
                      </div>
                    </button>
                  </div>
                </div>
              </section>

              {/* RN Loop + Final Answer Row */}
              <div className="ns-decision-row">
                <button
                  type="button"
                  data-ns-anchor="rn"
                  className={'ns-card ns-card-rn' + (vm.rn.hasRN ? stateClass(st.rounds) : ' ns-skipped')}
                  onClick={() => onOpenList('tools')}
                >
                  <div className="ns-card-head">
                    <span className="ns-badge-rn">RN</span>
                    <div>
                      <div className="ns-card-title">第 N 轮推理</div>
                      <div className="ns-card-sub">
                        {vm.rn.hasRN
                          ? `${vm.rn.roundCount > 2 ? `Round 2–${vm.rn.roundCount}` : 'Round 2'} · Agent Loop · 当前 R${vm.rn.activeRound}`
                          : '本轮首轮直接完成，未进入 RN'}
                      </div>
                    </div>
                  </div>
                </button>

                <div data-ns-anchor="final" className={'ns-final-pill' + (vm.finalAnswer.ready ? ' is-lit' : '')}>
                  <CheckCircle2 size={18} />
                  <div>
                    <strong>最终答案 Final Answer</strong>
                    <span>{vm.finalAnswer.preview || vm.finalAnswer.status}</span>
                  </div>
                </div>
              </div>

              {/* Bottom Secondary Query Workbench */}
              <section
                data-ns-anchor="secondary"
                className={'ns-secondary-box' + (vm.rn.hasRN ? stateClass(st.rounds) : ' ns-skipped')}
                aria-label="二次查询"
              >
                <div className="ns-secondary-head">
                  <div className="ns-secondary-title">
                    <span className="ns-icon-tile ns-tile-amber">
                      <Search size={14} />
                    </span>
                    <strong>二次查询</strong>
                  </div>
                  <div className="ns-secondary-budget">
                    <span>RN 上限 6 轮 · 14 次工具调用 · 28 KB</span>
                    {vm.rn.totalCalls > 0 && (
                      <b>
                        本轮 {vm.rn.roundCount} 轮 · {vm.rn.totalCalls} 次 ·{' '}
                        {formatBytesCompact(vm.rn.totalOutputBytes)}
                      </b>
                    )}
                  </div>
                </div>

                <div className="ns-secondary-grid">
                  <div className={'ns-sec-tile' + (hasCat('vector') ? ' is-used' : '')}>
                    <div className="ns-sec-label">
                      <AudioWaveform size={14} />
                      <strong>向量 / 档案检索</strong>
                    </div>
                    <p>AI 生成查询词，检索语义相近的记忆与来源</p>
                    {renderToolChips(vm.rn.byCategory.vector)}
                  </div>

                  <div className={'ns-sec-tile' + (hasCat('structured') ? ' is-used' : '')}>
                    <div className="ns-sec-label">
                      <Tag size={14} />
                      <strong>结构化 / 图谱检索</strong>
                    </div>
                    <p>AI 指定实体、图谱关系、目录与日程精准筛选</p>
                    {renderToolChips(vm.rn.byCategory.structured)}
                  </div>
                </div>

                <div className="ns-secondary-foot">
                  <div className={'ns-sec-mini' + (hasCat('source') ? ' is-used' : '')}>
                    <div className="ns-sec-label">
                      <FileText size={13} />
                      <span>通过指针查阅原文 / 日记</span>
                    </div>
                    {renderToolChips(vm.rn.byCategory.source)}
                  </div>
                  <div className={'ns-sec-mini' + (hasCat('web') ? ' is-used' : '')}>
                    <div className="ns-sec-label">
                      <Globe size={13} />
                      <span>网络检索 / X / 邮件</span>
                    </div>
                    {renderToolChips(vm.rn.byCategory.web)}
                  </div>
                  <div className={'ns-sec-mini' + (hasCat('other') ? ' is-used' : '')}>
                    <div className="ns-sec-label">
                      <span>··· 其他查询方式</span>
                    </div>
                    {renderToolChips(vm.rn.byCategory.other)}
                  </div>
                </div>
              </section>
            </div>
          </div>

          {cache && <div className="ns-cache-bar">{cache}</div>}
        </div>
      </div>

      {children}
    </div>
  )
}
