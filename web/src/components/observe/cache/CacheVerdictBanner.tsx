import { useState } from 'react'
import { CircleAlert, CircleCheck, Lightbulb, TriangleAlert } from 'lucide-react'
import { formatUsd, type CacheCause, type CacheVerdict } from './types'

const TONE_ICON = {
  good: <CircleCheck size={18} aria-hidden="true" />,
  warn: <TriangleAlert size={18} aria-hidden="true" />,
  bad: <CircleAlert size={18} aria-hidden="true" />,
  neutral: <CircleCheck size={18} aria-hidden="true" />,
}

/** One-line Chinese diagnosis with tabular USD savings / waste and clickable cause badges. */
export function CacheVerdictBanner({ verdict, causes }: { verdict: CacheVerdict; causes: CacheCause[] }) {
  const [openCode, setOpenCode] = useState<string | null>(null)
  const open = causes.find((c) => c.code === openCode) ?? null
  const hitPct = Math.round(Math.min(1, Math.max(0, verdict.hitRatio)) * 100)
  return (
    <section className={`cx-verdict cx-tone-${verdict.tone}`} aria-label="缓存诊断结论">
      <div className="cx-verdict-line">
        {TONE_ICON[verdict.tone]}
        <p className="cx-verdict-text">{verdict.text || (hitPct > 0 ? `缓存命中 ${hitPct}%` : '这次没有命中缓存')}</p>
      </div>
      <dl className="cx-verdict-nums">
        <div><dt>命中率</dt><dd>{hitPct}%</dd></div>
        <div><dt>已省</dt><dd className="cx-num-good">{formatUsd(verdict.savedUsd)}</dd></div>
        <div><dt>浪费</dt><dd className="cx-num-bad">{formatUsd(verdict.wastedUsd)}</dd></div>
        <div><dt>差额</dt><dd>{formatUsd(verdict.deltaUsd)}</dd></div>
      </dl>
      {causes.length > 0 && (
        <div className="cx-causes" role="group" aria-label="可能原因">
          {causes.map((c) => (
            <button
              key={c.code || c.label}
              type="button"
              className={`cx-cause${openCode === c.code ? ' on' : ''}`}
              aria-expanded={openCode === c.code}
              onClick={() => setOpenCode((cur) => (cur === c.code ? null : c.code))}
            >
              {c.label}
              {c.confidence > 0 && <span className="cx-cause-conf">{Math.round(c.confidence * 100)}%</span>}
            </button>
          ))}
        </div>
      )}
      {open && (
        <div className="cx-cause-detail" role="note" aria-label={`原因说明：${open.label}`}>
          <p>{open.detail || open.label}</p>
          {open.fixHint && (
            <p className="cx-fix">
              <Lightbulb size={14} aria-hidden="true" />
              <span>{open.fixHint}</span>
            </p>
          )}
        </div>
      )}
    </section>
  )
}
