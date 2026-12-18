import { cacheBands, formatByteCount, type CacheSegment } from './types'

interface Props {
  current: CacheSegment[]
  baseline: CacheSegment[]
  commonPrefixBytes: number
  /** Byte where the two prompts first differ; null when there is no fracture. */
  fractureByte: number | null
  onFracture?: () => void
  label?: string
}

const pct = (v: number, total: number) => (total > 0 ? Math.min(100, Math.max(0, (v / total) * 100)) : 0)
const trackEnd = (segs: CacheSegment[]) => segs.reduce((m, s) => Math.max(m, s.endByte), 0)

function Track({ name, segments, total, hitBytes }: { name: string; segments: CacheSegment[]; total: number; hitBytes: number }) {
  const end = trackEnd(segments)
  const hit = Math.min(hitBytes, end)
  return (
    <div className="cx-track-row">
      <span className="cx-track-name">{name}</span>
      <div className="cx-track" role="img" aria-label={`${name}：共 ${formatByteCount(end)}，命中缓存 ${formatByteCount(hit)}`}>
        {segments.map((s) => (
          <span
            key={s.id}
            className={`cx-seg cx-seg-${s.bp}`}
            style={{ left: `${pct(s.startByte, total)}%`, width: `${pct(s.endByte - s.startByte, total)}%` }}
            title={`${s.label} · ${formatByteCount(s.endByte - s.startByte)}`}
          >
            {pct(s.endByte - s.startByte, total) >= 12 && (
              <span className="cx-seg-label">{s.label.split(' ')[0]}<span> {s.label.split(' ')[1]}</span></span>
            )}
          </span>
        ))}
        {hit > 0 && <span className="cx-overlay cx-overlay-hit" style={{ width: `${pct(hit, total)}%` }} />}
        {end > hit && (
          <span className="cx-overlay cx-overlay-miss" style={{ left: `${pct(hit, total)}%`, width: `${pct(end - hit, total)}%` }} />
        )}
      </div>
    </div>
  )
}

/** Dual-track prompt ruler: 上一次 vs 本次, BP1 | BP2 | BP3 | Tail, green 命中缓存 up to the
 *  common prefix, warm 重算/写入 after it, and a red ✂ fracture marker that jumps to the diff. */
export function PromptSegmentRuler({ current: rawCurrent, baseline: rawBaseline, commonPrefixBytes, fractureByte, onFracture, label = '提示词分段标尺' }: Props) {
  const current = cacheBands(rawCurrent)
  const baseline = cacheBands(rawBaseline)
  const total = Math.max(trackEnd(current), trackEnd(baseline), 1)
  const at = fractureByte
  const position = pct(at ?? 0, total)
  const legend = current.length > 0 ? current : baseline
  return (
    <section className="cx-ruler" aria-label={label}>
      <div className="cx-ruler-tracks">
        {baseline.length > 0 && <Track name="上一次" segments={baseline} total={total} hitBytes={commonPrefixBytes} />}
        <Track name="本次" segments={current} total={total} hitBytes={commonPrefixBytes} />
        {at !== null && (
          <div className="cx-fracture-lane">
            <span className="cx-fracture-line" style={{ left: `${position}%` }} />
            <button
              type="button"
              className="cx-fracture"
              style={{ left: `clamp(0px, calc(${position}% - 4.75em), 100% - 9.5em)` }}
              aria-label={`缓存断点：第 ${at} 字节，跳到差异`}
              onClick={onFracture}
            >
              ✂ {Math.round(at).toLocaleString('en-US')} B
            </button>
          </div>
        )}
      </div>
      <ul className="cx-ruler-legend">
        <li className="cx-legend-hit">
          <i aria-hidden="true" />
          命中缓存 {formatByteCount(commonPrefixBytes)}
        </li>
        <li className="cx-legend-miss">
          <i aria-hidden="true" />
          重算/写入 {formatByteCount(Math.max(0, trackEnd(current) - commonPrefixBytes))}
        </li>
      </ul>
      <ul className="cx-ruler-legend">
        {legend.map((s) => (
          <li key={s.id} className={`cx-legend-seg cx-seg-${s.bp}`}>
            <i aria-hidden="true" />
            {s.label} · {formatByteCount(s.endByte - s.startByte)}
          </li>
        ))}
      </ul>
    </section>
  )
}
