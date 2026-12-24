import { useState, type ReactNode } from 'react'
import { ChevronDown, ChevronUp } from 'lucide-react'
import { cacheBands, formatByteCount, type CacheDivergence, type CacheSegment } from './types'

interface Props {
  current: CacheSegment[]
  baseline: CacheSegment[]
  commonPrefixBytes: number
  fractureByte: number | null
  divergence?: CacheDivergence | null
  diffOpen?: boolean
  onToggleDiff?: () => void
  onFracture?: () => void
  label?: string
  children?: ReactNode
}

const pct = (v: number, total: number) => (total > 0 ? Math.min(100, Math.max(0, (v / total) * 100)) : 0)
const trackEnd = (segs: CacheSegment[]) => segs.at(-1)?.endByte ?? 0

function formatCompactBytes(bytes: number): string {
  if (bytes >= 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${Math.round(bytes)} B`
}

/** Clean single-track Linear 4.0 horizontal breakpoint bar (`BP1 / BP2 / BP3 / Tail`).
 *  Eliminates the dual candy-cane striped tracks and dangling scissors badge. */
export function PromptSegmentRuler({
  current: rawCurrent,
  baseline: rawBaseline,
  commonPrefixBytes,
  fractureByte: at,
  divergence,
  diffOpen = false,
  onToggleDiff,
  onFracture,
  label = '提示词分段标尺',
  children,
}: Props) {
  const [active, setActive] = useState<CacheSegment | null>(null)
  const current = cacheBands(rawCurrent)
  const baseline = cacheBands(rawBaseline)
  const shown = current.length > 0 ? current : baseline
  const end = trackEnd(shown)
  const total = Math.max(end, trackEnd(baseline), 1)
  const hit = Math.min(commonPrefixBytes, end)
  const position = pct(at ?? 0, total)

  return (
    <div className="cx-ruler-wrap" role="region" aria-label={label}>
      {/* Single clean segmented horizontal bar */}
      <div className="cx-bar-outer">
        <div
          className="cx-bar"
          role="img"
          aria-label={`本次 Prompt 共 ${formatByteCount(end)}，共同前缀 ${formatByteCount(hit)}`}
        >
          {shown.map((s) => {
            const width = pct(s.endByte - s.startByte, total)
            const [shortKey] = s.label.split(' ')
            return (
              <span
                key={s.id}
                className={`cx-band cx-seg-${s.bp}`}
                tabIndex={0}
                style={{ left: `${pct(s.startByte, total)}%`, width: `${width}%` }}
                onPointerEnter={() => setActive(s)}
                onPointerLeave={() => setActive(null)}
                onFocus={() => setActive(s)}
                onBlur={() => setActive(null)}
                aria-label={`${s.label} · ${formatByteCount(s.endByte - s.startByte)}`}
              >
                {width >= 16 ? (
                  <span className="cx-band-lbl">{s.label}</span>
                ) : width >= 7 ? (
                  <span className="cx-band-lbl">{shortKey}</span>
                ) : null}
              </span>
            )
          })}

          {hit > 0 && <span className="cx-hit-bar" style={{ width: `${pct(hit, total)}%` }} />}
        </div>

        {at !== null && (
          <button
            type="button"
            className="cx-pin-btn"
            style={{ left: `${position}%` }}
            title={`缓存分歧点：第 ${formatByteCount(at)}（点击查看差异）`}
            aria-label={`缓存断点：第 ${at} 字节，跳到差异`}
            onClick={onFracture}
          >
            <span className="cx-pin-line" />
            <span className="cx-pin-dot" />
          </button>
        )}

        {active && (
          <span role="tooltip" className="cx-tooltip obs-mono">
            {active.label} · {formatByteCount(active.startByte)} – {formatByteCount(active.endByte)}（
            {formatCompactBytes(active.endByte - active.startByte)}）
          </span>
        )}
      </div>

      {/* Compact single-line segment legend + inline divergence summary & toggle */}
      <div className="cx-strip">
        <ul className="cx-seg-pills">
          {shown.map((s) => {
            const bytes = s.endByte - s.startByte
            const [shortKey, title] = s.label.split(' ')
            return (
              <li key={s.id} className={`cx-seg-pill cx-seg-${s.bp}`} title={`${s.label}：${formatByteCount(bytes)}`}>
                <i aria-hidden="true" />
                <span>{shortKey}</span>
                {title && <span className="cx-seg-sub">{title}</span>}
                <strong className="obs-mono">{formatCompactBytes(bytes)}</strong>
              </li>
            )
          })}
          {hit > 0 && (
            <li className="cx-seg-pill cx-pill-hit">
              <span>命中前缀</span>
              <strong className="obs-mono">{formatCompactBytes(hit)}</strong>
            </li>
          )}
        </ul>

        <div className="cx-strip-right">
          {children}
          {divergence && (
            <div className="cx-div-summary">
              <span className="cx-div-loc">
                分歧字节 <strong className="obs-mono">{divergence.byteOffset.toLocaleString('en-US')}</strong>
                {(divergence.segmentLabel || divergence.target) && (
                  <span> · {divergence.segmentLabel || divergence.target}</span>
                )}
                <span className="obs-mono"> ({divergence.line}:{divergence.column})</span>
              </span>
              {onToggleDiff && (
                <button
                  type="button"
                  className={`cx-diff-toggle${diffOpen ? ' open' : ''}`}
                  aria-expanded={diffOpen}
                  onClick={onToggleDiff}
                >
                  <span>{diffOpen ? '收起差异 Diff' : '查看差异 Diff'}</span>
                  {diffOpen ? <ChevronUp size={13} /> : <ChevronDown size={13} />}
                </button>
              )}
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
