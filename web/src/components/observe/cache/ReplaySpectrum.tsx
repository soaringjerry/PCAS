import { memo, useMemo } from 'react'
import { ArrowUpRight } from 'lucide-react'
import { PromptSegmentRuler } from './PromptSegmentRuler'
import { cents, rate, readRatio, shortBand, spectrum } from './spectrum'
import { formatByteCount, type CacheXRayReport } from './types'

interface Props {
  report: CacheXRayReport
  onOpen?: () => void
  /** One-based tool-loop index. Diff coordinates and estimated waste are always call-wide. */
  activeRound?: number
}

export const ReplaySpectrum = memo(function ReplaySpectrum({ report, onOpen, activeRound }: Props) {
  const { band, fracture, text, status } = useMemo(() => spectrum(report), [report])
  const round = report.rounds.find(r => r.round === activeRound && r.label !== '合计')
  const hit = round ? readRatio(round) : report.verdict.hitRatio
  const scope = round ? `R${round.round}` : '命中'
  const hitHint = round
    ? `第 ${round.round} 轮命中率${round.movingBreakpoint ? ' · 缓存断点已移动' : ''}`
    : '本次调用命中率'
  const location = text && fracture !== null
    ? `${shortBand(band?.bp) ?? text.segmentLabel} · ${formatByteCount(fracture)}`
    : status
  const cost = report.verdict.wastedUsd
  return (
    <section className="cx-replay" aria-label="回放缓存 X 光">
      <div className="cx-replay-head">
        <strong className="cx-replay-name">前缀缓存</strong>
        <span className="cx-replay-hit" title={hitHint}>
          {scope} <b>{rate(hit)}</b>
          {round?.movingBreakpoint && <small> BP+</small>}
        </span>
        <PromptSegmentRuler key={report.current?.callId} report={report} onFracture={onOpen} />
        <span className="cx-replay-loc" data-cut={fracture !== null} title={text ? `${location} · 第 ${text.line} 行第 ${text.column} 列` : status}>
          {location}
          {text && <span className="cx-replay-line"> · {text.line}:{text.column}</span>}
        </span>
        <span className="cx-replay-cost" data-known={cost !== null} title="相对基线，本次调用因缓存变化预计多花的美分">
          <span>{cost === null ? '多花 ' : '约多花 '}</span>{cents(cost)}
        </span>
        {onOpen && (
          <button type="button" className="cx-replay-open" onClick={onOpen} aria-label="在组装中查看缓存 X 光">
            <span>组装</span><ArrowUpRight size={13} aria-hidden="true" />
          </button>
        )}
      </div>
    </section>
  )
})
