import { type ReactNode } from 'react'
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
  const vm = deriveNorthStarView(bundle, frame, prepared, selectedId, answer)
  const st = vm.stageState
  const maxChips = 12
  const visibleChips = vm.retrieval.chips.slice(0, maxChips)
  const hiddenChips = Math.max(0, vm.retrieval.chips.length - maxChips)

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

  return (
    <div
      className={'ns-viewport' + (playing ? ' is-playing' : '') + (highlightDelivered ? ' is-focus-delivered' : '')}
      role="region"
      aria-label="记忆检索与多轮推理北极星视图"
    >
      <div className="ns-scroll">
        <div className="ns-canvas">
          {/* Legend header */}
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

          <div className="ns-rail-layout">
            {/* Left vertical dashed rail: RN on-demand calls back to vector/structured retrieval */}
            <aside
              className={'ns-demand-rail' + (vm.rn.hasRN && st.rounds !== 'idle' ? ' is-lit' : '')}
              aria-hidden="true"
            >
              <div className="ns-demand-line" />
              <span className="ns-demand-tag">按需调用</span>
            </aside>

            <div className="ns-main-column">
              {/* R1 第一轮 Container */}
              <section className="ns-r1-box" aria-label="R1 第一轮">
                <div className="ns-r1-head">
                  <span className="ns-badge-r1">R1</span>
                  <span className="ns-r1-title">第一轮</span>
                </div>

                {/* User Question Pill */}
                <div className="ns-question-row">
                  <div className={'ns-question-pill' + stateClass(st.origin)}>
                    <span className="ns-question-icon" aria-hidden="true">
                      <Sparkles size={15} />
                    </span>
                    <div className="ns-question-text">
                      <strong>用户问题</strong>
                      <span title={vm.question}>{vm.question}</span>
                    </div>
                  </div>
                </div>

                {/* Split connectors from Question to Left (Retrieval) & Right (Prefix) */}
                <div className="ns-split-bars" aria-hidden="true">
                  <span className={'ns-bar-green' + stateClass(st.expand)} />
                  <span className={'ns-bar-blue' + stateClass(st.assemble)} />
                </div>

                {/* Two-Column R1 Core */}
                <div className="ns-r1-grid">
                  {/* LEFT COLUMN: Retrieval -> Results -> Graph Core -> Privacy -> JEV */}
                  <div className="ns-col-left">
                    {/* Hybrid Retrieval */}
                    <div className={'ns-card ns-card-retrieval' + stateClass(st.expand)}>
                      <div className="ns-card-head">
                        <span className="ns-icon-tile ns-tile-teal">
                          <AudioWaveform size={15} />
                        </span>
                        <div>
                          <div className="ns-card-title">混合检索（向量 + 全文）</div>
                          <div className="ns-card-sub">
                            命中 {vm.retrieval.totalCount} 条记忆
                            {vm.retrieval.vectorCount > 0 ? ` · 向量语义 ${vm.retrieval.vectorCount} 条` : ''}
                          </div>
                        </div>
                      </div>
                      {visibleChips.length > 0 && (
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
                      )}
                    </div>

                    <div className={'ns-arrow-down ns-arrow-green' + stateClass(st.expand)} aria-hidden="true" />

                    {/* Structured Memory / Graph Core */}
                    <div className={'ns-card ns-card-graph' + stateClass(st.expand)}>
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
                            viewBox="0 0 320 92"
                            role="img"
                            aria-label={`局部联想图谱：${vm.graphCore.nodes.length} 个节点，${vm.graphCore.hopCount} 条关联跳`}
                          >
                            {vm.graphCore.edges.map((e) => (
                              <line
                                key={e.id}
                                x1={e.x1}
                                y1={e.y1}
                                x2={e.x2}
                                y2={e.y2}
                                className={'ns-mg-edge' + (e.visible ? ' is-lit' : '')}
                              />
                            ))}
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
                                <text x={n.x} y={n.role === 'seed' ? n.y - 10 : n.y + 15} className="ns-mg-label">
                                  {n.label.length > 8 ? n.label.slice(0, 7) + '…' : n.label}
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
                            ? `已沿关系展开 ${vm.graphCore.hopCount} 条图谱联想`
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

                    <div className={'ns-arrow-down ns-arrow-green' + stateClass(st.sieve)}>
                      <span>
                        {vm.jev.candidates > 0 ? `${vm.jev.candidates} 条候选记忆` : '最多 16 条候选记忆'}
                      </span>
                    </div>

                    {/* JEV Card (R1 Only) */}
                    <div className={'ns-card ns-card-jev' + stateClass(st.sieve)}>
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
                      {vm.jev.items.filter((i) => i.verdict === 'keep' || i.verdict === 'open').length > 0 && (
                        <div className="ns-jev-kept-list">
                          {vm.jev.items
                            .filter((i) => i.verdict === 'keep' || i.verdict === 'open')
                            .slice(0, 6)
                            .map((item) => (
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

                  {/* RIGHT COLUMN: Directory/Summary + Context + Prompt + Self-memory -> R1 Inference */}
                  <div className="ns-col-right">
                    <div className={'ns-prefix-row' + stateClass(st.assemble)}>
                      <button
                        type="button"
                        className="ns-prefix-card"
                        onClick={() => onOpenList('assembly')}
                        title="查看提示词组装分段"
                      >
                        <strong>结构化目录 · 摘要</strong>
                        <span>
                          {vm.prefix.directoryEntities > 0
                            ? `${vm.prefix.directoryEntities} 个定位实体 · `
                            : ''}
                          {formatBytesCompact(vm.prefix.directoryBytes)}
                        </span>
                      </button>
                      <button
                        type="button"
                        className="ns-prefix-card"
                        onClick={() => onOpenList('assembly')}
                      >
                        <strong>上下文</strong>
                        <span>{formatBytesCompact(vm.prefix.contextBytes)}</span>
                      </button>
                      <button
                        type="button"
                        className="ns-prefix-card"
                        onClick={() => onOpenList('assembly')}
                      >
                        <strong>提示词</strong>
                        <span>
                          {formatBytesCompact(vm.prefix.promptBytes)}
                          {vm.prefix.cacheHitPct !== null ? ` · 缓存 ${vm.prefix.cacheHitPct}%` : ''}
                        </span>
                      </button>
                    </div>

                    <div className="ns-merge-lane">
                      <div className={'ns-arrow-down ns-arrow-blue ns-merge-trunk' + stateClass(st.assemble)}>
                        <span>合并输入</span>
                      </div>

                      {/* Dashed Self-Memory Card */}
                      <button
                        type="button"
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

                    {/* R1 Inference Card */}
                    <div className="ns-r1-infer-wrap">
                      <div className={'ns-side-feed ns-feed-green' + stateClass(st.assemble)} aria-hidden="true">
                        <span>所需记忆 →</span>
                      </div>
                      <button
                        type="button"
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
                </div>
              </section>

              {/* Transition from R1 -> RN (left) or Direct Answer (right) */}
              <div className="ns-mid-branches" aria-hidden="true">
                <div className={'ns-branch-rn' + (vm.rn.hasRN && st.rounds !== 'idle' ? ' is-lit' : '')}>
                  <span>继续推理 ↓</span>
                </div>
                <div className={'ns-branch-direct' + (!vm.rn.hasRN && vm.finalAnswer.ready ? ' is-lit' : '')}>
                  <span>直接作答 ↓</span>
                </div>
              </div>

              {/* RN Loop + Final Answer Row */}
              <div className="ns-decision-row">
                <button
                  type="button"
                  className={
                    'ns-card ns-card-rn' +
                    (vm.rn.hasRN ? stateClass(st.rounds) : ' ns-skipped')
                  }
                  onClick={() => onOpenList('tools')}
                >
                  <div className="ns-card-head">
                    <span className="ns-badge-rn">RN</span>
                    <div>
                      <div className="ns-card-title">第 N 轮推理</div>
                      <div className="ns-card-sub">
                        {vm.rn.hasRN
                          ? `Round 2–${vm.rn.roundCount} · Agent Loop · 当前 R${vm.rn.activeRound}`
                          : '本轮首轮直接完成，未进入 RN'}
                      </div>
                    </div>
                  </div>
                </button>

                <div className={'ns-arrow-right ns-arrow-blue' + (vm.rn.hasRN && vm.finalAnswer.ready ? ' is-lit' : '')}>
                  <span>信息充足 →</span>
                </div>

                <div className={'ns-final-pill' + (vm.finalAnswer.ready ? ' is-lit' : '')}>
                  <CheckCircle2 size={18} />
                  <div>
                    <strong>最终答案 Final Answer</strong>
                    <span>{vm.finalAnswer.preview || vm.finalAnswer.status}</span>
                  </div>
                </div>
              </div>

              {/* RN <-> Secondary Query arrows */}
              {vm.rn.hasRN && (
                <div className="ns-rn-io-arrows" aria-hidden="true">
                  <span className={'ns-rn-down' + stateClass(st.rounds)}>↓ AI 按需发起查询</span>
                  <span className={'ns-rn-up' + stateClass(st.rounds)}>↑ 工具结果直接返回 RN</span>
                </div>
              )}

              {/* Bottom Secondary Query Card */}
              <section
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
                    <span>
                      RN 上限 6 轮 · 14 次工具调用 · 28 KB
                    </span>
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
                    <p>AI 生成查询词，检索语义相近的记忆</p>
                    {renderToolChips(vm.rn.byCategory.vector)}
                  </div>

                  <div className={'ns-sec-tile' + (hasCat('structured') ? ' is-used' : '')}>
                    <div className="ns-sec-label">
                      <Tag size={14} />
                      <strong>结构化 / 图谱检索</strong>
                    </div>
                    <p>AI 指定实体、图谱关系与条件精准筛选</p>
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
                      <span>网络检索 / X 动态</span>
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
