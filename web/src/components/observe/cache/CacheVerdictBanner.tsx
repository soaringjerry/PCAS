import { useState, type ReactNode } from 'react'
import { ChevronDown } from 'lucide-react'
import { cents, rate } from './spectrum'
import type { CacheCause, CacheVerdict } from './types'

export function CacheVerdictBanner({
  verdict,
  causes,
  rightSlot,
  roundsSlot,
}: {
  verdict: CacheVerdict
  causes: CacheCause[]
  rightSlot?: ReactNode
  roundsSlot?: ReactNode
}) {
  const [openCode, setOpenCode] = useState<string | null>(null)
  const open = causes.find((c) => c.code === openCode)
  const pct = rate(verdict.hitRatio)
  // The server may already include the offset, USD price and first cause in its sentence.
  // Those values have dedicated displays, with the full sentence retained in the title.
  const title = verdict.text
    .replace(/^前缀在第 \d+ 字节（.*?）处分歧 · /, '')
    .replace(/ · 多花约 \$[\d.]+$/, '')
  const summary = title.startsWith('跨轮缓存命中 ') || causes.some(c => c.label === title) ? '' : title
  return (
    <div className={`cx-head cx-tone-${verdict.tone}`} aria-label="缓存诊断结论">
      <div className="cx-head-main">
        <span
          className="cx-hit"
          role="meter"
          aria-label="缓存命中率"
          aria-valuenow={Math.min(100, Math.max(0, verdict.hitRatio * 100))}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuetext={pct}
        >
          缓存命中 <strong>{pct}</strong>
        </span>
        <span className="cx-metric">
          {verdict.savedUsd < 0 ? '净节省' : '已省'}
          <strong className={verdict.savedUsd < 0 ? 'cx-num-bad' : 'cx-num-good'}>{cents(verdict.savedUsd)}</strong>
        </span>
        <span className="cx-metric" title="按基线的命中率估算本次调用的额外缓存费用，单位为美分">
          {verdict.wastedUsd == null ? '多花' : '约多花'}
          <strong className={verdict.wastedUsd ? 'cx-num-bad' : ''}>{cents(verdict.wastedUsd)}</strong>
        </span>
        <div className="cx-switches">
          {roundsSlot}
          {rightSlot}
        </div>
      </div>
      {(summary || causes.length > 0) && (
        <div className="cx-reasons" title={verdict.text}>
          {summary && <span>{summary}</span>}
          {causes.map(c => c.detail || c.fixHint ? (
            <button
              key={c.code || c.label}
              type="button"
              className="cx-cause"
              aria-expanded={open === c}
              onClick={() => setOpenCode(open === c ? null : c.code)}
            >
              {c.label}<ChevronDown size={13} aria-hidden="true" />
            </button>
          ) : <span key={c.code || c.label}>{c.label}</span>)}
        </div>
      )}
      {open && (
        <div className="cx-cause-drawer" role="note">
          {open.detail} {open.fixHint}
        </div>
      )}
    </div>
  )
}
