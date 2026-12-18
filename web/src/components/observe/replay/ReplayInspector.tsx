import { useEffect, useRef } from 'react'
import { X } from 'lucide-react'
import { DRAWER_LABEL, STAGE_LABEL, type ObserveReplayBundle, type ReplayNode } from './types'

const JEV_LABEL = { keep: '保留', open: '翻原文', dropped: '已筛掉' } as const
const BLOCK_LABEL = { vault: '保险箱拦截', private: '私人抽屉拦截', self_terminal: '自我泳道终止' } as const

/** Drawer with everything the bundle says about one node. */
export function ReplayInspector({ bundle, node, verdict, onSelect, onClose }: { bundle: ObserveReplayBundle; node: ReplayNode; verdict?: 'keep' | 'open' | 'dropped'; onSelect: (id: string) => void; onClose: () => void }) {
  const panel = useRef<HTMLElement>(null)
  useEffect(() => {
    panel.current?.scrollIntoView({ block: 'nearest' })
  }, [node.id])
  const decision = bundle.jevDecisions.find((d) => d.nodeId === node.id)
  // Neighbours in the vault stay unnamed; only the node opened on purpose shows its own text.
  const label = (id: string) => {
    const n = bundle.nodes.find((x) => x.id === id)
    return n ? (n.drawer === 'vault' ? '保险箱条目' : n.label) : id
  }
  const links = bundle.edges.filter((e) => e.from === node.id || e.to === node.id)
  const score = decision?.score ?? node.score
  return (
    <aside ref={panel} className="rp-inspector" aria-label="节点详情">
      <div className="rp-inspector-head">
        <strong className="rp-inspector-title" data-privacy-drawer={node.drawer}>{node.label}</strong>
        <button type="button" className="obs-clear-btn" aria-label="关闭节点详情" onClick={onClose}>
          <X size={15} />
        </button>
      </div>
      <dl className="rp-facts">
        <div><dt>类型</dt><dd>{node.kind}</dd></div>
        <div><dt>阶段</dt><dd>{bundle.stages.find((s) => s.key === node.stage)?.label ?? STAGE_LABEL[node.stage]}</dd></div>
        <div><dt>泳道</dt><dd>{node.lane === 'self' ? 'system_self 自我泳道' : '主流程'}</dd></div>
        {node.drawer && <div><dt>隐私抽屉</dt><dd>{DRAWER_LABEL[node.drawer]}</dd></div>}
        {score !== undefined && (
          <div>
            <dt>分数</dt>
            <dd className="obs-mono">{score.toFixed(2)}</dd>
          </div>
        )}
        {verdict && <div><dt>筛选结论</dt><dd>{JEV_LABEL[verdict]}</dd></div>}
        {decision?.reason && <div><dt>筛选理由</dt><dd>{decision.reason}</dd></div>}
      </dl>
      {links.length > 0 && (
        <ul className="rp-links">
          {links.map((e) => (
            <li key={e.id} className={e.blocked ? `rp-link-blocked rp-link-${e.blocked.reason}` : undefined}>
              <button type="button" className="link-btn" onClick={() => onSelect(e.from === node.id ? e.to : e.from)}>
                {e.from === node.id ? `→ ${label(e.to)}` : `← ${label(e.from)}`}
              </button>
              {e.blocked && <span className="rp-link-flag">{BLOCK_LABEL[e.blocked.reason]}{e.blocked.label ? `：${e.blocked.label}` : ''}</span>}
            </li>
          ))}
        </ul>
      )}
      {node.attrs && (
        <dl className="rp-facts rp-attrs">
          {Object.entries(node.attrs).map(([k, v]) => (
            <div key={k}><dt className="obs-mono">{k}</dt><dd>{String(v)}</dd></div>
          ))}
        </dl>
      )}
    </aside>
  )
}
