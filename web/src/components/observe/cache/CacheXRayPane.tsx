import { useRef, useState } from 'react'
import { RotateCw, ScanLine } from 'lucide-react'
import { useModelCallCacheXRay } from '../../../store/observe'
import { Button, Spinner, Tag } from '../../ui'
import { BaselinePicker } from './BaselinePicker'
import { CacheVerdictBanner } from './CacheVerdictBanner'
import { CacheWaterfall } from './CacheWaterfall'
import { DivergenceDiff } from './DivergenceDiff'
import { PromptSegmentRuler } from './PromptSegmentRuler'

/** Linear 4.0 Single-Card Prompt Cache X-Ray Instrument.
 *  When embedded in TraceWorkbench `组装`, collapses the diff drawer by default (~120px tall)
 *  so `Prompt 组装分层 (L1–L4)` stays immediately visible above the fold. */
export function CacheXRayPane({ callId, embedded = false }: { callId: string | null; embedded?: boolean }) {
  const [choice, setChoice] = useState<{ callId: string | null; compareTo: string | null }>({
    callId,
    compareTo: null,
  })
  const [diffOpen, setDiffOpen] = useState(!embedded)
  const compareTo = choice.callId === callId ? choice.compareTo : null
  const xray = useModelCallCacheXRay(callId, compareTo)
  const diffRef = useRef<HTMLElement>(null)
  const report = xray.data
  const statusClass = embedded ? 'row obs-meta-text' : 'obs-empty-callout cx-empty'

  if (!callId) {
    return (
      <div className={statusClass} role="status">
        <ScanLine size={16} aria-hidden="true" />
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
  const emptyReport =
    report &&
    report.segments.current.length === 0 &&
    (report.status === 'payload_unavailable' || (!report.rounds.length && !report.verdict.text && !report.divergence))
  if (xray.notFound || (embedded && emptyReport)) {
    return (
      <div className={statusClass} role="status">
        <ScanLine size={14} aria-hidden="true" />
        <span>
          {report?.status === 'payload_unavailable'
            ? '这次调用未发送或未保存 Prompt，无缓存 X 光数据'
            : '这次调用暂时没有缓存 X 光数据'}
        </span>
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
  const openAndFocusDiff = () => {
    if (!report.divergence) return
    setDiffOpen(true)
    window.requestAnimationFrame(() => {
      const el = diffRef.current
      if (!el) return
      el.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
      el.focus({ preventScroll: true })
    })
  }

  return (
    <div className={embedded ? 'cx-pane cx-embedded' : 'obs-wb-pane cx-pane'}>
      <div className="cx-card">
        <CacheVerdictBanner
          key={report.baseline?.callId}
          verdict={report.verdict}
          causes={report.causes}
          rightSlot={
            <BaselinePicker
              baselineMode={report.baselineMode}
              baseline={report.baseline}
              candidates={report.candidates}
              compareTo={compareTo}
              onSelectBaseline={(id) => setChoice({ callId, compareTo: id })}
            />
          }
        />

        <PromptSegmentRuler
          current={report.segments.current}
          baseline={report.segments.baseline}
          commonPrefixBytes={report.commonPrefixBytes}
          fractureByte={report.baseline ? fracture : null}
          divergence={report.divergence}
          diffOpen={diffOpen}
          onToggleDiff={() => setDiffOpen((v) => !v)}
          onFracture={openAndFocusDiff}
        >
          {report.status === 'no_baseline' || !report.baseline ? (
            <span className="obs-meta-text cx-note" role="status">首次调用（无上一轮对比基线）</span>
          ) : (
            <span className="cx-flags">
              {report.toolsEqual === false && <Tag tone="danger">工具定义变化</Tag>}
              {report.instructionsEqual === false && <Tag tone="danger">系统指令变化</Tag>}
            </span>
          )}
        </PromptSegmentRuler>

        {report.divergence && diffOpen && <DivergenceDiff ref={diffRef} divergence={report.divergence} />}
      </div>

      {!embedded && report.rounds.length > 0 && <CacheWaterfall rounds={report.rounds} />}
    </div>
  )
}

export default CacheXRayPane
