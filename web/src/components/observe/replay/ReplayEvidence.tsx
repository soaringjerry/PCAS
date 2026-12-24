import { useState } from 'react'
import { delivered, formLabel } from './delivery'
import { toolActionLabel } from '../../../domain/observeTraceLabels'
import { boundTools, memoryTools, toolMemories, toolReturns, usable, toolBranch } from './evidence'
import { toolContext } from './signal'
import type { ReplayFrame } from './replayFrame'
import { canvasLabel, type ObserveReplayBundle as Bundle, type ReplayNode } from './types'
import { ReplayOriginal } from './ReplayOriginal'
import './replay-evidence.css'

export type EvidenceProps = {
  bundle: Bundle
  node: ReplayNode
  frame: ReplayFrame
  onSelect: (id: string) => void
}

const origins = { plan: '召回计划', reference: '本次引用', candidate: '审阅候选', tool: '工具查证' }
const kinds: Record<string, string> = {
  entity: '实体',
  claim: '事实',
  source: '原文',
  chunk: '原文片段',
  episode: '事件',
  summary: '摘要',
}
const actions: Record<string, string> = {
  archivist_read_persona: '查阅画像',
  archivist_investigate_graph: '检索知识图谱',
  scout_check_x: '核查 X 动态',
}

function action(b: Bundle, n: ReplayNode) {
  const { tool, role } = toolContext(n, b)
  if (!tool || tool.tool === 'unknown') return canvasLabel(n)
  return [role, actions[tool.tool] ?? toolActionLabel(tool.tool)].filter(Boolean).join(' · ')
}

function Source({
  bundle,
  memory,
  jump,
  usageId,
}: {
  bundle: Bundle
  memory: ReplayNode
  jump?: EvidenceProps['onSelect']
  usageId?: string | null
}) {
  const [revealed, setRevealed] = useState(false)
  const { memorySource: source, memoryStatus: status, memoryId, preview } = memory
  const detail = memoryId ? bundle.memoryDetails?.find((d) => d.id === memoryId) : undefined
  const key = status === 'visible' && detail?.status === 'visible' ? detail.detailKey : undefined
  const kind = (detail && detail.kind) || memory.kind
  const meta = [memoryId && '源记忆 #' + memoryId.slice('memory-'.length), kinds[kind], source && origins[source]]
    .filter(Boolean)
    .join(' · ')
  const message =
    status === 'unlinked'
      ? '只记录了审阅编号，未关联源记忆。'
      : status === 'unavailable'
        ? '无法核对原版本，未展示记忆内容。'
        : !preview
          ? '未记录可展示的记忆摘要。'
          : ''
  return (
    <div className="rp-source">
      {meta && <span className="rp-provenance">{meta}</span>}
      {jump && (
        <button type="button" title={key ? '查看源记忆原文' : '定位源记忆'} onClick={() => jump(memory.id)}>
          {canvasLabel(memory)} ↗
        </button>
      )}
      {key && usageId && memory.ownerVisible ? (
        <>
          {preview && !revealed && (
            <p className="rp-source-text" aria-label="记忆摘要">
              {preview}
            </p>
          )}
          <span className="rp-provenance">私人记忆 · 仅在脱敏导出时隐藏</span>
          <button type="button" aria-expanded={revealed} onClick={() => setRevealed((v) => !v)}>
            {revealed ? '隐藏原文' : '查看原文'}
          </button>
          {revealed && <ReplayOriginal key={key} usageId={usageId} detailKey={key} protectedDrawer="private" />}
        </>
      ) : key && usageId ? (
        <ReplayOriginal key={key} usageId={usageId} detailKey={key} />
      ) : (
        <>
          {message ? (
            <p>{message}</p>
          ) : (
            <p className="rp-source-text" aria-label="记忆摘要">
              {preview}
            </p>
          )}
          {usageId !== undefined && status !== 'unavailable' && status !== 'unlinked' && (
            <span className="rp-provenance">{usageId ? '这次记录未提供可核对的原文。' : '离线回放不包含原文。'}</span>
          )}
        </>
      )}
    </div>
  )
}

function ReturnPath({ bundle, node, frame, onSelect }: EvidenceProps) {
  const destinations = toolReturns(bundle, node, frame)
  const failed = toolContext(node, bundle).tool?.error || node.attrs?.error === 1
  if (!destinations.length)
    return (
      <span className="rp-provenance">
        {frame.cursorMs < frame.durationMs ? '当前尚未看到回流' : '未记录可确认的回流'}
      </span>
    )
  return destinations.map((dest) => (
    <button type="button" key={dest.id} onClick={() => onSelect(dest.id)}>
      {failed ? '错误消息' : '工具消息'}带入{dest.attrs?.round ? '第 ' + dest.attrs.round + ' 轮' : '后续轮次'} ↗
    </button>
  ))
}

export function MemoryEvidence(props: EvidenceProps & { memory?: ReplayNode; usageId: string | null }) {
  const { node, bundle, frame, onSelect, memory } = props
  const tools = memory ? memoryTools(bundle, memory, frame) : []
  return (
    <section className="rp-evidence" aria-label="来源记忆">
      {memory ? (
        <Source
          bundle={bundle}
          memory={memory}
          usageId={props.usageId}
          jump={memory.id === node.id ? undefined : onSelect}
        />
      ) : (
        <p>未记录可核验的源记忆关联。</p>
      )}
      {tools.map((t) => (
        <div key={t.id} className="rp-evidence-call">
          <button type="button" onClick={() => onSelect(t.id)}>
            第 {t.attrs?.round} 轮 · {action(bundle, t)} ↗
          </button>
          {memory && <Branch {...props} node={t} memory={memory} />}
          <ReturnPath {...props} node={t} />
        </div>
      ))}
    </section>
  )
}

function Branch({ node, bundle, memory, frame, onSelect }: EvidenceProps & { memory: ReplayNode }) {
  const link = toolBranch(bundle, node, memory, frame)
  if (link?.parent)
    return (
      <button type="button" onClick={() => onSelect(link.parent.id)}>
        由「{canvasLabel(link.parent)}」联想查到 ↗
      </button>
    )
  if (link?.via === 'vector') return <span className="rp-provenance">档案员向量检索命中</span>
  const tool = toolContext(node, bundle).tool?.tool
  const note =
    tool === 'archivist_investigate_graph'
      ? '这是工具查到的图谱依据。'
      : tool === 'scout_check_gmail'
        ? '来自邮件检索，未记录与其他记忆的联想关系。'
        : '只记录了这次工具的来源，无法确认由哪条记忆触发。'
  return <span className="rp-provenance">{note}</span>
}
function Dispatch({
  node,
  bundle,
  frame,
  onSelect,
  single,
  incoming,
}: EvidenceProps & { single: boolean; incoming: boolean }) {
  const { tool, kind } = toolContext(node, bundle)
  const sources = toolMemories(bundle, node, frame)
  const bindings = boundTools(bundle).get(node)
  const info = node.attrs
  const hits = tool?.countKnown ? tool.count : !tool && info?.countKnown !== 0 ? info?.count : undefined
  const bytes = tool?.outputKnown ? tool.outputBytes : !tool && info?.outputKnown !== 0 ? info?.outputBytes : undefined
  const failed = tool?.error || info?.error === 1
  const status = [
    failed && '执行失败',
    hits !== undefined ? '命中 ' + hits + ' 条' : '未记录命中数',
    bytes !== undefined ? '返回 ' + bytes + ' B' : '返回字节未记录',
  ]
    .filter(Boolean)
    .join(' · ')
  const hub = bundle.nodes.find(
    (n) => n.kind === 'round' && n.attrs?.round === info?.round && usable(n) && frame.visibleNodes.has(n.id),
  )
  const origin = info?.round ? '第 ' + info.round + ' 轮' : '轮次未记录'
  return (
    <div className="rp-evidence-call">
      {single ? (
        <>
          {hub && (
            <button type="button" onClick={() => onSelect(hub.id)}>
              {origin}派出 ↗
            </button>
          )}
          <strong>
            {!hub && origin + ' · '}
            {action(bundle, node)}
          </strong>
          {kind && <span className="rp-provenance">{kind.badge}</span>}
        </>
      ) : (
        <button type="button" onClick={() => onSelect(node.id)}>
          {incoming && origin + ' · '}
          {action(bundle, node)} ↗
        </button>
      )}
      <span>{status}</span>
      {!incoming && <ReturnPath {...{ bundle, node, frame, onSelect }} />}
      {sources.length ? (
        <div className="rp-evidence-results">
          <strong>
            {tool?.tool === 'archivist_investigate_graph' ? '图谱依据' : '可核验来源'} · {sources.length}
          </strong>
          {sources.map((memory) => (
            <Source key={memory.id} bundle={bundle} memory={memory} jump={onSelect} />
          ))}
        </div>
      ) : (
        <p>{!bindings ? '未记录逐条来源。' : bindings.length ? '当前尚无已点亮的来源。' : '本次没有可展示的来源。'}</p>
      )}
      {single && <span className="rp-provenance">回放不含工具查询词和完整返回内容。</span>}
    </div>
  )
}

// The input to a round is a recorded tool message. Its bound memories explain
// provenance, not proof that every excerpt was copied into the next prompt.
export function RoundEvidence(props: EvidenceProps) {
  const { bundle, node, frame, onSelect } = props
  const round = Number(node.attrs?.round)
  if (node.kind === 'tool')
    return (
      <section className="rp-evidence" aria-label="工具查证">
        <Dispatch {...props} single incoming={false} />
      </section>
    )
  const tools = bundle.nodes.filter((n) => n.kind === 'tool' && usable(n) && frame.visibleNodes.has(n.id))
  const sent = tools.filter((t) => t.attrs?.round === round)
  const incoming = tools.filter((t) => toolReturns(bundle, t, frame).includes(node))
  const notes = frame.selfNotes.filter(
    (s) =>
      s.source === 'tool' &&
      s.round === round &&
      bundle.nodes.some((n) => n.lane === 'self' && n.id === s.id && frame.visibleNodes.has(n.id)),
  )
  const initial = round === 1 ? bundle.nodes.filter((n) => delivered(bundle, frame, n)) : []
  const turn = bundle.rounds?.find((t) => t.round === round)
  const reason = turn?.toolsDisabledWhy
  return (
    <section className="rp-evidence" aria-label="本轮查证">
      {initial.length > 0 && (
        <div className="rp-evidence-results">
          <strong>送入主脑 · {initial.length} 条记忆</strong>
          {initial.map((n) => {
            const item = delivered(bundle, frame, n)
            const detail = formLabel(item) || item?.segment?.label
            return (
              <button type="button" key={n.id} onClick={() => onSelect(n.id)}>
                {canvasLabel(n)}
                {detail ? ' · ' + detail : ''} ↗
              </button>
            )
          })}
        </div>
      )}
      {incoming.length > 0 && (
        <>
          <strong>带入本轮的工具消息 · {incoming.length}</strong>
          {incoming.map((t) => (
            <Dispatch {...props} key={t.id} node={t} single={false} incoming />
          ))}
        </>
      )}
      {sent.length + notes.length > 0 ? (
        <>
          <strong>本轮派出 · {sent.length + notes.length}</strong>
          {sent.map((t) => (
            <Dispatch {...props} key={t.id} node={t} single={false} incoming={false} />
          ))}
          {notes.map((s) => (
            <div key={s.id} className="rp-evidence-call">
              <button type="button" onClick={() => onSelect(s.id)}>
                读取自我日记 ↗
              </button>
              <span className="rp-provenance">独立泳道，只读一次</span>
            </div>
          ))}
        </>
      ) : (
        <p>
          {reason === 'synthesis_retry'
            ? '本轮重新汇总，未开放工具。'
            : reason === 'budget_or_limit'
              ? '因预算或调用上限，本轮未开放工具。'
              : frame.cursorMs < frame.durationMs
                ? '当前尚无已点亮的工具。'
                : '未记录本轮工具调用。'}
        </p>
      )}
    </section>
  )
}
