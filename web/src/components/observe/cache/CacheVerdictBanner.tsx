import { useState } from 'react'
import { Lightbulb } from 'lucide-react'
import { formatUsd, type CacheCause, type CacheDivergence, type CacheVerdict } from './types'

export function CacheVerdictBanner({ verdict, causes, divergence }: {
  divergence: CacheDivergence | null; verdict: CacheVerdict; causes: CacheCause[]
}) {
  const [openCode, setOpenCode] = useState<string | null>(null)
  const open = causes.find((c) => c.code === openCode)
  const fix = open?.fixHint ?? causes.find((c) => c.fixHint)?.fixHint
  const hit = Math.min(1, Math.max(0, verdict.hitRatio)) * 100
  const pct = Math.round(hit)
  return (
    <section className={`cx-verdict cx-tone-${verdict.tone}`} aria-label="缓存诊断结论">
      <div className="cx-gauge" role="meter" aria-label="缓存命中率" aria-valuenow={pct} aria-valuemin={0} aria-valuemax={100}>
        <svg viewBox="0 0 104 104" aria-hidden="true">
          <circle cx="52" cy="52" r="46" />
          <circle className="cx-gauge-value" cx="52" cy="52" r="46" pathLength={100}
            strokeLinecap={hit === 0 ? 'butt' : 'round'} strokeDasharray={`${hit} 100`} transform="rotate(-90 52 52)" />
        </svg>
        <strong>{pct}%</strong>
        <span>缓存命中</span>
      </div>
      <div className="cx-diagnosis">
        <h3>{verdict.text || (pct ? `缓存命中 ${pct}%` : '这次没有命中缓存')}</h3>
        {causes.length > 0 && (
          <div className="cx-causes" role="group" aria-label="可能原因">
            {causes.map((c) => (
              <button key={c.code || c.label} type="button" className="cx-cause"
                aria-expanded={open === c} onClick={() => setOpenCode(open === c ? null : c.code)}>
                {c.label}
                {c.confidence > 0 && <span>{Math.round(c.confidence * 100)}%</span>}
              </button>
            ))}
          </div>
        )}
        {(open || fix) && (
          <div className="cx-cause-detail" role="note">
            {open && <p>{open.detail || open.label}</p>}
            {fix && <p className="cx-fix"><Lightbulb size={15} aria-hidden /><span>{fix}</span></p>}
          </div>
        )}
      </div>
      <dl className="cx-verdict-nums">
        <div><dt>已省</dt><dd className="cx-num-good">{formatUsd(verdict.savedUsd)}</dd></div>
        <div><dt>预计多花</dt><dd className={verdict.wastedUsd === null ? '' : 'cx-num-bad'}>
          {verdict.wastedUsd === null ? '暂无估算' : formatUsd(verdict.wastedUsd)}
        </dd></div>
        <div><dt>首个差异</dt><dd>{divergence ? `${divergence.line}:${divergence.column}` : '—'}</dd></div>
        <div><dt>费用变化</dt><dd>{verdict.deltaUsd > 0 && '+'}{formatUsd(verdict.deltaUsd)}</dd></div>
      </dl>
    </section>
  )
}
