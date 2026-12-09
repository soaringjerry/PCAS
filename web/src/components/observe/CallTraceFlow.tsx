import { useMemo, useState } from 'react'
import { Link } from 'react-router'
import {
  AlertTriangle,
  ArrowDown,
  ArrowUpRight,
  Bot,
  CheckCircle2,
  Code2,
  Cpu,
  Database,
  FileText,
  MessageSquare,
  ShieldCheck,
  Sparkles,
} from 'lucide-react'
import { findThing, thingTitle } from '../../domain/things'
import {
  accountingLabel,
  formatBytes,
  formatCost,
  formatDurationMs,
  formatTokens,
  functionLabel,
  gapLabel,
  outcomeBadge,
  planGroupLabel,
  reasonLabel,
  recallDepthLabel,
  refKindLabel,
  type UsageCall,
  type UsageCallRef,
  type UsageTracePlanGroup,
} from '../../domain/observe'
import { useStore } from '../../store/context'
import { useUsageCallTrace } from '../../store/observe'
import { Chip } from '../controls'
import { Button, Spinner, Tag } from '../ui'
import { CallPayloadSheet } from './CallPayloadSheet'

type RefFilter = 'all' | 'direct' | 'claim' | 'source'

const REF_BATCH_INITIAL = 12
const REF_BATCH_STEP = 30

const GROUNDING_PURPOSES = new Set(['secretary', 'desk', 'deputy', 'handover', 'selfcheck', 'revise'])

function parseLocalPlan(raw: unknown): { depth?: string; groups: UsageTracePlanGroup[] } {
  if (!raw || typeof raw !== 'object') return { groups: [] }
  const obj = raw as { depth?: unknown; groups?: unknown }
  const depth = typeof obj.depth === 'string' ? obj.depth : undefined
  const groups = Array.isArray(obj.groups)
    ? obj.groups
        .filter((g): g is string => typeof g === 'string')
        .map((key) => ({
          key,
          kind: key.startsWith('entity:') ? 'entity' : 'self',
          name: '',
        }))
    : []
  return { depth, groups }
}

function refKey(r: UsageCallRef): string {
  return `${r.kind}:${r.id}:${r.version}`
}

function stageLabel(fn: string, stage: string): string {
  if (fn === 'query_embedding') return '检索向量化'
  if (stage === 'select_groups') return '筛选记忆分组'
  if (stage.startsWith('read_group')) return '深读记忆分组'
  if (stage === 'answer') return `${functionLabel(fn)} · 生成回答`
  if (stage === 'selfcheck') return `${functionLabel(fn)} · 事实自查`
  if (stage === 'revise') return `${functionLabel(fn)} · 修订草稿`
  return functionLabel(fn)
}

function isPrepStep(fn: string, stage: string): boolean {
  return fn === 'query_embedding' || stage === 'select_groups' || stage.startsWith('read_group')
}

function isVerifyStep(fn: string, stage: string): boolean {
  return fn === 'selfcheck' || stage === 'selfcheck' || stage === 'revise'
}

/** Interactive visual flowchart tracing one model call end-to-end:
 *  Trigger -> Memory Retrieval & Plan -> Model Reasoning -> Self-Check -> Output & Actions. */
export function CallTraceFlow({
  call,
  onOpenSource,
}: {
  call: UsageCall
  onOpenSource: (id: string, version: number) => void
}) {
  const { state } = useStore()
  const trace = useUsageCallTrace(call.id, true)
  const [refFilter, setRefFilter] = useState<RefFilter>('all')
  const [refLimit, setRefLimit] = useState(REF_BATCH_INITIAL)
  const [showFullAnswer, setShowFullAnswer] = useState(false)
  const [payloadCallId, setPayloadCallId] = useState<string | null>(null)

  const data = trace.data
  const activeCall = data?.call ?? call
  const timing = activeCall.executionTiming
  const localPlan = useMemo(() => parseLocalPlan(activeCall.plan), [activeCall.plan])
  const planGroups = data?.planGroups && data.planGroups.length > 0 ? data.planGroups : localPlan.groups
  const depthText = recallDepthLabel(localPlan.depth || activeCall.tier)

  const depSet = useMemo(() => new Set(data?.turn?.dependencyKeys ?? []), [data?.turn?.dependencyKeys])
  const refs = useMemo(() => activeCall.refs ?? [], [activeCall.refs])
  const directRefs = useMemo(() => refs.filter((r) => depSet.has(refKey(r))), [depSet, refs])
  const claimCount = useMemo(() => refs.filter((r) => r.kind !== 'source').length, [refs])
  const sourceCount = useMemo(() => refs.filter((r) => r.kind === 'source').length, [refs])
  const deletedCount = useMemo(() => refs.filter((r) => r.deleted).length, [refs])

  const filteredRefs = useMemo(() => {
    const base =
      refFilter === 'direct'
        ? directRefs
        : refFilter === 'claim'
          ? refs.filter((r) => r.kind !== 'source')
          : refFilter === 'source'
            ? refs.filter((r) => r.kind === 'source')
            : refs
    // Put direct answer dependencies at the top so the user sees what actually grounded the reply first.
    if (depSet.size === 0 || refFilter === 'direct') return base
    return [...base].sort((a, b) => Number(depSet.has(refKey(b))) - Number(depSet.has(refKey(a))))
  }, [depSet, directRefs, refFilter, refs])

  const shownRefs = filteredRefs.slice(0, refLimit)
  const remainingRefs = filteredRefs.length - shownRefs.length

  const chain = data?.chain ?? []
  const prepSteps = chain.filter((c) => isPrepStep(c.function, c.stage))
  const verifySteps = chain.filter((c) => isVerifyStep(c.function, c.stage))
  const totalChainCost = chain.length > 0 ? chain.reduce((sum, c) => sum + (c.cost ?? 0), 0) : activeCall.cost
  const totalTokens = Math.max(activeCall.inputTokens + activeCall.outputTokens, 1)
  const inPct = Math.round((activeCall.inputTokens / totalTokens) * 100)
  const outPct = 100 - inPct

  const expectsGrounding = GROUNDING_PURPOSES.has(activeCall.purpose)
  const groundingTone =
    refs.length > 0 ? 'grounded' : expectsGrounding ? 'ungrounded' : 'system'

  const triggerThingId = data?.turn?.thingId ?? data?.run?.thingId ?? null
  const triggerThing = triggerThingId ? findThing(state, triggerThingId) : undefined

  const inv = data?.invocation
  const invBadge = inv ? outcomeBadge(inv.outcome) : null

  const answerText = data?.turn?.answer || data?.run?.outputPreview || ''
  const isLongAnswer = answerText.length > 260

  return (
    <div className="obs-flow" role="region" aria-label="模型调用全过程流程图">
      {/* Grounding verdict header */}
      <div className={`obs-flow-verdict ${groundingTone}`}>
        <div className="obs-flow-verdict-main">
          {groundingTone === 'grounded' ? (
            <ShieldCheck size={16} />
          ) : groundingTone === 'ungrounded' ? (
            <AlertTriangle size={16} />
          ) : (
            <Cpu size={16} />
          )}
          <span>
            {groundingTone === 'grounded' ? (
              directRefs.length > 0 ? (
                <>
                  <strong>有据可查</strong> · 召回送入 {refs.length} 条依据，回答直接依赖{' '}
                  <strong>{directRefs.length}</strong> 条
                </>
              ) : (
                <>
                  <strong>已注入依据</strong> · 本次向模型提供了 {refs.length} 条依据（{claimCount} 条记忆 · {sourceCount} 条原文）
                </>
              )
            ) : groundingTone === 'ungrounded' ? (
              <>
                <strong>未注入已存记忆或原文</strong> · 本次未附带记忆库依据，请核对回答是否基于通识
              </>
            ) : (
              <>
                <strong>系统处理环节</strong> · {functionLabel(activeCall.purpose)}
              </>
            )}
          </span>
        </div>
        <div className="obs-flow-verdict-meta">
          {chain.length > 1 && <span>串联 {chain.length} 次模型调用</span>}
          {timing?.totalMs ? (
            <span>端到端 {formatDurationMs(timing.totalMs)}</span>
          ) : activeCall.durationMs !== null ? (
            <span>耗时 {formatDurationMs(activeCall.durationMs)}</span>
          ) : null}
          <span>合计 {formatCost(totalChainCost)}</span>
        </div>
      </div>

      {trace.phase === 'loading' && (
        <div className="obs-flow-loading">
          <Spinner /> 正在拼装完整调用链路与依据明细…
        </div>
      )}

      {trace.phase === 'failed' && (
        <div className="obs-flow-note">
          <span>未能加载完整调用链（{trace.problem}），当前展示本条调用已记录的依据与耗时。</span>
          <Button size="sm" variant="quiet" onClick={trace.reload}>
            重试
          </Button>
        </div>
      )}

      {/* Visual 5-stage vertical flowchart */}
      <div className="obs-flow-steps">
        {/* Node 1: Trigger / Input */}
        <div className="obs-flow-node">
          <div className="obs-flow-badge step-1">
            {data?.turn ? <MessageSquare size={14} /> : data?.run ? <Bot size={14} /> : <Cpu size={14} />}
          </div>
          <div className="obs-flow-card">
            <div className="obs-flow-head">
              <span className="obs-flow-title">1. 触发输入</span>
              <div className="row" style={{ gap: 6 }}>
                <Tag tone="info">{functionLabel(activeCall.purpose)}</Tag>
                {depthText && <Tag>{depthText}</Tag>}
                {triggerThing && (
                  <Link className="obs-link-pill" to={`/t/${triggerThing.id}`}>
                    事项：{thingTitle(triggerThing)}
                    <ArrowUpRight size={12} />
                  </Link>
                )}
              </div>
            </div>
            {data?.turn?.question ? (
              <blockquote className="obs-flow-quote">「{data.turn.question}」</blockquote>
            ) : data?.run?.prompt ? (
              <blockquote className="obs-flow-quote">副手指令：{data.run.prompt}</blockquote>
            ) : (
              <div className="small muted">
                {activeCall.jobId
                  ? `由后台作业触发（任务 ID：${activeCall.jobId.slice(0, 8)}）`
                  : `由 ${functionLabel(activeCall.purpose)} 环节自动触发`}
              </div>
            )}
          </div>
        </div>

        <FlowConnector label="检索与上下文准备" ms={timing?.prepareMs} />

        {/* Node 2: Retrieval & Grounding */}
        <div className="obs-flow-node">
          <div className="obs-flow-badge step-2">
            <Database size={14} />
          </div>
          <div className="obs-flow-card">
            <div className="obs-flow-head">
              <span className="obs-flow-title">2. 记忆检索与依据装配</span>
              <div className="row" style={{ gap: 6 }}>
                <Tag tone={refs.length > 0 ? 'success' : expectsGrounding ? 'warning' : 'neutral'}>
                  送入 {refs.length} 条依据
                </Tag>
                {directRefs.length > 0 && <Tag tone="success">直接依赖 {directRefs.length} 条</Tag>}
                {inv?.inputBytes ? <Tag>上下文 {formatBytes(inv.inputBytes)}</Tag> : null}
                {deletedCount > 0 && <Tag tone="danger">{deletedCount} 条已删除</Tag>}
              </div>
            </div>

            {prepSteps.length > 0 && (
              <div className="obs-subchain" aria-label="检索前置调用链">
                <span className="tiny muted">前置检索调用：</span>
                {prepSteps.map((step, idx) => (
                  <span key={step.id} className="obs-subchain-item">
                    {idx > 0 && <span className="muted">→</span>}
                    <button
                      type="button"
                      className="obs-subchain-pill obs-subchain-btn"
                      title="点击查看此阶段完整提示词与请求体"
                      onClick={() => setPayloadCallId(step.id)}
                    >
                      <Code2 size={11} />
                      <strong>{stageLabel(step.function, step.stage)}</strong>
                      <span className="muted">{step.model}</span>
                      {step.durationMs !== null && <span className="obs-mono">{formatDurationMs(step.durationMs)}</span>}
                    </button>
                  </span>
                ))}
              </div>
            )}

            {planGroups.length > 0 && (
              <div className="obs-flow-row">
                <span className="tiny muted">拉取记忆分组：</span>
                <div className="row" style={{ gap: 5 }}>
                  {planGroups.map((g) => (
                    <Tag key={g.key} tone={g.kind === 'entity' ? 'info' : 'neutral'}>
                      {planGroupLabel(g)}
                    </Tag>
                  ))}
                </div>
              </div>
            )}

            {inv && inv.gaps.length > 0 && (
              <div className="obs-flow-warn">
                <AlertTriangle size={13} />
                <span>已知上下文缺口：{inv.gaps.map((g) => gapLabel(g)).join('；')}</span>
              </div>
            )}

            {refs.length === 0 ? (
              <div className="small muted">
                本次调用的输入清单里没有附带已存记忆或来源原文。
              </div>
            ) : (
              <div className="obs-flow-evidence">
                <div className="obs-flow-ev-filters" role="group" aria-label="筛选本步拉取的依据">
                  <Chip
                    on={refFilter === 'all'}
                    onToggle={() => {
                      setRefFilter('all')
                      setRefLimit(REF_BATCH_INITIAL)
                    }}
                  >
                    全部依据（{refs.length}）
                  </Chip>
                  {directRefs.length > 0 && (
                    <Chip
                      on={refFilter === 'direct'}
                      onToggle={() => {
                        setRefFilter(refFilter === 'direct' ? 'all' : 'direct')
                        setRefLimit(REF_BATCH_INITIAL)
                      }}
                    >
                      回答直接依赖（{directRefs.length}）
                    </Chip>
                  )}
                  {claimCount > 0 && (
                    <Chip
                      on={refFilter === 'claim'}
                      onToggle={() => {
                        setRefFilter(refFilter === 'claim' ? 'all' : 'claim')
                        setRefLimit(REF_BATCH_INITIAL)
                      }}
                    >
                      记忆（{claimCount}）
                    </Chip>
                  )}
                  {sourceCount > 0 && (
                    <Chip
                      on={refFilter === 'source'}
                      onToggle={() => {
                        setRefFilter(refFilter === 'source' ? 'all' : 'source')
                        setRefLimit(REF_BATCH_INITIAL)
                      }}
                    >
                      来源原文（{sourceCount}）
                    </Chip>
                  )}
                </div>

                <div className="obs-refs">
                  {shownRefs.map((ref) => {
                    const isSource = ref.kind === 'source'
                    const isChunk = ref.kind === 'chunk'
                    const isClaim = ref.kind === 'claim'
                    const isDirect = depSet.has(refKey(ref))
                    return (
                      <div key={refKey(ref)} className={`obs-ref-card${isDirect ? ' direct' : ''}`}>
                        <div className="grow stack-sm" style={{ gap: 2 }}>
                          <div className="row" style={{ gap: 6 }}>
                            {isDirect && <Tag tone="success">回答直接依赖</Tag>}
                            <Tag tone={isSource || isChunk ? 'info' : 'neutral'}>{refKindLabel(ref.kind)}</Tag>
                            <span className="tiny muted">调用时第 {ref.version} 版</span>
                            {ref.deleted && <Tag tone="danger">当前已删除</Tag>}
                          </div>
                          <div className="obs-ref-text">
                            {ref.deleted ? '原记录已删除，仅保留当时引用编号。' : ref.text || '（当前无预览文本）'}
                          </div>
                        </div>
                        {!ref.deleted &&
                          (isSource ? (
                            <button
                              type="button"
                              className="obs-link-pill"
                              onClick={() => onOpenSource(ref.id, ref.version)}
                            >
                              <FileText size={12} />
                              看原文
                            </button>
                          ) : isChunk && ref.sourceId ? (
                            <button
                              type="button"
                              className="obs-link-pill"
                              onClick={() => onOpenSource(ref.sourceId!, ref.sourceVersion ?? 1)}
                            >
                              <FileText size={12} />
                              看所属原文
                            </button>
                          ) : isClaim ? (
                            <Link className="obs-link-pill" to={`/library?m=${encodeURIComponent(ref.id)}`}>
                              看记忆
                              <ArrowUpRight size={12} />
                            </Link>
                          ) : null)}
                      </div>
                    )
                  })}
                  {remainingRefs > 0 && (
                    <div className="obs-refs-more row">
                      <button
                        type="button"
                        className="link-btn"
                        onClick={() => setRefLimit((n) => n + REF_BATCH_STEP)}
                      >
                        再看 {Math.min(REF_BATCH_STEP, remainingRefs)} 条依据（还剩 {remainingRefs} 条）
                      </button>
                    </div>
                  )}
                </div>
              </div>
            )}
          </div>
        </div>

        <FlowConnector label="模型推理" ms={timing?.answerMs ?? activeCall.durationMs ?? undefined} />

        {/* Node 3: Model Reasoning */}
        <div className="obs-flow-node">
          <div className="obs-flow-badge step-3">
            <Sparkles size={14} />
          </div>
          <div className="obs-flow-card">
            <div className="obs-flow-head">
              <span className="obs-flow-title">3. 模型推理生成</span>
              <div className="row" style={{ gap: 6 }}>
                <Tag tone="info">{activeCall.model || '未记录模型'}</Tag>
                {invBadge && <Tag tone={invBadge.tone}>{invBadge.text}</Tag>}
                {inv?.unsupportedFallback !== undefined && inv.unsupportedFallback !== null && (
                  <Tag tone="warning">兼容模式回退</Tag>
                )}
                {inv && inv.attempt > 1 && (
                  <Tag tone="warning">
                    第 {inv.attempt}/{inv.attemptLimit} 次尝试
                  </Tag>
                )}
                {inv?.id && (
                  <button
                    type="button"
                    className={`obs-link-pill${inv.hasPayload ? ' obs-payload-pill' : ''}`}
                    onClick={() => setPayloadCallId(inv.id)}
                  >
                    <Code2 size={12} />
                    查看完整请求体
                  </button>
                )}
              </div>
            </div>
            <div className="meta" style={{ marginTop: 0 }}>
              {(inv?.provider || activeCall.agentId) && <span>渠道：{inv?.provider || activeCall.agentId}</span>}
              {inv?.promptName && <span>提示词：{inv.promptName}</span>}
              {inv?.schemaName && <span>输出约束：{inv.schemaName}</span>}
              {inv?.accountingState && <span>记账：{accountingLabel(inv.accountingState)}</span>}
              <span>花费：{formatCost(activeCall.cost)}</span>
              {activeCall.durationMs !== null && <span>调用耗时：{formatDurationMs(activeCall.durationMs)}</span>}
            </div>
            {inv?.errorCode && <div className="small warn-text">异常原因：{reasonLabel(inv.errorCode)}</div>}
            <div className="obs-token-meter">
              <div className="obs-token-meter-head tiny muted">
                <span>输入上下文 {formatTokens(activeCall.inputTokens)}（{inPct}%）</span>
                <span>模型输出 {formatTokens(activeCall.outputTokens)}（{outPct}%）</span>
              </div>
              <div className="obs-mix-bar" aria-hidden="true">
                <span className="obs-mix-seg" style={{ width: `${Math.max(4, inPct)}%`, background: 'var(--chart-1)' }} />
                <span className="obs-mix-seg" style={{ width: `${Math.max(4, outPct)}%`, background: 'var(--chart-2)' }} />
              </div>
            </div>
          </div>
        </div>

        {/* Node 4: Self-check (always shown for interactive/deputy or when verify steps exist) */}
        {(verifySteps.length > 0 || (timing && timing.selfcheckMs > 0) || expectsGrounding) && (
          <>
            <FlowConnector label="事实自查" ms={timing?.selfcheckMs} />
            <div className="obs-flow-node">
              <div className={`obs-flow-badge step-4${verifySteps.length === 0 && !(timing && timing.selfcheckMs > 0) ? ' muted' : ''}`}>
                <ShieldCheck size={14} />
              </div>
              <div className="obs-flow-card">
                <div className="obs-flow-head">
                  <span className="obs-flow-title">4. 自查与事实核验</span>
                  {verifySteps.length > 0 ? (
                    <Tag tone="success">已执行 {verifySteps.length} 轮核验</Tag>
                  ) : timing && timing.selfcheckMs > 0 ? (
                    <Tag tone="success">耗时 {formatDurationMs(timing.selfcheckMs)}</Tag>
                  ) : (
                    <Tag>本次未触发额外自查</Tag>
                  )}
                </div>
                {verifySteps.length > 0 ? (
                  <div className="obs-subchain">
                    {verifySteps.map((step) => {
                      const st = outcomeBadge(step.outcome)
                      return (
                        <button
                          key={step.id}
                          type="button"
                          className="obs-subchain-pill obs-subchain-btn"
                          title="点击查看自查阶段完整提示词与请求体"
                          onClick={() => setPayloadCallId(step.id)}
                        >
                          <Code2 size={11} />
                          <strong>{stageLabel(step.function, step.stage)}</strong>
                          <Tag tone={st.tone}>{st.text}</Tag>
                          {step.durationMs !== null && <span className="obs-mono">{formatDurationMs(step.durationMs)}</span>}
                        </button>
                      )
                    })}
                  </div>
                ) : (
                  <div className="small muted">
                    {timing && timing.selfcheckMs > 0
                      ? '模型输出后在写回前经过了内置自查校验。'
                      : '当前档位或内容无需额外二次核验，直接进入输出与写回。'}
                  </div>
                )}
              </div>
            </div>
          </>
        )}

        <FlowConnector label="结果落地" ms={timing?.writebackMs} />

        {/* Node 5: Output & Workspace Writeback */}
        <div className="obs-flow-node">
          <div className="obs-flow-badge step-5">
            <CheckCircle2 size={14} />
          </div>
          <div className="obs-flow-card">
            <div className="obs-flow-head">
              <span className="obs-flow-title">5. 回答输出与工作区落地</span>
              <div className="row" style={{ gap: 6 }}>
                {(data?.actions.length ?? 0) > 0 ? (
                  <Tag tone="success">执行了 {data!.actions.length} 项变更</Tag>
                ) : (
                  <Tag>未改动工作区事项</Tag>
                )}
              </div>
            </div>

            {answerText ? (
              <div className="obs-flow-answer">
                <p>{showFullAnswer || !isLongAnswer ? answerText : `${answerText.slice(0, 260)}…`}</p>
                {isLongAnswer && (
                  <button
                    type="button"
                    className="link-btn"
                    onClick={() => setShowFullAnswer((v) => !v)}
                  >
                    {showFullAnswer ? '收起回答全文' : '展开回答全文'}
                  </button>
                )}
              </div>
            ) : (
              <div className="small muted">
                {data?.run?.error
                  ? `执行出错：${data.run.error}`
                  : '本次调用为内部处理或无对话回答文本。'}
              </div>
            )}

            {data && data.actions.length > 0 && (
              <div className="obs-flow-actions">
                {data.actions.map((act) => (
                  <div key={act.id} className="obs-ref-card">
                    <div className="grow stack-sm" style={{ gap: 2 }}>
                      <div className="row" style={{ gap: 6 }}>
                        <Tag tone={act.undoneAt ? 'warning' : 'success'}>
                          {act.undoneAt ? '已撤销' : '已写入'}
                        </Tag>
                        <span className="item-title">{act.summary || functionLabel(act.source)}</span>
                        <span className="tiny muted">影响 {act.changes} 行</span>
                      </div>
                    </div>
                    {act.itemIds.map((itemId) => {
                      const found = findThing(state, itemId)
                      return found ? (
                        <Link key={itemId} className="obs-link-pill" to={`/t/${itemId}`}>
                          {thingTitle(found)}
                          <ArrowUpRight size={12} />
                        </Link>
                      ) : null
                    })}
                  </div>
                ))}
              </div>
            )}
          </div>
        </div>
      </div>
      {payloadCallId && <CallPayloadSheet callId={payloadCallId} onClose={() => setPayloadCallId(null)} />}
    </div>
  )
}

function FlowConnector({ label, ms }: { label: string; ms?: number }) {
  return (
    <div className="obs-flow-conn" aria-hidden="true">
      <span className="obs-flow-rail" />
      <span className="obs-flow-pill">
        <ArrowDown size={11} />
        {label}
        {ms !== undefined && ms > 0 ? ` · ${formatDurationMs(ms)}` : ''}
      </span>
    </div>
  )
}
