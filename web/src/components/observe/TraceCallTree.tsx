import { useMemo } from 'react'
import {
  failedCall,
  formatCallDiagnostic,
  replacementLabel,
  type CallDiagnostic,
  formatCost,
  formatDurationMs,
  formatProviderModel,
  formatToolErrorText,
  functionLabel,
  toolActionLabel,
  toolKindInfo,
  traceRoleLabel,
} from '../../domain/observe'
import { Spinner } from '../ui'
import { chainStepTitle } from './traceWorkbenchHelpers'
import type { TraceWorkbenchModel } from './useTraceWorkbench'

interface TreeNode extends CallDiagnostic {
  id: string
  kind: 'phase' | 'call'
  title: string
  cost?: number | null
  durMs: number
  callId?: string | null
  usageId?: string | null
  isAnswerNode?: boolean
  color: string
}

function diagnosticFields({ outcome, errorCode, errorDetail, recoveryState, recoveryReason, durationMs }: CallDiagnostic) {
  return { outcome, errorCode, errorDetail, recoveryState, recoveryReason, durationMs }
}

export function TraceCallTree({
  active, patchUI, story, runCalls, activeUsageId, resolvedCallId, trace, traceCall,
  chain, timing, inv, payload, toolTraces,
}: TraceWorkbenchModel['tree']) {
  // Unified Call Tree = Timing Waterfall nodes!
  const treeModel = useMemo<{ nodes: TreeNode[]; maxDur: number; totalDur: number }>(() => {
    const nodes: TreeNode[] = []
    const hasAttachmentPrep = chain.some((c) => c.function === 'vision' || c.function === 'transcription')
    if (timing && timing.prepareMs > 0) {
      nodes.push({
        id: 'phase-prepare',
        kind: 'phase',
        title: hasAttachmentPrep ? '附件解析与记忆检索' : '记忆检索与装入',
        durMs: timing.prepareMs,
        color: 'var(--chart-2)',
      })
    }

    if (chain.length > 0) {
      chain.forEach((step, idx) => {
        const isAnswer = step.stage === 'answer' || (idx === chain.length - 1 && step.function === 'secretary' && step.stage !== 'selfcheck')
        nodes.push({
          id: `call-${step.id}`,
          kind: 'call',
          title: `${idx + 1}. ${chainStepTitle(step)}`,
          model: formatProviderModel(step.provider, step.model),
          cost: step.cost,
          durMs: Math.max(step.durationMs ?? 0, 1),
          ...diagnosticFields(step),
          callId: step.id,
          usageId: step.usageId,
          isAnswerNode: isAnswer,
          color: step.stage === 'selfcheck'
            ? 'var(--green)'
            : step.function === 'vision' || step.function === 'transcription'
              ? 'var(--chart-4)'
              : step.function === 'specialist' ? 'var(--chart-6)' : 'var(--blue)',
        })
      })
    } else if (runCalls.length > 0) {
      runCalls.forEach((c, idx) => {
        nodes.push({
          id: `rc-${c.id}`,
          kind: 'call',
          title: `${idx + 1}. ${functionLabel(c.purpose)}`,
          model: c.model,
          cost: c.cost,
          durMs: Math.max(c.durationMs ?? 0, 1),
          outcome: 'returned',
          callId: c.callId ?? null,
          usageId: c.id,
          isAnswerNode: idx === 0,
          color: 'var(--blue)',
        })
      })
    } else if (story?.order && story.order.hops.length > 0) {
      story.order.hops.forEach((hop, idx) => {
        nodes.push({
          id: `hop-${idx}`,
          kind: 'call',
          title: `${idx + 1}. ${hop.label}`,
          model: formatProviderModel(hop.provider, hop.model),
          cost: hop.cost ?? null,
          durMs: Math.max(hop.durationMs ?? 0, 1),
          ...diagnosticFields(hop),
          callId: hop.callId ?? null,
          usageId: hop.usageId ?? null,
          isAnswerNode: hop.stage === 'answer' || idx === 0,
          color: 'var(--blue)',
        })
      })
    } else if (payload.data || traceCall) {
      nodes.push({
        id: `single-${resolvedCallId || activeUsageId || '1'}`,
        kind: 'call',
        title: functionLabel(payload.data?.function || traceCall?.purpose || ''),
        model: formatProviderModel(payload.data?.provider ?? inv?.provider, payload.data?.model ?? traceCall?.model),
        cost: payload.data?.cost ?? traceCall?.cost ?? null,
        durMs: Math.max(payload.data?.durationMs ?? traceCall?.durationMs ?? 0, 1),
        ...diagnosticFields(payload.data ?? inv ?? {}),
        callId: resolvedCallId,
        usageId: activeUsageId,
        isAnswerNode: true,
        color: 'var(--blue)',
      })
    }

    if (timing && timing.writebackMs > 0) {
      nodes.push({
        id: 'phase-writeback',
        kind: 'phase',
        title: '写入工作区',
        durMs: timing.writebackMs,
        color: 'var(--chart-3)',
      })
    }

    const maxDur = Math.max(...nodes.map((n) => n.durMs), 1)
    const sumDur = nodes.reduce((s, n) => s + n.durMs, 0)
    const totalDur = timing?.totalMs || story?.durationMs || sumDur
    return { nodes, maxDur, totalDur }
  }, [activeUsageId, chain, inv, payload.data, resolvedCallId, runCalls, story, timing, traceCall])

  const selectTreeCall = (nextCallId: string | null, nextUsageId?: string | null) => {
    patchUI({
      selectedCallId: nextCallId,
      selectedUsageId:
        chain.length > 1
          ? active.selectedUsageId
          : nextUsageId !== undefined
            ? nextUsageId
            : active.selectedUsageId,
      expandedLayers: null,
    })
  }

  return (
    <aside className="obs-trace-tree" aria-label="调用树与耗时瀑布">
      <div className="obs-trace-tree-head">
        <span>调用链与耗时</span>
        {treeModel.totalDur > 0 && (
          <span className="obs-mono obs-meta-text">{formatDurationMs(treeModel.totalDur)}</span>
        )}
      </div>

      {trace.phase === 'loading' && treeModel.nodes.length === 0 ? (
        <div className="row obs-meta-text" style={{ padding: '12px 4px' }}>
          <Spinner /> 加载调用树…
        </div>
      ) : treeModel.nodes.length === 0 ? (
        <p className="obs-meta-text" style={{ padding: '12px 4px' }}>
          暂无关联模型调用步骤。
        </p>
      ) : (
        <div className="obs-tree-list" role="list">
          {treeModel.nodes.map((node) => {
            const barPct = Math.max(5, Math.min(100, Math.round((node.durMs / treeModel.maxDur) * 100)))
            const isSelected =
              node.kind === 'call' &&
              ((node.callId && node.callId === resolvedCallId) ||
                (!node.callId && node.usageId && node.usageId === activeUsageId))
            const isFailed = failedCall(node)
            const replacement = replacementLabel(node)
            const color = replacement ? 'var(--label-3)' : isFailed ? 'var(--red)' : node.color
            const showToolsUnder = node.isAnswerNode && toolTraces.length > 0

            return (
              <div key={node.id} className="obs-tree-group" role="listitem">
                {node.kind === 'phase' ? (
                  <div className="obs-tree-phase">
                    <div className="obs-tree-row-top">
                      <span className="obs-tree-phase-name">{node.title}</span>
                      <span className="obs-mono obs-tree-ms">{formatDurationMs(node.durMs)}</span>
                    </div>
                    <div className="obs-tree-bar-track" aria-hidden="true">
                      <span className="obs-tree-bar-fill" style={{ width: `${barPct}%`, background: color }} />
                    </div>
                  </div>
                ) : (
                  <button
                    type="button"
                    className={`obs-tree-node${isSelected ? ' active' : ''}${isFailed ? ' failed' : ''}`}
                    aria-current={isSelected ? 'step' : undefined}
                    onClick={() => {
                      selectTreeCall(node.callId ?? null, node.usageId ?? null)
                      if (window.matchMedia('(max-width: 900px)').matches) {
                        patchUI({ mobilePane: 'prompt', tab: 'prompt' })
                      }
                    }}
                  >
                    <div className="obs-tree-row-top">
                      <span className="obs-tree-title">
                        {isFailed && <span className="obs-dot danger" aria-hidden="true" />}
                        {node.title}
                      </span>
                      <span className="obs-mono obs-tree-ms">{formatDurationMs(node.durMs)}</span>
                    </div>
                    <div className="obs-tree-bar-track" aria-hidden="true">
                      <span className="obs-tree-bar-fill" style={{ width: `${barPct}%`, background: color }} />
                    </div>
                    <div className="obs-tree-sub obs-mono">
                      <span className="obs-tree-model">{node.model || '—'}</span>
                      {node.cost !== null && node.cost !== undefined && node.cost > 0 && (
                        <span>{formatCost(node.cost)}</span>
                      )}
                    </div>
                    {replacement && <span className="obs-tree-recovery">{replacement}</span>}
                    {isFailed && <span className="obs-row-diagnostic">{node.errorDetail || formatCallDiagnostic(node)}</span>}
                  </button>
                )}

                {showToolsUnder && (
                  <div className="obs-tree-tools" aria-label="多轮工具调用">
                    {toolTraces.map((tr, idx) => {
                      const kindMeta = toolKindInfo(tr.tool)
                      const reasonText = tr.reason?.trim() || ''
                      const tipParts = [kindMeta.badge]
                      if (reasonText) tipParts.push(`原因：${reasonText}`)
                      tipParts.push(tr.error ? formatToolErrorText(tr) : kindMeta.hint)
                      const tip = tipParts.join(' · ')
                      return (
                        <button
                          key={`${tr.round}-${idx}-${tr.tool}`}
                          type="button"
                          className={`obs-tree-tool${tr.error ? ' error' : ''}`}
                          title={tip}
                          onClick={() => {
                            const switchingCall = Boolean(node.callId && node.callId !== resolvedCallId)
                            patchUI({
                              ...(switchingCall
                                ? {
                                    selectedCallId: node.callId ?? null,
                                    selectedUsageId:
                                      chain.length > 1
                                        ? active.selectedUsageId
                                        : (node.usageId ?? active.selectedUsageId),
                                  }
                                : {}),
                              tab: 'prompt',
                              mobilePane: 'prompt',
                              expandedLayers: {
                                ...(switchingCall ? {} : (active.expandedLayers ?? {})),
                                'tools-runtime': true,
                              },
                            })
                            window.requestAnimationFrame(() => {
                              document
                                .getElementById('obs-layer-tools-runtime')
                                ?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
                            })
                          }}
                        >
                          <span className="obs-tree-tool-main">
                            <span className="obs-tree-tool-arrow" aria-hidden="true">↳</span>
                            <span className={`obs-tool-kind-tag ${kindMeta.kind}`}>{kindMeta.shortBadge}</span>
                            <span className="obs-tree-tool-text">
                              R{tr.round || 1} {traceRoleLabel(tr.role) || '团队'} · {toolActionLabel(tr.tool)}
                              {tr.query ? `「${tr.query}」` : ''}
                            </span>
                            {tr.durationMs ? (
                              <span className="obs-mono obs-tree-ms">{formatDurationMs(tr.durationMs)}</span>
                            ) : null}
                          </span>
                          {reasonText && (
                            <span className="obs-tree-tool-reason">原因：{reasonText}</span>
                          )}
                        </button>
                      )
                    })}
                  </div>
                )}
              </div>
            )
          })}
        </div>
      )}
    </aside>
  )
}
