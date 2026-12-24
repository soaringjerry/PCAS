import { useState, type ReactNode } from 'react'
import { Lightbulb } from 'lucide-react'
import { formatUsd, type CacheCause, type CacheVerdict } from './types'

/** Linear 4.0 compact single-row diagnostic header — replaces the giant 104px SVG donut
 *  and multi-column stat wall with a crisp inline status pill, verdict sentence, and key savings. */
export function CacheVerdictBanner({
  verdict,
  causes,
  rightSlot,
}: {
  verdict: CacheVerdict
  causes: CacheCause[]
  rightSlot?: ReactNode
}) {
  const [openCode, setOpenCode] = useState<string | null>(null)
  const open = causes.find((c) => c.code === openCode)
  const defaultFix = causes.find((c) => c.fixHint)?.fixHint
  const fix = open?.fixHint ?? defaultFix
  const hit = Math.min(1, Math.max(0, verdict.hitRatio)) * 100
  const pct = Math.round(hit)

  return (
    <div className={`cx-head cx-tone-${verdict.tone}`} aria-label="缓存诊断结论">
      <div className="cx-head-main">
        <div className="cx-head-left">
          <span
            className="cx-hit-pill"
            role="meter"
            aria-label="缓存命中率"
            aria-valuenow={pct}
            aria-valuemin={0}
            aria-valuemax={100}
          >
            <i className="cx-hit-dot" aria-hidden="true" />
            <span>缓存命中</span>
            <strong className="obs-mono">{pct}%</strong>
          </span>

          <span className="cx-verdict-title">
            {verdict.text || (pct > 0 ? `前缀缓存命中 ${pct}%` : '本次未命中前缀缓存')}
          </span>

          {causes.length > 0 && (
            <span className="cx-causes" role="group" aria-label="可能原因">
              {causes.map((c) => (
                <button
                  key={c.code || c.label}
                  type="button"
                  className={`cx-cause-chip${open === c ? ' active' : ''}`}
                  aria-expanded={open === c}
                  onClick={() => setOpenCode(open === c ? null : c.code)}
                >
                  <span>{c.label}</span>
                  {c.confidence > 0 && <em className="obs-mono">{Math.round(c.confidence * 100)}%</em>}
                </button>
              ))}
            </span>
          )}
        </div>

        <div className="cx-head-right">
          <span className="cx-inline-metrics obs-mono">
            <span className="cx-metric-item">
              <span>已省</span>
              <strong className="cx-num-good">{formatUsd(verdict.savedUsd)}</strong>
            </span>
            {verdict.wastedUsd !== null && verdict.wastedUsd > 0 && (
              <span className="cx-metric-item">
                <span>多花</span>
                <strong className="cx-num-bad">{formatUsd(verdict.wastedUsd)}</strong>
              </span>
            )}
          </span>
          {rightSlot}
        </div>
      </div>

      {open && (open.detail || fix) && (
        <div className="cx-cause-drawer" role="note">
          {open.detail && <span>{open.detail}</span>}
          {fix && (
            <span className="cx-fix-inline">
              <Lightbulb size={13} aria-hidden="true" />
              <span>{fix}</span>
            </span>
          )}
        </div>
      )}
    </div>
  )
}
