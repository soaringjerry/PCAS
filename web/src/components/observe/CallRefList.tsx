import { useState } from 'react'
import { Link } from 'react-router'
import { ArrowUpRight, ChevronDown, ChevronRight, Code2, FileText, GitCommitHorizontal } from 'lucide-react'
import {
  formatDurationMs,
  formatTokens,
  refKindLabel,
  summarizeUsageRefs,
  type UsageCallRef,
} from '../../domain/observe'
import { useUsageCallById } from '../../store/observe'
import { Button, Spinner, Tag } from '../ui'
import { CallTraceFlow } from './CallTraceFlow'

export const REF_INLINE_LIMIT = 3
export const REF_EXPAND_INITIAL = 12
export const REF_EXPAND_STEP = 30

export function CallRefRow({
  refItem,
  direct,
  onOpenSource,
}: {
  refItem: UsageCallRef
  direct?: boolean
  onOpenSource: (id: string, version: number) => void
}) {
  const isSource = refItem.kind === 'source'
  const isChunk = refItem.kind === 'chunk'
  const isClaim = refItem.kind === 'claim'
  const tagTone = isSource || isChunk ? 'info' : 'neutral'
  return (
    <div className={`obs-ref-card${direct ? ' direct' : ''}`}>
      <div className="grow stack-sm" style={{ gap: 2 }}>
        <div className="row" style={{ gap: 6 }}>
          {direct && <Tag tone="success">回答直接依赖</Tag>}
          <Tag tone={tagTone}>{refKindLabel(refItem.kind)}</Tag>
          <span className="tiny muted">调用时第 {refItem.version} 版</span>
          {refItem.deleted && <Tag tone="danger">当前已删除</Tag>}
        </div>
        <div className="obs-ref-text">
          {refItem.deleted ? '原记录已删除，仅保留当时引用编号。' : refItem.text || '（当前无预览文本）'}
        </div>
      </div>
      {!refItem.deleted &&
        (isSource ? (
          <button type="button" className="obs-link-pill" onClick={() => onOpenSource(refItem.id, refItem.version)}>
            <FileText size={12} />
            看原文
          </button>
        ) : isChunk && refItem.sourceId ? (
          <button
            type="button"
            className="obs-link-pill"
            onClick={() => onOpenSource(refItem.sourceId!, refItem.sourceVersion ?? 1)}
          >
            <FileText size={12} />
            看所属原文
          </button>
        ) : isClaim ? (
          <Link className="obs-link-pill" to={`/library?m=${encodeURIComponent(refItem.id)}`}>
            看记忆
            <ArrowUpRight size={12} />
          </Link>
        ) : null)}
    </div>
  )
}

export function CallRefList({
  refs,
  defaultOpen,
  onOpenSource,
}: {
  refs: UsageCallRef[]
  defaultOpen?: boolean
  onOpenSource: (id: string, version: number) => void
}) {
  const autoOpen = defaultOpen ?? refs.length <= REF_INLINE_LIMIT
  const [manualOpen, setManualOpen] = useState<boolean | null>(null)
  const [visibleCount, setVisibleCount] = useState(REF_EXPAND_INITIAL)
  const open = manualOpen ?? autoOpen

  if (refs.length === 0) {
    return <p className="tiny muted" style={{ margin: 0 }}>本次调用未引用记忆或原文。</p>
  }

  const shown = open ? refs.slice(0, Math.max(REF_INLINE_LIMIT, visibleCount)) : []
  const remaining = refs.length - shown.length

  return (
    <div className="obs-refs-block">
      {refs.length > REF_INLINE_LIMIT && (
        <button
          type="button"
          className="obs-refs-toggle"
          aria-expanded={open}
          onClick={() => setManualOpen(!open)}
        >
          {open ? <ChevronDown size={13} /> : <ChevronRight size={13} />}
          <span>
            引用了 {refs.length} 条依据（{summarizeUsageRefs(refs)}）
          </span>
          <span className="obs-refs-action">{open ? '收起' : '展开查看'}</span>
        </button>
      )}
      {open && (
        <div className="obs-refs">
          {shown.map((ref) => (
            <CallRefRow
              key={`${ref.kind}:${ref.id}:${ref.version}`}
              refItem={ref}
              onOpenSource={onOpenSource}
            />
          ))}
          {remaining > 0 && (
            <div className="obs-refs-more row">
              <button
                type="button"
                className="link-btn"
                onClick={() => setVisibleCount((n) => n + REF_EXPAND_STEP)}
              >
                再显示 {Math.min(REF_EXPAND_STEP, remaining)} 条（还剩 {remaining} 条）
              </button>
              <button type="button" className="link-btn muted" onClick={() => setManualOpen(false)}>
                收起依据
              </button>
            </div>
          )}
        </div>
      )}
    </div>
  )
}

/** Lazily loads one usage call by ID and renders its cited references, full visual
 *  execution trace flow, and optional raw payload button inline inside Activity or Orders. */
export function InlineCallInspector({
  usageId,
  callId,
  toolCalls,
  toolRounds,
  onOpenSource,
  onInspectPayload,
}: {
  usageId: string
  callId?: string
  toolCalls?: number
  toolRounds?: number
  onOpenSource: (id: string, version: number) => void
  onInspectPayload?: (callId: string) => void
}) {
  const { phase, data, problem, notFound, reload } = useUsageCallById(usageId, Boolean(usageId))
  const [flowOpen, setFlowOpen] = useState(false)

  if (phase === 'loading' && !data) {
    return (
      <div className="obs-inline-inspector row muted" style={{ padding: '8px 10px', fontSize: 12 }}>
        <Spinner /> 正在加载引用依据与执行链路…
      </div>
    )
  }
  if (phase === 'failed' || !data) {
    return (
      <div className="obs-inline-inspector row" style={{ padding: '8px 10px', fontSize: 12, gap: 8 }}>
        <span className="muted">
          {notFound ? '未找到该次调用的引用明细（可能已清理）。' : `加载失败：${problem || '请稍后重试'}`}
        </span>
        {!notFound && (
          <Button size="sm" variant="quiet" onClick={reload}>
            重试
          </Button>
        )}
      </div>
    )
  }

  const effectiveCallId = callId || data.callId || ''
  return (
    <div
      className="obs-inline-inspector stack-sm"
      style={{
        marginTop: 6,
        padding: '10px 12px',
        borderRadius: 'var(--r-sm)',
        background: 'var(--elevated-2)',
        border: '1px solid var(--sep)',
        gap: 8,
      }}
    >
      <div className="obs-mini-pipe">
        <span className={`obs-pipe-chip${data.refs.length > 0 ? ' grounded' : ''}`}>
          ① {data.refs.length > 0 ? `拉取 ${data.refs.length} 条依据` : '未引用记忆'}
        </span>
        <span className="obs-pipe-arrow" aria-hidden="true">→</span>
        <span className="obs-pipe-chip">
          ②{' '}
          {toolCalls && toolCalls > 0
            ? `多轮推理 ${toolRounds || 1}轮·${toolCalls}步 · `
            : '推理 '}
          {data.durationMs !== null ? formatDurationMs(data.durationMs) : formatTokens(data.inputTokens + data.outputTokens)}
        </span>
        {data.executionTiming && (
          <>
            <span className="obs-pipe-arrow" aria-hidden="true">→</span>
            <span className="obs-pipe-chip">
              ③ {data.executionTiming.selfcheckMs > 0 ? `自查 ${formatDurationMs(data.executionTiming.selfcheckMs)}` : '免自查'}
            </span>
          </>
        )}
        <button
          type="button"
          className={`obs-flow-toggle${flowOpen ? ' active' : ''}`}
          aria-expanded={flowOpen}
          onClick={() => setFlowOpen((v) => !v)}
        >
          <GitCommitHorizontal size={13} />
          {flowOpen ? '收起全过程流程图' : '全过程流程图'}
        </button>
        {effectiveCallId && onInspectPayload && (
          <button
            type="button"
            className={`obs-link-pill${data.hasPayload ? ' obs-payload-pill' : ''}`}
            onClick={() => onInspectPayload(effectiveCallId)}
          >
            <Code2 size={12} />
            查看请求体
          </button>
        )}
      </div>

      {flowOpen ? (
        <CallTraceFlow call={data} onOpenSource={onOpenSource} />
      ) : (
        <CallRefList refs={data.refs} defaultOpen={data.refs.length <= REF_INLINE_LIMIT} onOpenSource={onOpenSource} />
      )}
    </div>
  )
}
