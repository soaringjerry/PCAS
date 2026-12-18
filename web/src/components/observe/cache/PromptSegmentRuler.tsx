import { useState, type ReactNode } from 'react'
import { cacheBands, formatByteCount, type CacheSegment } from './types'

interface Props {
  current: CacheSegment[]
  baseline: CacheSegment[]
  commonPrefixBytes: number
  fractureByte: number | null
  onFracture?: () => void
  label?: string
  children?: ReactNode
}

const pct = (v: number, total: number) => total > 0 ? Math.min(100, Math.max(0, v / total * 100)) : 0
const trackEnd = (segs: CacheSegment[]) => segs.at(-1)?.endByte ?? 0

function Track({ name, segments, total, hitBytes }: {
  name: string; segments: CacheSegment[]; total: number; hitBytes: number
}) {
  const [active, setActive] = useState<CacheSegment | null>(null)
  const end = trackEnd(segments)
  const hit = Math.min(hitBytes, end)
  return (
    <div className="cx-track-row">
      <span className="cx-track-name">{name}</span>
      <div className="cx-track" role="img" aria-label={`${name}：共 ${formatByteCount(end)}，共同前缀 ${formatByteCount(hit)}`}>
        {segments.map((s) => {
          const width = pct(s.endByte - s.startByte, total)
          const [key, title] = s.label.split(' ')
          return (
            <span key={s.id} className={`cx-seg cx-seg-${s.bp}`} tabIndex={0}
              style={{ left: `${pct(s.startByte, total)}%`, width: `${width}%` }}
              onPointerEnter={() => setActive(s)} onPointerLeave={() => setActive(null)}
              onFocus={() => setActive(s)} onBlur={() => setActive(null)}
              aria-label={`${s.label} · ${formatByteCount(s.endByte - s.startByte)}`}>
              {width >= 12 && <span className="cx-seg-label">{key}<span> {title}</span></span>}
            </span>
          )
        })}
        {hit > 0 && <span className="cx-overlay cx-overlay-hit" style={{ width: `${pct(hit, total)}%` }} />}
        {end > hit && <span className="cx-overlay cx-overlay-miss"
          style={{ left: `${pct(hit, total)}%`, width: `${pct(end - hit, total)}%` }} />}
        {active && <span role="tooltip" className="cx-tooltip">
          {active.label} · {formatByteCount(active.startByte)} – {formatByteCount(active.endByte)} · {formatByteCount(active.endByte - active.startByte)}
        </span>}
      </div>
    </div>
  )
}

export function PromptSegmentRuler({
  current: rawCurrent, baseline: rawBaseline, commonPrefixBytes, fractureByte: at,
  onFracture, label = '提示词分段标尺', children,
}: Props) {
  const current = cacheBands(rawCurrent)
  const baseline = cacheBands(rawBaseline)
  const total = Math.max(trackEnd(current), trackEnd(baseline))
  const position = pct(at ?? 0, total)
  const legend = current.length > 0 ? current : baseline
  return (
    <section className="cx-ruler" aria-label={label}>
      {children}
      <div className="cx-axis" aria-hidden="true">
        <span>0 B</span>
        {[25, 50, 75].map((tick) => <span key={tick} style={{ left: `${tick}%` }}>{tick}%</span>)}
        <span>{formatByteCount(total)}</span>
      </div>
      <div className="cx-ruler-tracks">
        {baseline.length > 0 && <Track name="上一次" segments={baseline} total={total} hitBytes={commonPrefixBytes} />}
        <Track name="本次" segments={current} total={total} hitBytes={commonPrefixBytes} />
        {at !== null && (
          <div className="cx-fracture-lane">
            <span className="cx-fracture-line" style={{ left: `${position}%` }} />
            <button type="button" className="cx-fracture"
              style={{ left: `clamp(0px, calc(${position}% - 50px), 100% - 100px)` }}
              aria-label={`缓存断点：第 ${at} 字节，跳到差异`} onClick={onFracture}>
              ✂ {formatByteCount(at)}
            </button>
          </div>
        )}
      </div>
      <ul className="cx-scale-key">
        <li className="cx-legend-hit"><i />命中缓存 {formatByteCount(commonPrefixBytes)}</li>
        <li className="cx-legend-miss"><i />重算/写入 {formatByteCount(Math.max(0, trackEnd(current) - commonPrefixBytes))}</li>
      </ul>
      <ul className="cx-ruler-legend">
        {legend.map((s) => {
          const bytes = s.endByte - s.startByte
          return (
            <li key={s.id} className={`cx-legend-seg cx-seg-${s.bp}`}>
              <span><i />{s.label}</span>
              <strong>{formatByteCount(bytes)}</strong> {pct(bytes, trackEnd(legend)).toFixed(1)}%
            </li>
          )
        })}
      </ul>
    </section>
  )
}
