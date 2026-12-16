import { useMemo, useState } from 'react'
import { exposureAt } from '../../domain/memoryPolicy'

// Smooth logarithmic X-axis: x(d) = log(1 + d) / log(1 + 365)
// Spreads 7d (~35%), 30d (~58%), 90d (~76%), 180d (~88%), 365d (100%) evenly without crowding!
const CURVE_W = 540
const CURVE_H = 236
const CURVE_PAD_L = 44
const CURVE_PAD_R = 18
const CURVE_PAD_T = 18
const CURVE_PAD_B = 34
const CURVE_PLOT_W = CURVE_W - CURVE_PAD_L - CURVE_PAD_R
const CURVE_PLOT_H = CURVE_H - CURVE_PAD_T - CURVE_PAD_B
const CURVE_MAX_DAYS = 365
const LOG_MAX = Math.log(1 + CURVE_MAX_DAYS)

function curveX(day: number): number {
  const clamped = Math.max(0, Math.min(CURVE_MAX_DAYS, day))
  return CURVE_PAD_L + (Math.log(1 + clamped) / LOG_MAX) * CURVE_PLOT_W
}

function dayFromCurveX(x: number): number {
  const ratio = Math.max(0, Math.min(1, (x - CURVE_PAD_L) / CURVE_PLOT_W))
  return Math.round(Math.exp(ratio * LOG_MAX) - 1)
}

function curveY(exp: number): number {
  return CURVE_PAD_T + (1 - exp) * CURVE_PLOT_H
}

function buildLogDecayCurvePath(halfLife: number, stability = 1): string {
  const pts: string[] = []
  const steps = 80
  for (let i = 0; i <= steps; i++) {
    const ratio = i / steps
    const d = Math.exp(ratio * LOG_MAX) - 1
    const val = exposureAt(d, halfLife, stability, false)
    pts.push(`${i === 0 ? 'M' : 'L'}${curveX(d).toFixed(1)},${curveY(val).toFixed(1)}`)
  }
  return pts.join(' ')
}

export function DecayCurveChart({
  semanticDays,
  episodicDays,
  referenceDays,
  reinforcementCap,
}: {
  semanticDays: number
  episodicDays: number
  referenceDays: number
  reinforcementCap: number
}) {
  const [hoverDay, setHoverDay] = useState<number | null>(null)

  const semPath = useMemo(() => buildLogDecayCurvePath(semanticDays, 1), [semanticDays])
  const semReinforcedPath = useMemo(
    () => buildLogDecayCurvePath(semanticDays, Math.min(3, Math.max(1.5, reinforcementCap * 0.4))),
    [reinforcementCap, semanticDays],
  )
  const epiPath = useMemo(() => buildLogDecayCurvePath(episodicDays, 1), [episodicDays])
  const refPath = useMemo(() => buildLogDecayCurvePath(referenceDays, 1), [referenceDays])

  const inspectDay = hoverDay ?? 30
  const semPct = Math.round(exposureAt(inspectDay, semanticDays, 1, false) * 100)
  const epiPct = Math.round(exposureAt(inspectDay, episodicDays, 1, false) * 100)
  const refPct = Math.round(exposureAt(inspectDay, referenceDays, 1, false) * 100)

  const handleMove = (e: React.MouseEvent<SVGSVGElement>) => {
    const rect = e.currentTarget.getBoundingClientRect()
    const relX = ((e.clientX - rect.left) / rect.width) * CURVE_W
    setHoverDay(dayFromCurveX(relX))
  }

  const xTicks = [0, 7, 30, 90, 180, 365]

  return (
    <div className="obs-curve-box">
      <div className="obs-curve-head">
        <span className="obs-curve-title">三层记忆遗忘曲线（对数时间轴）</span>
        <span className="obs-meta-text obs-mono">
          第 {inspectDay} 天：长期 {semPct}% · 经历 {epiPct}% · 参考 {refPct}%
        </span>
      </div>

      <svg
        viewBox={`0 0 ${CURVE_W} ${CURVE_H}`}
        className="obs-curve-svg"
        role="img"
        aria-label={`三层记忆遗忘曲线图：长期事实半衰期 ${semanticDays} 天，日常经历 ${episodicDays} 天，外部参考 ${referenceDays} 天`}
        onMouseMove={handleMove}
        onMouseLeave={() => setHoverDay(null)}
      >
        <rect x={CURVE_PAD_L} y={curveY(1)} width={CURVE_PLOT_W} height={curveY(0.6) - curveY(1)} className="obs-band-hot" />
        <rect x={CURVE_PAD_L} y={curveY(0.6)} width={CURVE_PLOT_W} height={curveY(0.2) - curveY(0.6)} className="obs-band-fading" />
        <rect x={CURVE_PAD_L} y={curveY(0.2)} width={CURVE_PLOT_W} height={curveY(0) - curveY(0.2)} className="obs-band-dormant" />

        {[1, 0.6, 0.2, 0].map((v) => (
          <g key={v}>
            <line
              x1={CURVE_PAD_L}
              x2={CURVE_PAD_L + CURVE_PLOT_W}
              y1={curveY(v)}
              y2={curveY(v)}
              stroke="var(--sep)"
              strokeDasharray={v === 0.6 || v === 0.2 ? '3 3' : undefined}
            />
            <text x={CURVE_PAD_L - 8} y={curveY(v) + 4} textAnchor="end" className="obs-curve-tick">
              {Math.round(v * 100)}%
            </text>
          </g>
        ))}

        {xTicks.map((d) => (
          <g key={d}>
            <line
              x1={curveX(d)}
              x2={curveX(d)}
              y1={CURVE_PAD_T}
              y2={CURVE_PAD_T + CURVE_PLOT_H}
              stroke="var(--sep)"
              strokeOpacity={0.5}
            />
            <text x={curveX(d)} y={CURVE_H - 10} textAnchor="middle" className="obs-curve-tick">
              {d === 0 ? '今天' : `${d}天`}
            </text>
          </g>
        ))}

        <text x={CURVE_PAD_L + CURVE_PLOT_W - 6} y={curveY(0.84)} textAnchor="end" className="obs-band-lbl">
          热门活跃 (&gt;60%)
        </text>
        <text x={CURVE_PAD_L + CURVE_PLOT_W - 6} y={curveY(0.42)} textAnchor="end" className="obs-band-lbl">
          逐渐变淡 (20–60%)
        </text>
        <text x={CURVE_PAD_L + CURVE_PLOT_W - 6} y={curveY(0.08)} textAnchor="end" className="obs-band-lbl">
          沉睡抽屉 (&lt;20%)
        </text>

        <line
          x1={CURVE_PAD_L}
          x2={CURVE_PAD_L + CURVE_PLOT_W}
          y1={curveY(1)}
          y2={curveY(1)}
          stroke="#10b981"
          strokeWidth={1.7}
          strokeDasharray="6 4"
        />

        <path d={semReinforcedPath} fill="none" stroke="#f59e0b" strokeWidth={1.4} strokeDasharray="4 4" strokeOpacity={0.55} />
        <path d={semPath} fill="none" stroke="#f59e0b" strokeWidth={2.8} strokeLinecap="round" />
        <path d={epiPath} fill="none" stroke="#3b82f6" strokeWidth={2.6} strokeLinecap="round" />
        <path d={refPath} fill="none" stroke="#64748b" strokeWidth={2.4} strokeLinecap="round" />

        <line
          x1={curveX(inspectDay)}
          x2={curveX(inspectDay)}
          y1={CURVE_PAD_T}
          y2={CURVE_PAD_T + CURVE_PLOT_H}
          stroke="var(--label-3)"
          strokeDasharray="2 2"
        />
        <circle cx={curveX(inspectDay)} cy={curveY(semPct / 100)} r={4.5} fill="#f59e0b" stroke="var(--elevated)" strokeWidth={1.5} />
        <circle cx={curveX(inspectDay)} cy={curveY(epiPct / 100)} r={4.5} fill="#3b82f6" stroke="var(--elevated)" strokeWidth={1.5} />
        <circle cx={curveX(inspectDay)} cy={curveY(refPct / 100)} r={4} fill="#64748b" stroke="var(--elevated)" strokeWidth={1.5} />
      </svg>

      <div className="obs-curve-legend">
        <span className="obs-leg-item">
          <i style={{ background: '#10b981' }} /> 永久置顶
        </span>
        <span className="obs-leg-item">
          <i style={{ background: '#f59e0b' }} /> 长期事实（{semanticDays}天）
        </span>
        <span className="obs-leg-item">
          <i style={{ background: '#3b82f6' }} /> 日常经历（{episodicDays}天）
        </span>
        <span className="obs-leg-item">
          <i style={{ background: '#64748b' }} /> 外部参考（{referenceDays}天）
        </span>
      </div>
    </div>
  )
}
