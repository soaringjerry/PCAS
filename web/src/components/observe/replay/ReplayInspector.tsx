import { useEffect, useRef } from 'react'
import { Link } from 'react-router'
import { roundTokens } from '../assemblyRounds'
import { formatCost, formatDurationMs } from '../../../domain/observe'
import { X } from 'lucide-react'
import { canvasLabel, DRAWER_LABEL, STAGE_LABEL, type ObserveReplayBundle, type ReplayNode } from './types'

const JEV_LABEL = { keep: '保留', open: '翻原文', dropped: '已筛掉' } as const
const BLOCK_LABEL = { vault: '保险箱拦截', private: '私人记忆已脱敏（导出保护）', self_terminal: '┤ 一跳即止（自我泳道）' } as const

type RoundAction = { onOpenRoundInAssembly?: (round: number) => void }

function RoundTelemetry({ node, bundle, onOpenRoundInAssembly }: RoundAction & { node: ReplayNode; bundle: ObserveReplayBundle }) {
  const round = Number(node.attrs?.round)
  const turn = bundle.rounds?.find((r) => r.round === round)
  const hub = node.kind === 'round' ? node : bundle.nodes.find((n) => n.kind === 'round' && n.attrs?.round === round)
  const metric = (key: string) => Number(hub?.attrs?.[key] ?? 0)
  const { input, read, write, uncached, hit } = roundTokens(turn ?? {
    round, inputTokens: metric('inputTokens'), cachedInputTokens: metric('cachedInputTokens'), cacheWriteTokens: metric('cacheWriteTokens'),
  })
  if (!round) return null
  return (
    <>
      {onOpenRoundInAssembly && (
        <button type="button" className="rp-jump-round" onClick={() => onOpenRoundInAssembly(round)}>
          在「组装」中查看第 {round} 轮 ›
        </button>
      )}
      <dl className="rp-facts rp-round-stats">
        <div><dt>轮次</dt><dd>第 {round} 轮</dd></div>
        {node.kind === 'tool' && (
          <>
            <div><dt>工具结果</dt><dd>{node.attrs?.error === 1 ? '执行失败' : `命中 ${node.attrs?.count ?? 0} 条`}</dd></div>
            <div><dt>返回字节</dt><dd>{node.attrs?.outputBytes} B</dd></div>
            <div><dt>工具耗时</dt><dd>{formatDurationMs(Number(node.attrs?.durationMs))}</dd></div>
          </>
        )}
        <div><dt>输入</dt><dd>{input} tok</dd></div>
        <div><dt>缓存命中率</dt><dd>{hit}</dd></div>
        <div><dt>命中 / 写入</dt><dd>{read} / {write} tok</dd></div>
        <div><dt>重算 / 输出</dt><dd>{uncached} / {turn?.outputTokens ?? metric('outputTokens')} tok</dd></div>
        <div><dt>累计追加</dt><dd>+{turn?.appendedBytes ?? metric('appendedBytes')} B</dd></div>
        <div><dt>移动缓存断点</dt><dd>{(turn?.movingBreakpoint ?? metric('movingBreakpoint')) ? '已移动 ✓' : '未移动'}</dd></div>
        <div><dt>工具调用</dt><dd>{turn?.toolCount ?? metric('toolCount')} 次</dd></div>
        <div><dt>模型耗时</dt><dd>{formatDurationMs(turn?.durationMs ?? metric('durationMs'))}</dd></div>
        {turn && <div><dt>费用</dt><dd>{formatCost(turn.costUsd)}</dd></div>}
      </dl>
    </>
  )
}

/** Drawer with everything the bundle says about one node. */
export function ReplayInspector({ bundle, node, verdict, onSelect, onClose, onOpenRoundInAssembly }: RoundAction & { bundle: ObserveReplayBundle; node: ReplayNode; verdict?: 'keep' | 'open' | 'dropped'; onSelect: (id: string) => void; onClose: () => void }) {
  const panel = useRef<HTMLElement>(null)
  useEffect(() => {
    panel.current?.focus({ preventScroll: true })
  }, [node.id])
  const decision = bundle.jevDecisions.find((d) => d.nodeId === node.id)
  // Neighbours in the vault stay unnamed; only the node opened on purpose shows its own text.
  const label = (id: string) => {
    const n = bundle.nodes.find((x) => x.id === id)
    return n ? canvasLabel(n) : id
  }
  const links = bundle.edges.filter((e) => e.from === node.id || e.to === node.id)
  const score = decision?.score ?? node.score
  return (
    <aside ref={panel} tabIndex={-1} className="rp-inspector" aria-label="节点详情">
      <div className="rp-inspector-head">
        <strong className="rp-inspector-title" data-privacy-drawer={node.drawer}>{node.label}</strong>
        <button type="button" className="obs-clear-btn" aria-label="关闭节点详情" onClick={onClose}>
          <X size={15} />
        </button>
      </div>
      {node.stage === 'rounds' ? (
        <RoundTelemetry node={node} bundle={bundle} onOpenRoundInAssembly={onOpenRoundInAssembly} />
      ) : (
        <>
          {node.kind === 'entity' && node.label && !node.drawer && (
            <Link className="rp-jump-round" to={`/library?tab=repo&view=graph&q=${encodeURIComponent(node.label)}`}>
              在知识图谱中定位「{node.label}」›
            </Link>
          )}
          {node.lane === 'self' && (
            <Link className="rp-jump-round" to="/library?tab=self">
              查看自我记忆私房日记（┤ 一跳即止）›
            </Link>
          )}
          <dl className="rp-facts">
            <div><dt>类型</dt><dd>{node.kind}</dd></div>
            <div><dt>阶段</dt><dd>{STAGE_LABEL[node.stage]}</dd></div>
            <div><dt>泳道</dt><dd>{node.lane === 'self' ? 'system_self 自我泳道（┤ 一跳即止）' : '主流程'}</dd></div>
            {node.drawer && <div><dt>隐私抽屉</dt><dd className={`rp-drawer rp-${node.drawer}`}>{DRAWER_LABEL[node.drawer]}</dd></div>}
            {score !== undefined && (
              <div>
                <dt>分数</dt>
                <dd className="obs-mono">{score.toFixed(2)}</dd>
              </div>
            )}
            {verdict && <div><dt>筛选结论</dt><dd>{JEV_LABEL[verdict]}</dd></div>}
            {decision?.reason && <div><dt>筛选理由</dt><dd>{decision.reason}</dd></div>}
          </dl>
        </>
      )}
      {links.length > 0 && (
        <ul className="rp-links">
          {links.map((e) => (
            <li key={e.id} className={e.blocked ? `rp-link-blocked rp-link-${e.blocked.reason}` : undefined}>
              <button type="button" className="link-btn" onClick={() => onSelect(e.from === node.id ? e.to : e.from)}>
                {e.from === node.id ? `→ ${label(e.to)}` : `← ${label(e.from)}`}
              </button>
              {e.blocked && <span className="rp-link-flag">{BLOCK_LABEL[e.blocked.reason]}{e.blocked.reason !== 'vault' && e.blocked.label ? `：${e.blocked.label}` : ''}</span>}
            </li>
          ))}
        </ul>
      )}
      {node.stage !== 'rounds' && node.attrs && (
        <dl className="rp-facts rp-attrs">
          {Object.entries(node.attrs).map(([k, v]) => (
            <div key={k}><dt className="obs-mono">{k}</dt><dd>{String(v)}</dd></div>
          ))}
        </dl>
      )}
    </aside>
  )
}
