import { useRef, useState } from 'react'
import { ChevronDown, RotateCw, ScanLine } from 'lucide-react'
import { useModelCallCacheXRay } from '../../../store/observe'
import { Button, Spinner } from '../../ui'
import { BaselinePicker } from './BaselinePicker'
import { CacheVerdictBanner } from './CacheVerdictBanner'
import { CacheWaterfall } from './CacheWaterfall'
import { DivergenceDiff } from './DivergenceDiff'
import { PromptSegmentRuler } from './PromptSegmentRuler'
import { shortBand, spectrum } from './spectrum'
import { formatByteCount } from './types'

export function CacheXRayPane({ callId, embedded = false, showDiffInitially = false }: { callId: string | null; embedded?: boolean; showDiffInitially?: boolean }) {
  const [choice, setChoice] = useState<{ callId: string | null; compareTo: string | null }>({
    callId,
    compareTo: null,
  })
  const [roundsOpen, setRoundsOpen] = useState(!embedded)
  const [diffOpen, setDiffOpen] = useState(!embedded || showDiffInitially)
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
  const resetBaseline = compareTo && (
    <button type="button" className="cx-auto-reset" onClick={() => setChoice({ callId, compareTo: null })}>切回自动</button>
  )
  if (xray.notFound || (embedded && emptyReport && !compareTo && !report?.candidates.length)) {
    return (
      <div className={statusClass} role="status">
        <ScanLine size={14} aria-hidden="true" />
        <span>
          {report?.status === 'payload_unavailable'
            ? '这次调用未发送或未保存 Prompt，无缓存 X 光数据'
            : '这次调用暂时没有缓存 X 光数据'}
        </span>
        {resetBaseline}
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
        {resetBaseline}
      </div>
    )
  }

  const { band, end, status, text, fracture, comparable } = spectrum(report)
  const canToggleRounds = embedded && report.rounds.length > 1
  const showRounds = (!embedded || canToggleRounds) && roundsOpen && report.rounds.length > 0
  const openAndFocusDiff = () => {
    if (!text) return
    setDiffOpen(true)
    window.requestAnimationFrame(() => {
      const el = diffRef.current
      if (!el) return
      el.scrollIntoView({ block: 'nearest' })
      el.focus({ preventScroll: true })
    })
  }

  return (
    <div className={embedded ? 'cx-pane cx-embedded' : 'obs-wb-pane cx-pane'}>
      <div className="cx-instrument">
        <CacheVerdictBanner
          key={report.baseline?.callId}
          verdict={report.verdict}
          causes={comparable ? report.causes : report.causes.filter(c => c.code !== 'unknown')}
          roundsSlot={canToggleRounds && (
            <button type="button" className="cx-round-toggle" aria-expanded={roundsOpen} onClick={() => setRoundsOpen(v => !v)}>
              {report.rounds.length} 轮用量 <ChevronDown size={13} aria-hidden="true" />
            </button>
          )}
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

        <PromptSegmentRuler report={report} onFracture={openAndFocusDiff} />
        <div className="cx-strip">
          {text && fracture !== null ? (
            <>
              <button className="cx-diff-toggle" type="button" aria-expanded={diffOpen} onClick={() => setDiffOpen(v => !v)}>
                <strong>{band && `${shortBand(band.bp)} · `}{formatByteCount(fracture)}</strong>
                <span>第 {text.line} 行 {text.column} 列</span>
                <span>{diffOpen ? '收起差异' : '查看差异'}</span>
                <ChevronDown size={13} aria-hidden="true" />
              </button>
              {text.segmentLabel && <span>{text.segmentLabel} · 段内第 {text.sectionLine} 行</span>}
            </>
          ) : (comparable || !report.verdict.text) && <span role="status">{status}</span>}
          {end > 0 && (
            <span className="cx-length">
              {comparable && <>共同前缀 <b>{formatByteCount(report.commonPrefixBytes)}</b> / </>}
              {formatByteCount(end)}
            </span>
          )}
        </div>
        {text && diffOpen && <DivergenceDiff ref={diffRef} divergence={text} fracture={fracture} />}
        {showRounds && <CacheWaterfall rounds={report.rounds} />}
      </div>
    </div>
  )
}

export default CacheXRayPane
