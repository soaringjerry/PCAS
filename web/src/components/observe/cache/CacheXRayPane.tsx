import { useRef, useState } from 'react'
import { RotateCw, ScanLine } from 'lucide-react'
import { useModelCallCacheXRay } from '../../../store/observe'
import { Button, Spinner, Tag } from '../../ui'
import { BaselinePicker } from './BaselinePicker'
import { CacheVerdictBanner } from './CacheVerdictBanner'
import { CacheWaterfall } from './CacheWaterfall'
import { DivergenceDiff } from './DivergenceDiff'
import { PromptSegmentRuler } from './PromptSegmentRuler'

/** Precision prompt-cache breakpoint X-ray for the selected model call. */
export function CacheXRayPane({ callId, embedded = false }: { callId: string | null; embedded?: boolean }) {
  const [choice, setChoice] = useState<{ callId: string | null; compareTo: string | null }>({ callId, compareTo: null })
  const compareTo = choice.callId === callId ? choice.compareTo : null
  const xray = useModelCallCacheXRay(callId, compareTo)
  const diffRef = useRef<HTMLElement>(null)
  const report = xray.data
  const statusClass = embedded ? 'row obs-meta-text' : 'obs-empty-callout cx-empty'

  if (!callId) {
    return (
      <div className={statusClass} role="status">
        <ScanLine size={18} aria-hidden="true" />
        <span>先在左侧选中一次模型调用，再看它的提示词缓存断点。</span>
      </div>
    )
  }
  if (xray.phase === 'loading') {
    return (
      <div className={statusClass} role="status">
        <Spinner />
        <span>正在比对提示词缓存…</span>
      </div>
    )
  }
  const emptyReport = report && report.segments.current.length === 0 &&
    (report.status === 'payload_unavailable' || (!report.rounds.length && !report.verdict.text && !report.divergence))
  if (xray.notFound || (embedded && emptyReport)) {
    return (
      <div className={statusClass} role="status">
        <ScanLine size={14} aria-hidden="true" />
        <span>{report?.status === 'payload_unavailable'
          ? '这次调用未发送或未保存 Prompt，无缓存 X 光数据'
          : '这次调用暂时没有缓存 X 光数据'}</span>
      </div>
    )
  }
  if (xray.phase === 'failed' || !report) {
    return (
      <div className={statusClass} role="alert">
        <span>缓存 X 光没读出来：{xray.problem}</span>
        <Button size="sm" icon={<RotateCw size={13} />} onClick={xray.reload}>
          重试
        </Button>
      </div>
    )
  }

  const fracture = report.divergence?.byteOffset ?? null
  const jumpToDiff = () => {
    const el = diffRef.current
    if (!el) return
    el.scrollIntoView({ behavior: 'smooth', block: 'start' })
    el.focus({ preventScroll: true })
  }

  return (
    <div className={embedded ? 'cx-pane' : 'obs-wb-pane cx-pane'}>
      <CacheVerdictBanner key={report.baseline?.callId} divergence={report.divergence} verdict={report.verdict} causes={report.causes} />
      <PromptSegmentRuler
        current={report.segments.current}
        baseline={report.segments.baseline}
        commonPrefixBytes={report.commonPrefixBytes}
        fractureByte={report.baseline ? fracture : null}
        onFracture={jumpToDiff}
      >
        <BaselinePicker
          baselineMode={report.baselineMode}
          baseline={report.baseline}
          candidates={report.candidates}
          compareTo={compareTo}
          onSelectBaseline={(id) => setChoice({ callId, compareTo: id })}
        />
        {report.status === 'no_baseline' || !report.baseline ? (
          <p className="obs-meta-text cx-note" role="status">没有可比较的上一次调用，下面只显示本次的分段结构。</p>
        ) : (
          <div className="cx-flags">
            {report.toolsEqual !== null && <Tag tone={report.toolsEqual ? 'success' : 'danger'}>{report.toolsEqual ? '工具定义一致' : '工具定义变了'}</Tag>}
            {report.instructionsEqual !== null && <Tag tone={report.instructionsEqual ? 'success' : 'danger'}>{report.instructionsEqual ? '系统指令一致' : '系统指令变了'}</Tag>}
            {report.breakpoints.map((b) => (
              <Tag key={b.id} tone={b.hit ? 'success' : 'warning'}>
                {b.label || b.id} {b.hit ? '命中' : '未命中'}
              </Tag>
            ))}
          </div>
        )}
      </PromptSegmentRuler>
      {report.divergence && <DivergenceDiff ref={diffRef} divergence={report.divergence} />}
      <CacheWaterfall rounds={report.rounds} />
    </div>
  )
}

export default CacheXRayPane
