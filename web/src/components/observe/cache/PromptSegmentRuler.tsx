import { useMemo, useState, type PointerEvent } from 'react'
import { formatByteCount, type CacheXRayReport } from './types'
import { shortBand, spectrum } from './spectrum'

interface Props {
  report: CacheXRayReport
  onFracture?: () => void
}

/** A single byte scale for the current prompt. The fine line below it is the common prefix, not token usage. */
export function PromptSegmentRuler({ report, onFracture }: Props) {
  const [position, setPosition] = useState<number | null>(null)
  const { bands, baseline, end, at, fracture, text, comparable } = useMemo(() => spectrum(report), [report])
  if (!end) return null
  const pct = (value: number) => `${Math.max(0, Math.min(1, value / end)) * 100}%`
  const cursor = Math.min(end, position ?? fracture ?? 0)
  const active = at(cursor)
  const previous = active && baseline.find(b => b.bp === active.bp)
  const onPin = fracture !== null && cursor === fracture
  const readout = active ? `${active.label} · ${formatByteCount(cursor)}` : formatByteCount(cursor)
  const pinLabel = text && fracture !== null
    ? `缓存断点：偏移 ${fracture} 字节，第 ${text.line} 行第 ${text.column} 列`
    : ''
  const move = (e: PointerEvent<HTMLInputElement>) => {
    const { left, width } = e.currentTarget.getBoundingClientRect()
    setPosition(Math.round(Math.min(1, Math.max(0, (e.clientX - left) / width)) * end))
  }

  return (
    <div className="cx-ruler" role="group" aria-label="提示词分段标尺">
      <div className="cx-bar" role="img" aria-label={`本次 ${formatByteCount(end)}${comparable ? '，共同前缀 ' + formatByteCount(report.commonPrefixBytes) : ''}`}>
        {bands.map((s, i) => {
          // Reserve the larger side of a split band for type so the blade never cuts a label.
          const cut = fracture !== null && fracture > s.startByte && fracture < s.endByte
            ? (fracture - s.startByte) / (s.endByte - s.startByte) : 0
          return (
            <span
              key={i}
              className={`cx-band cx-seg-${s.bp}`}
              style={{ left: pct(s.startByte), width: pct(s.endByte - s.startByte) }}
            >
              <span className="cx-band-space" style={{ left: cut <= 0.5 ? `${cut * 100}%` : 0, right: cut > 0.5 ? `${(1 - cut) * 100}%` : 0 }}>
                <span className="cx-band-lbl">{shortBand(s.bp)}<span> {s.label.split(' ')[1]}</span></span>
              </span>
            </span>
          )
        })}
        {fracture !== null && <span className="cx-suffix" style={{ left: pct(fracture) }} />}
        {comparable && report.commonPrefixBytes > 0 && (
          <span className="cx-common" style={{ width: pct(report.commonPrefixBytes) }} />
        )}
      </div>
      {report.breakpoints.map((point, i) => point.byte > 0 && point.byte <= end && (
        <span key={i} className="cx-breakpoint" style={{ left: pct(point.byte) }} aria-hidden="true" />
      ))}
      <input
        className="cx-probe"
        type="range"
        min={0}
        max={end}
        value={cursor}
        aria-label="按字节检查提示词"
        aria-valuetext={readout}
        onChange={e => setPosition(e.currentTarget.valueAsNumber)}
        onPointerMove={move}
        onPointerDown={move}
        onPointerLeave={e => { if (e.pointerType === 'mouse') setPosition(null) }}
        onFocus={e => { if (e.currentTarget.matches(':focus-visible')) setPosition(cursor) }}
        onBlur={() => setPosition(null)}
        onKeyDown={e => {
          e.stopPropagation()
          if (e.key === 'Escape') setPosition(null)
        }}
      />
      {fracture !== null && fracture <= end && (
        <button
          type="button"
          className="cx-pin-btn"
          style={{ left: pct(fracture) }}
          aria-label={onFracture ? `${pinLabel}，查看差异` : pinLabel}
          onPointerEnter={() => setPosition(fracture)}
          onPointerLeave={() => setPosition(null)}
          onFocus={() => setPosition(fracture)}
          onBlur={() => setPosition(null)}
          onClick={onFracture ?? (() => setPosition(fracture))}
        >
          <span className="cx-pin-line" />
        </button>
      )}
      {position !== null && (
        <>
          {!onPin && <span className="cx-crosshair" style={{ left: pct(cursor) }} />}
          <span className="cx-tooltip" role="tooltip" style={{ left: `clamp(0px, ${pct(cursor)} - var(--tip) / 2, 100% - var(--tip))` }}>
            <strong>{readout}</strong>
            {onPin && text ? (
              <span>第 {text.line} 行 {text.column} 列 · 段内第 {text.sectionLine} 行</span>
            ) : active && (
              <span>
                {active.startByte.toLocaleString('en-US')} – {formatByteCount(active.endByte)}
                {comparable && previous && ` · 基线止于 ${formatByteCount(previous.endByte)}`}
              </span>
            )}
          </span>
        </>
      )}
    </div>
  )
}
