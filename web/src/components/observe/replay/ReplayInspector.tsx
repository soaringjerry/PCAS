import { ContextEvidence } from './ContextEvidence'
import { masked } from './contextEvents'
import { reviewPath, paths } from './review'
import { useEffect, useRef } from 'react'
import { Link } from 'react-router'
import { roundTokens, type AssemblyRound } from '../assemblyRounds'
import { formatCost, formatDurationMs } from '../../../domain/observe'
import type { ReplayFrame } from './replayFrame'
import { retrievals, routeLabel } from './retrieval'
import { delivered, inputStatus } from './delivery'
import { toolContext } from './signal'
import { MemoryEvidence, RoundEvidence } from './ReplayEvidence'
import { usable } from './evidence'
import { ArrowLeft, X } from 'lucide-react'
import { ProtectedMemories, ReplayDiary } from './ReplayOriginal'
import { canvasLabel, DRAWER_LABEL, STAGE_LABEL, type ObserveReplayBundle, type ReplayNode } from './types'

const JEV_LABEL = { keep: '保留摘要', open: '请求调取原文', dropped: '已筛掉' } as const
const BLOCK_LABEL = {
  vault: '保险箱拦截',
  private: '私人记忆已脱敏（导出保护）',
  self_terminal: '┤ 一跳即止（自我泳道）',
} as const

type RoundAction = { onOpenRoundInAssembly?: (round: number) => void }

function RoundTelemetry({
  node,
  bundle,
  onOpenRoundInAssembly,
}: RoundAction & { node: ReplayNode; bundle: ObserveReplayBundle }) {
  const round = Number(node.attrs?.round)
  const turn = bundle.rounds?.find((r) => r.round === round)
  const hub = node.kind === 'round' ? node : bundle.nodes.find((n) => n.kind === 'round' && n.attrs?.round === round)
  const metric = (key: string) => Number(hub?.attrs?.[key] ?? 0)
  const { tool, role } = toolContext(node, bundle)
  const notes = bundle.selfNotes.filter((t) => t.source === 'tool' && t.round === round).length
  const ms = tool?.durationMs ?? Number(node.attrs?.durationMs)
  const { input, read, write, uncached, hit } = roundTokens(
    turn ?? {
      round,
      inputTokens: metric('inputTokens'),
      cachedInputTokens: metric('cachedInputTokens'),
      cacheWriteTokens: metric('cacheWriteTokens'),
    },
  )
  if (!round) return null
  return (
    <>
      {onOpenRoundInAssembly && (
        <button type="button" className="rp-jump-round" onClick={() => onOpenRoundInAssembly(round)}>
          在「组装」中查看第 {round} 轮 ›
        </button>
      )}
      <details className="rp-meta">
        <summary>本轮指标</summary>
        <dl className="rp-facts rp-round-stats">
          <div>
            <dt>轮次</dt>
            <dd>第 {round} 轮</dd>
          </div>
          {node.kind === 'tool' && (
            <>
              {tool && (
                <div>
                  <dt>{role || '工具'}</dt>
                  <dd>{tool.tool}</dd>
                </div>
              )}
              {tool?.source && (
                <div>
                  <dt>记录来自</dt>
                  <dd>{{ trace: '执行日志', transcript: '会话转录', both: '执行日志和会话转录' }[tool.source]}</dd>
                </div>
              )}
              <div>
                <dt>工具耗时</dt>
                <dd>{ms > 0 ? formatDurationMs(ms) : '未记录'}</dd>
              </div>
              {tool?.startedOffsetMs !== undefined && (
                <div>
                  <dt>启动偏移</dt>
                  <dd>+{tool.startedOffsetMs} ms</dd>
                </div>
              )}
            </>
          )}
          <div>
            <dt>输入</dt>
            <dd>{input} tok</dd>
          </div>
          <div>
            <dt>缓存命中率</dt>
            <dd>{hit}</dd>
          </div>
          <div>
            <dt>命中 / 写入</dt>
            <dd>
              {read} / {write} tok
            </dd>
          </div>
          <div>
            <dt>重算 / 输出</dt>
            <dd>
              {uncached} / {turn?.outputTokens ?? metric('outputTokens')} tok
            </dd>
          </div>
          <div>
            <dt>累计追加</dt>
            <dd>+{turn?.appendedBytes ?? metric('appendedBytes')} B</dd>
          </div>
          <div>
            <dt>移动缓存断点</dt>
            <dd>{(turn?.movingBreakpoint ?? metric('movingBreakpoint')) ? '已移动 ✓' : '未移动'}</dd>
          </div>
          <div>
            <dt>工具调用</dt>
            <dd>
              {(turn?.toolCount ?? metric('toolCount')) + notes} 次{notes > 0 && '（含日记 ' + notes + ' 次）'}
            </dd>
          </div>
          <div>
            <dt>模型耗时</dt>
            <dd>{formatDurationMs(turn?.durationMs ?? metric('durationMs'))}</dd>
          </div>
          {turn && (
            <div>
              <dt>费用</dt>
              <dd>{formatCost(turn.costUsd)}</dd>
            </div>
          )}
        </dl>
      </details>
    </>
  )
}

/** Drawer with everything the bundle says about one node. */
export function ReplayInspector({
  usageId,
  graphMatch,
  bundle,
  node,
  frame,
  assemblyRounds,
  onSelect: navigate,
  onBack,
  scrollTop,
  onClose,
  onOpenRoundInAssembly,
}: RoundAction & {
  usageId: string | null
  graphMatch?: string
  bundle: ObserveReplayBundle
  node: ReplayNode
  frame: ReplayFrame
  assemblyRounds?: AssemblyRound[]
  onSelect: (id: string, scrollTop: number) => void
  onBack?: () => void
  scrollTop?: number
  onClose: () => void
}) {
  const panel = useRef<HTMLElement>(null)
  useEffect(() => {
    panel.current?.scrollTo(0, scrollTop ?? 0)
    panel.current?.focus({ preventScroll: true })
  }, [node.id, scrollTop])
  const onSelect = (id: string) => navigate(id, panel.current?.scrollTop ?? 0)
  const restricted = masked(node)
  const publicNode = (id: string | undefined) =>
    bundle.nodes.find((n) => n.id === id && usable(n) && frame.visibleNodes.has(n.id))
  const decision = usable(node)
    ? bundle.jevDecisions.find(
        (d) =>
          (d.nodeId === node.id || d.refNodeId === node.id) &&
          frame.jev.has(d.nodeId) &&
          (!d.refNodeId || publicNode(d.refNodeId)) &&
          publicNode(d.nodeId),
      )
    : undefined
  const note = bundle.selfNotes.find((s) => s.id === node.id)
  const decisionNode = publicNode(decision?.nodeId)
  const ref = publicNode(decision?.refNodeId)
  const memory = node.stage === 'expand' ? node : ref?.stage === 'expand' ? ref : undefined
  const entry = memory && delivered(bundle, frame, memory)
  const segment = restricted ? undefined : (entry?.segment ?? bundle.assembly?.segments.find((s) => s.id === node.id))
  const review = memory && reviewPath(memory, frame)
  const destination = memory ? inputStatus(bundle, frame, memory, decision?.nodeId ?? memory.id) : ''
  const reached = retrievals(bundle).get(memory?.id ?? node.id)
  const outcome = frame.jev.get(decision?.nodeId ?? node.id)
  const stage = node.memorySource === 'tool' ? 'rounds' : node.memoryStatus === 'unlinked' ? 'sieve' : node.stage
  const part = bundle.stages.find((s) => s.key === stage)
  const alias = node.alias || decisionNode?.alias || ref?.alias
  const origin = note?.source || (node.attrs?.related ? 'related' : node.attrs?.fromTool ? 'tool' : undefined)
  const via: Record<string, string> = {
    append: '工具回流',
    round: '进入下一轮',
    tool: '调用工具',
    assemble: '组装',
    hop: '关联',
    vector: '向量召回',
  }
  const basis = { related: '回看关联', recorded: '记录', logical: '逻辑顺序' }
  const kinds: Record<string, string> = {
    entity: '实体',
    claim: '记忆',
    source: '原文',
    segment: '提示词片段',
    memory: '记忆',
    origin: '问题',
    note: '笔记',
  }
  // Keep protected neighbours unnamed when following a link.
  const label = (id: string) => {
    const n = bundle.nodes.find((x) => x.id === id)
    return id === 'guard' ? '隐私检查' : n ? canvasLabel(n) : id
  }
  const links = bundle.edges.filter(
    (e) =>
      (e.from === node.id || e.to === node.id) &&
      frame.visibleEdges.has(e.id) &&
      frame.visibleNodes.has(e.to) &&
      ((e.via !== 'append' && e.via !== 'tool') || e.blocked) &&
      !(e.stage === 'sieve' && decision && (e.to === decision.nodeId || e.from === decision.nodeId)),
  )
  const score = restricted ? undefined : (decision?.score ?? node.score)
  return (
    <aside ref={panel} tabIndex={-1} className="rp-inspector" aria-label="节点详情">
      <div className="rp-inspector-head">
        {onBack && (
          <button type="button" aria-label="返回上一个节点" title="返回上一个节点" onClick={onBack}>
            <ArrowLeft size={16} />
          </button>
        )}
        <strong className="rp-inspector-title" data-privacy-drawer={node.drawer}>
          {node.id === 'guard' ? '隐私检查' : canvasLabel(node)}
        </strong>
        <button type="button" className="obs-clear-btn" aria-label="关闭节点详情" onClick={onClose}>
          <X size={15} />
        </button>
      </div>
      {restricted && (node.drawer === 'vault' || node.drawer === 'private') ? (
        <>
          <ContextEvidence node={node} bundle={bundle} frame={frame} onSelect={onSelect} />
          <ProtectedMemories
            usageId={usageId}
            drawer={node.drawer}
            recordedCount={Number(node.attrs?.recordedCount)}
            currentCount={Number(node.attrs?.currentCount)}
          />
        </>
      ) : usable(node) && ['round', 'tool'].includes(node.kind) ? (
        <>
          <RoundEvidence
            node={node}
            bundle={bundle}
            frame={frame}
            assemblyRounds={assemblyRounds}
            onSelect={onSelect}
          />
          <RoundTelemetry node={node} bundle={bundle} onOpenRoundInAssembly={onOpenRoundInAssembly} />
        </>
      ) : (
        <>
          {usable(node) && (node.stage === 'expand' || node.stage === 'sieve') && (
            <MemoryEvidence
              usageId={usageId}
              node={node}
              memory={memory}
              bundle={bundle}
              frame={frame}
              onSelect={onSelect}
            />
          )}
          <ContextEvidence node={memory ?? node} bundle={bundle} frame={frame} onSelect={onSelect} />
          {review && review !== 'candidate' && (
            <p className="rp-provenance">
              <strong>{paths[review][0]}</strong> {paths[review][1]}
            </p>
          )}
          {usageId &&
            node.kind === 'entity' &&
            node.label &&
            !node.ownerVisible &&
            !restricted &&
            node.lane !== 'self' &&
            node.memoryStatus !== 'unavailable' && (
              <Link
                className="rp-jump-round"
                to={`/library?tab=repo&view=graph&q=${encodeURIComponent(node.label)}&replayUsageId=${encodeURIComponent(usageId)}`}
              >
                在知识图谱中定位「{node.label}」›
              </Link>
            )}
          {usageId &&
            !restricted &&
            node.lane === 'self' &&
            origin === 'tool' &&
            Number(node.attrs?.round) > 0 &&
            (node.attrs?.hitsKnown === 1 && node.attrs.hits === 0 ? (
              <p className="rp-provenance">这次翻阅没有命中日记。</p>
            ) : (
              <ReplayDiary usageId={usageId} round={Number(node.attrs?.round)} />
            ))}
          {usageId && node.lane === 'self' && (
            <Link className="rp-jump-round" to="/settings?tab=self">
              查看自我记忆私房日记（┤ 一跳即止）›
            </Link>
          )}
          <dl className="rp-facts">
            {reached && frame.visibleEdges.has(reached.edge.id) && (
              <div>
                <dt>唤醒方式</dt>
                <dd>{routeLabel[reached.route]}</dd>
              </div>
            )}
            {node.lane === 'self' && (
              <div>
                <dt>来源</dt>
                <dd>
                  {origin === 'related'
                    ? '回看时的关联，未证实当时读取'
                    : origin === 'tool'
                      ? '第 ' + (note?.round ?? node.attrs?.round ?? '—') + ' 轮工具读取'
                      : origin === 'reference'
                        ? '当次引用'
                        : '来源未记录'}
                </dd>
              </div>
            )}
            {node.lane === 'self' && node.attrs?.hitsKnown === 1 && (
              <div>
                <dt>命中</dt>
                <dd>{node.attrs.hits} 条</dd>
              </div>
            )}
            {node.attrs?.bytes !== undefined && (
              <div>
                <dt>长度</dt>
                <dd>{node.attrs.bytes} B</dd>
              </div>
            )}
            {alias && (
              <div>
                <dt>候选编号</dt>
                <dd>{alias}</dd>
              </div>
            )}
            {decisionNode && decisionNode !== node && (
              <div>
                <dt>JEV</dt>
                <dd>
                  <button type="button" onClick={() => onSelect(decisionNode.id)}>
                    查看筛选 ↗
                  </button>
                </dd>
              </div>
            )}
            {destination && (
              <div>
                <dt>记忆去向</dt>
                <dd>{destination}</dd>
              </div>
            )}
            {segment && (
              <div>
                <dt>组装位置</dt>
                <dd>
                  {segment.bp.toUpperCase()} · {segment.label} · {segment.bytes} B
                </dd>
              </div>
            )}
            {decision && !segment && !destination && (
              <div>
                <dt>组装位置</dt>
                <dd>{outcome === 'dropped' ? '已筛除' : '未确认具体片段'}</dd>
              </div>
            )}
            {outcome && (
              <div>
                <dt>筛选结论</dt>
                <dd>{JEV_LABEL[outcome]}</dd>
              </div>
            )}
            {decision?.reason && (
              <div>
                <dt>筛选理由</dt>
                <dd>{decision.reason}</dd>
              </div>
            )}
          </dl>
          <details className="rp-meta">
            <summary>节点信息</summary>
            <dl className="rp-facts">
              {node.logicalOrder && (
                <div>
                  <dt>节点时间</dt>
                  <dd>按阶段插值</dd>
                </div>
              )}
              {graphMatch && (
                <div>
                  <dt>图谱定位</dt>
                  <dd>{graphMatch}</dd>
                </div>
              )}
              {kinds[node.kind] && (
                <div>
                  <dt>类型</dt>
                  <dd>{kinds[node.kind]}</dd>
                </div>
              )}
              {part?.timing === 'measured' && (
                <div>
                  <dt>阶段耗时</dt>
                  <dd>{part.endMs - part.startMs} ms</dd>
                </div>
              )}
              <div>
                <dt>阶段</dt>
                <dd>{STAGE_LABEL[stage]}</dd>
              </div>
              <div>
                <dt>泳道</dt>
                <dd>{node.lane === 'self' ? 'system_self 自我泳道（┤ 一跳即止）' : '主流程'}</dd>
              </div>
              {node.drawer && (
                <div>
                  <dt>隐私抽屉</dt>
                  <dd className={`rp-drawer rp-${node.drawer}`}>{DRAWER_LABEL[node.drawer]}</dd>
                </div>
              )}
              {score !== undefined && (
                <div>
                  <dt>分数</dt>
                  <dd className="obs-mono">{score.toFixed(2)}</dd>
                </div>
              )}
            </dl>
          </details>
        </>
      )}
      {!restricted && links.length > 0 && (
        <ul className="rp-links">
          {links.map((e) => (
            <li key={e.id} className={e.blocked ? `rp-link-blocked rp-link-${e.blocked.reason}` : undefined}>
              <button type="button" className="link-btn" onClick={() => onSelect(e.from === node.id ? e.to : e.from)}>
                {e.from === node.id ? `→ ${label(e.to)}` : `← ${label(e.from)}`}
              </button>
              <span className="rp-link-flag">
                {e.blocked?.reason === 'vault' && bundle.nodes.find((n) => n.id === e.to)?.attrs?.recordedCount === 0
                  ? '回看时隔离'
                  : e.blocked
                    ? BLOCK_LABEL[e.blocked.reason]
                    : [
                        e.basis ? basis[e.basis] : '来源未标注',
                        retrievals(bundle).get(e.to)?.edge === e
                          ? routeLabel[retrievals(bundle).get(e.to)!.route]
                          : e.via && e.via !== 'hop' && e.via !== 'vector' && via[e.via],
                      ]
                        .filter(Boolean)
                        .join(' · ')}
              </span>
            </li>
          ))}
        </ul>
      )}
    </aside>
  )
}
