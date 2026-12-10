import { useId, useState } from 'react'
import {
  activityKindLabel,
  activityKindOrder,
  formatCost,
  formatDurationMs,
  formatTokens,
  functionLabel,
  type ActivityEventKind,
  type TidyDecisionsPage,
  type TidyDecisionKind,
  type UsageDay,
  type UsageTiming,
} from '../../domain/observe'
import { Empty, Seg, Sheet } from '../ui'

export interface DailyCostPoint {
  date: string
  cost: number
  calls: number
  inputTokens: number
  outputTokens: number
  estimatedCalls: number
}

export interface PurposeAggregate {
  purpose: string
  calls: number
  cost: number
  inputTokens: number
  outputTokens: number
  estimatedCostCalls: number
  medianMs: number | null
  maxMs: number | null
  isRangeMedian?: boolean
}

const CHART_PALETTE = [
  'var(--chart-1)',
  'var(--chart-2)',
  'var(--chart-3)',
  'var(--chart-4)',
  'var(--chart-5)',
  'var(--chart-6)',
] as const

type DailyMetric = 'cost' | 'calls' | 'tokens'

/** Vertical SVG bar chart with interactive metric switcher (cost / calls / token throughput). Clicking a bar opens that day's activity. */
export function DailyCostChart({
  points,
  onSelectDate,
}: {
  points: DailyCostPoint[]
  onSelectDate: (date: string) => void
}) {
  const [metric, setMetric] = useState<DailyMetric>('cost')
  const [hoveredDate, setHoveredDate] = useState<string | null>(null)
  const gradId = useId()

  if (points.length === 0) {
    return (
      <Sheet title={<h3>每日花费趋势</h3>}>
        <Empty>这个时间段里还没有模型用量记录。</Empty>
      </Sheet>
    )
  }

  const metricColor = metric === 'cost' ? 'var(--chart-1)' : metric === 'calls' ? 'var(--chart-2)' : 'var(--chart-5)'
  const metricValue = (p: DailyCostPoint) =>
    metric === 'cost' ? p.cost : metric === 'calls' ? p.calls : p.inputTokens + p.outputTokens
  const formatAxis = (v: number) => {
    if (metric === 'cost') return formatCost(v)
    if (metric === 'calls') return `${Math.round(v)} 次`
    return formatTokens(Math.round(v))
  }
  const heading = metric === 'cost' ? '每日花费趋势' : metric === 'calls' ? '每日调用次数趋势' : '每日 Token 吞吐趋势'

  const activePoint = hoveredDate ? points.find((p) => p.date === hoveredDate) ?? null : null
  const peakPoint = points.reduce((best, p) => (metricValue(p) > metricValue(best) ? p : best), points[0])
  const maxVal = Math.max(...points.map(metricValue), 0)
  const ceiling = maxVal > 0 ? maxVal : 1
  const width = Math.max(520, points.length * 36 + 64)
  const height = 196
  const padLeft = 58
  const padRight = 26
  const padTop = 18
  const padBottom = 30
  const plotW = width - padLeft - padRight
  const plotH = height - padTop - padBottom
  const slot = plotW / points.length
  const barW = Math.max(10, Math.min(28, slot - 8))
  const labelStep = points.length > 16 ? 4 : points.length > 9 ? 2 : 1

  return (
    <Sheet
      title={<h3>{heading}</h3>}
      aside={
        <Seg<DailyMetric>
          label="图表指标"
          value={metric}
          onChange={setMetric}
          items={[
            { value: 'cost', label: '花费 $' },
            { value: 'calls', label: '调用次数' },
            { value: 'tokens', label: 'Token' },
          ]}
        />
      }
      pad
    >
      <div className="obs-chart-readout">
        {activePoint ? (
          <>
            <strong className="obs-mono">{activePoint.date}</strong>
            <span>花费 {formatCost(activePoint.cost)}</span>
            <span>{activePoint.calls} 次调用</span>
            <span className="obs-meta-text">
              输入 {formatTokens(activePoint.inputTokens)} / 输出 {formatTokens(activePoint.outputTokens)}
            </span>
          </>
        ) : (
          <>
            <span className="obs-meta-text">点击任意柱子直达当天动态</span>
            {metricValue(peakPoint) > 0 && (
              <span className="obs-meta-text">
                · 峰值 <strong className="ink obs-mono">{peakPoint.date.slice(5)}</strong>（{formatAxis(metricValue(peakPoint))}）
              </span>
            )}
          </>
        )}
      </div>

      <div className="obs-chart-wrap" onMouseLeave={() => setHoveredDate(null)}>
        <svg
          className="obs-chart-svg"
          viewBox={`0 0 ${width} ${height}`}
          role="img"
          aria-label={`近 ${points.length} 天${heading}柱状图`}
        >
          <defs>
            <linearGradient id={`${gradId}-bar`} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor={metricColor} stopOpacity="0.96" />
              <stop offset="100%" stopColor={metricColor} stopOpacity="0.58" />
            </linearGradient>
          </defs>
          {[0, 0.5, 1].map((ratio) => {
            const y = padTop + plotH * (1 - ratio)
            const val = maxVal > 0 ? ceiling * ratio : 0
            return (
              <g key={ratio}>
                <line x1={padLeft} y1={y} x2={width - padRight} y2={y} className="obs-chart-grid" />
                <text x={padLeft - 8} y={y + 4} textAnchor="end" className="obs-chart-axis">
                  {formatAxis(val)}
                </text>
              </g>
            )
          })}
          {points.map((pt, i) => {
            const val = metricValue(pt)
            const x = padLeft + i * slot + (slot - barW) / 2
            const barH = val > 0 ? Math.max(4, (val / ceiling) * plotH) : 3
            const y = padTop + plotH - barH
            const shortDate = pt.date.slice(5)
            const showTick =
              i === points.length - 1 ||
              (i % labelStep === 0 && points.length - 1 - i >= labelStep)
            const active = hoveredDate === pt.date
            return (
              <g
                key={pt.date}
                className={`obs-bar-hit${active ? ' active' : ''}`}
                role="button"
                tabIndex={0}
                aria-label={`${pt.date}：${formatCost(pt.cost)}，${pt.calls} 次调用`}
                onMouseEnter={() => setHoveredDate(pt.date)}
                onFocus={() => setHoveredDate(pt.date)}
                onBlur={() => setHoveredDate((cur) => (cur === pt.date ? null : cur))}
                onClick={() => onSelectDate(pt.date)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' || e.key === ' ') {
                    e.preventDefault()
                    onSelectDate(pt.date)
                  }
                }}
              >
                <title>
                  {`${pt.date} · ${formatCost(pt.cost)} · ${pt.calls} 次调用（输入 ${formatTokens(pt.inputTokens)} / 输出 ${formatTokens(pt.outputTokens)}）`}
                </title>
                <rect
                  x={padLeft + i * slot + 2}
                  y={padTop}
                  width={Math.max(4, slot - 4)}
                  height={plotH}
                  rx={6}
                  className="obs-bar-hover-bg"
                />
                <rect x={padLeft + i * slot} y={padTop} width={slot} height={plotH + padBottom} fill="transparent" />
                <rect
                  x={x}
                  y={y}
                  width={barW}
                  height={barH}
                  rx={5}
                  fill={val > 0 ? `url(#${gradId}-bar)` : undefined}
                  className={`obs-bar-rect${val > 0 ? '' : ' zero'}`}
                />
                {showTick && (
                  <text x={x + barW / 2} y={height - 8} textAnchor="middle" className="obs-chart-axis">
                    {shortDate}
                  </text>
                )}
              </g>
            )
          })}
        </svg>
      </div>
    </Sheet>
  )
}

const KIND_COLOR: Record<ActivityEventKind, string> = {
  call: 'var(--chart-1)',
  usage: 'var(--chart-1)',
  action: 'var(--chart-3)',
  undo: 'var(--chart-4)',
  run: 'var(--chart-6)',
  stage: 'var(--chart-2)',
  decision: 'var(--chart-5)',
}

/** Compact proportional stacked bar summarizing the day's event kind mix. */
export function ActivityMixBar({
  kinds,
  total,
}: {
  kinds: Partial<Record<ActivityEventKind, number>>
  total: number
}) {
  if (total <= 0) return null
  const segments = activityKindOrder
    .map((kind) => ({ kind, count: kinds[kind] ?? 0, label: activityKindLabel[kind], color: KIND_COLOR[kind] }))
    .filter((s) => s.count > 0)
  if (segments.length <= 1) return null

  return (
    <div className="obs-mix-wrap" aria-label="活动类型占比">
      <div className="obs-mix-bar">
        {segments.map((s) => (
          <span
            key={s.kind}
            className="obs-mix-seg"
            style={{ width: `${Math.max(2, (s.count / total) * 100)}%`, background: s.color }}
            title={`${s.label}：${s.count} 条（${Math.round((s.count / total) * 100)}%）`}
          />
        ))}
      </div>
    </div>
  )
}

/** Horizontal breakdown of cost and invocation counts by function/purpose. Shows Top N with optional expand for remaining functions. */
export function PurposeBreakdownChart({
  items,
  title = '按功能分摊',
  defaultLimit = 5,
}: {
  items: PurposeAggregate[]
  title?: string
  defaultLimit?: number
}) {
  const [showAll, setShowAll] = useState(false)
  if (items.length === 0) return null

  const totalCost = items.reduce((sum, x) => sum + x.cost, 0)
  const totalCalls = items.reduce((sum, x) => sum + x.calls, 0)
  const maxCost = Math.max(...items.map((x) => x.cost), 0)
  const maxCalls = Math.max(...items.map((x) => x.calls), 1)
  const hasOverflow = defaultLimit > 0 && items.length > defaultLimit
  const visibleItems = showAll || !hasOverflow ? items : items.slice(0, defaultLimit)
  const restCount = items.length - visibleItems.length
  const restCost = items.slice(defaultLimit).reduce((sum, x) => sum + x.cost, 0)

  return (
    <Sheet title={<h3>{title}</h3>} aside={<span className="obs-meta-text">共 {items.length} 类功能</span>} pad>
      <div className="obs-prop-list">
        {visibleItems.map((item, idx) => {
          const color = CHART_PALETTE[idx % CHART_PALETTE.length]
          const pct =
            maxCost > 0
              ? Math.max(item.cost > 0 ? 4 : 0, (item.cost / maxCost) * 100)
              : (item.calls / maxCalls) * 100
          const sharePct =
            totalCost > 0 ? Math.round((item.cost / totalCost) * 100) : totalCalls > 0 ? Math.round((item.calls / totalCalls) * 100) : 0
          return (
            <div key={item.purpose} className="obs-prop-row">
              <div className="obs-prop-head">
                <span className="ink obs-prop-label">
                  <i className="obs-legend-dot" style={{ background: color }} />
                  <span>{functionLabel(item.purpose)}</span>
                  <span className="obs-meta-text">{item.calls} 次</span>
                  {item.estimatedCostCalls > 0 && (
                    <span className="obs-meta-text">含 {item.estimatedCostCalls} 次估算</span>
                  )}
                </span>
                <span className="obs-prop-val">
                  <span className="obs-mono obs-meta-text">{sharePct}%</span>
                  <span className="obs-row-cost obs-mono">{formatCost(item.cost)}</span>
                </span>
              </div>
              <div className="obs-prop-track" aria-hidden="true">
                <div className="obs-prop-fill" style={{ width: `${Math.min(100, Math.round(pct))}%`, background: color }} />
              </div>
              <div className="obs-meta-text">
                输入 {formatTokens(item.inputTokens)} · 输出 {formatTokens(item.outputTokens)}
                {item.medianMs !== null &&
                  ` · ${item.isRangeMedian === false ? '日均中位' : '中位'} ${formatDurationMs(item.medianMs)}`}
                {item.maxMs !== null && ` · 最慢 ${formatDurationMs(item.maxMs)}`}
              </div>
            </div>
          )
        })}
      </div>

      {hasOverflow && (
        <div className="obs-expand-footer">
          <button
            type="button"
            className="obs-text-link"
            aria-expanded={showAll}
            onClick={() => setShowAll((v) => !v)}
          >
            {showAll
              ? '收起次要功能'
              : `展开其余 ${restCount} 类功能（合计 ${formatCost(restCost)}）`}
          </button>
        </div>
      )}
    </Sheet>
  )
}

/** Displays multi-day execution timings with a stacked phase latency waterfall bar (prepare / answer / selfcheck / writeback / other). */
export function ExecutionTimingSheet({ days, rangeTimings }: { days: UsageDay[]; rangeTimings?: UsageTiming[] }) {
  const list =
    rangeTimings && rangeTimings.length > 0
      ? rangeTimings.map((t) => ({
          kind: t.kind,
          tier: t.tier,
          executions: t.executions,
          medianMs: t.totalMs.median,
          isRangeMedian: true,
          totalMax: t.totalMs.max,
          modelMax: t.modelMs.max,
          phases: {
            prepare: t.prepareMs?.median ?? 0,
            answer: t.answerMs?.median ?? 0,
            selfcheck: t.selfcheckMs?.median ?? 0,
            writeback: t.writebackMs?.median ?? 0,
            other: t.otherMs?.median ?? 0,
          },
        }))
      : (() => {
          const rows = new Map<
            string,
            {
              kind: string
              tier: string
              executions: number
              totalMax: number | null
              modelMax: number | null
              totalMedians: number[]
              prepare: number[]
              answer: number[]
              selfcheck: number[]
              writeback: number[]
              other: number[]
            }
          >()
          for (const day of Array.isArray(days) ? days : []) {
            for (const t of Array.isArray(day.timings) ? day.timings : []) {
              const key = `${t.kind}:${t.tier}`
              const cur = rows.get(key) ?? {
                kind: t.kind,
                tier: t.tier,
                executions: 0,
                totalMax: null,
                modelMax: null,
                totalMedians: [],
                prepare: [],
                answer: [],
                selfcheck: [],
                writeback: [],
                other: [],
              }
              cur.executions += t.executions
              if (t.totalMs.max !== null) cur.totalMax = cur.totalMax === null ? t.totalMs.max : Math.max(cur.totalMax, t.totalMs.max)
              if (t.modelMs.max !== null) cur.modelMax = cur.modelMax === null ? t.modelMs.max : Math.max(cur.modelMax, t.modelMs.max)
              if (t.totalMs.median !== null) cur.totalMedians.push(t.totalMs.median)
              if (t.prepareMs?.median !== null && t.prepareMs?.median !== undefined) cur.prepare.push(t.prepareMs.median)
              if (t.answerMs?.median !== null && t.answerMs?.median !== undefined) cur.answer.push(t.answerMs.median)
              if (t.selfcheckMs?.median !== null && t.selfcheckMs?.median !== undefined) cur.selfcheck.push(t.selfcheckMs.median)
              if (t.writebackMs?.median !== null && t.writebackMs?.median !== undefined) cur.writeback.push(t.writebackMs.median)
              if (t.otherMs?.median !== null && t.otherMs?.median !== undefined) cur.other.push(t.otherMs.median)
              rows.set(key, cur)
            }
          }
          const avg = (arr: number[]) => (arr.length ? arr.reduce((a, b) => a + b, 0) / arr.length : 0)
          return [...rows.values()].map((r) => ({
            kind: r.kind,
            tier: r.tier,
            executions: r.executions,
            medianMs: r.totalMedians.length ? avg(r.totalMedians) : null,
            isRangeMedian: false,
            totalMax: r.totalMax,
            modelMax: r.modelMax,
            phases: {
              prepare: avg(r.prepare),
              answer: avg(r.answer),
              selfcheck: avg(r.selfcheck),
              writeback: avg(r.writeback),
              other: avg(r.other),
            },
          }))
        })()

  if (list.length === 0) return null

  const phaseDefs = [
    { key: 'prepare', label: '准备', color: 'var(--chart-1)' },
    { key: 'answer', label: '回答', color: 'var(--chart-2)' },
    { key: 'selfcheck', label: '自查', color: 'var(--chart-3)' },
    { key: 'writeback', label: '写回', color: 'var(--chart-4)' },
    { key: 'other', label: '其他', color: 'var(--chart-5)' },
  ] as const

  return (
    <Sheet
      title={<h3>执行耗时分布</h3>}
      aside={
        <div className="obs-legend inline" aria-label="耗时阶段图例">
          {phaseDefs.map((p) => (
            <span key={p.key} className="obs-legend-item">
              <i className="obs-legend-dot" style={{ background: p.color }} />
              {p.label}
            </span>
          ))}
        </div>
      }
    >
      <div className="list">
        {list.map((r) => {
          const phaseSum = r.phases.prepare + r.phases.answer + r.phases.selfcheck + r.phases.writeback + r.phases.other
          const activePhases = phaseDefs
            .map((p) => ({ ...p, ms: r.phases[p.key] }))
            .filter((p) => p.ms > 0)
          return (
            <div key={`${r.kind}:${r.tier}`} className="item">
              <div className="grow stack-sm" style={{ gap: 6 }}>
                <div className="spread">
                  <div className="item-title">
                    {functionLabel(r.kind)}
                    {r.tier && <span className="obs-meta-text"> · 档位 {r.tier}</span>}
                  </div>
                  <span className="obs-row-cost obs-mono">{formatDurationMs(r.medianMs)}</span>
                </div>
                {phaseSum > 0 && (
                  <div className="obs-waterfall" role="img" aria-label={`${functionLabel(r.kind)}各阶段中位耗时占比`}>
                    {activePhases.map((p) => (
                      <span
                        key={p.key}
                        className="obs-waterfall-seg"
                        style={{ width: `${Math.max(3, (p.ms / phaseSum) * 100)}%`, background: p.color }}
                        title={`${p.label}：${formatDurationMs(p.ms)}`}
                      />
                    ))}
                  </div>
                )}
                <div className="obs-meta-text">
                  {r.executions} 次执行 · {r.isRangeMedian ? '中位总耗时' : '日均中位'} {formatDurationMs(r.medianMs)} · 最慢总耗时{' '}
                  {formatDurationMs(r.totalMax)} · 最慢模型 {formatDurationMs(r.modelMax)}
                </div>
              </div>
            </div>
          )
        })}
      </div>
    </Sheet>
  )
}

/** Interactive SVG donut chart for date-tidy decision distribution; clicking any slice or row toggles the filter. */
export function TidyDonutChart({
  counts,
  activeFilter,
  onSelectFilter,
}: {
  counts: TidyDecisionsPage['counts'] | null
  activeFilter: 'all' | TidyDecisionKind | 'auto'
  onSelectFilter: (next: 'all' | TidyDecisionKind) => void
}) {
  if (!counts || counts.total <= 0) return null

  const slices: { key: TidyDecisionKind; label: string; count: number; color: string }[] = [
    { key: 'drop', label: '移出日程', count: counts.drop, color: 'var(--chart-4)' },
    { key: 'keep', label: '留着观察', count: counts.keep, color: 'var(--chart-3)' },
    { key: 'task', label: '转为待办', count: counts.task, color: 'var(--chart-1)' },
    { key: 'idea', label: '转为想法', count: counts.idea, color: 'var(--chart-2)' },
  ]

  const radius = 50
  const strokeW = 16
  const circ = 2 * Math.PI * radius
  const nonZero = slices.filter((s) => s.count > 0)
  const segments = nonZero.reduce<Array<(typeof slices)[number] & { len: number; offset: number; pct: number }>>(
    (acc, s) => {
      const prevEnd = acc.length > 0 ? acc[acc.length - 1].offset + acc[acc.length - 1].len : 0
      const frac = s.count / counts.total
      const len = frac * circ
      acc.push({ ...s, len, offset: prevEnd, pct: Math.round(frac * 100) })
      return acc
    },
    [],
  )

  return (
    <Sheet title={<h3>日程判定构成</h3>} aside={<span className="obs-meta-text">点击分类筛选</span>} pad>
      <div className="obs-donut-layout">
        <div className="obs-donut-box">
          <svg viewBox="0 0 132 132" className="obs-donut-svg" role="img" aria-label={`日程收拾判定占比环形图，共 ${counts.total} 条`}>
            <circle cx="66" cy="66" r={radius} fill="none" stroke="var(--fill)" strokeWidth={strokeW} />
            {segments.map((seg) => {
              const selected = activeFilter === seg.key
              const dimmed = activeFilter !== 'all' && activeFilter !== 'auto' && !selected
              return (
                <circle
                  key={seg.key}
                  cx="66"
                  cy="66"
                  r={radius}
                  fill="none"
                  stroke={seg.color}
                  strokeWidth={selected ? strokeW + 3 : strokeW}
                  strokeDasharray={`${Math.max(2, seg.len - (nonZero.length > 1 ? 2.5 : 0))} ${circ}`}
                  strokeDashoffset={-seg.offset}
                  transform="rotate(-90 66 66)"
                  className={`obs-donut-seg${dimmed ? ' dimmed' : ''}`}
                  onClick={() => onSelectFilter(selected ? 'all' : seg.key)}
                >
                  <title>{`${seg.label}：${seg.count} 条（${seg.pct}%）`}</title>
                </circle>
              )
            })}
            <text x="66" y="62" textAnchor="middle" className="obs-donut-num">
              {counts.total}
            </text>
            <text x="66" y="79" textAnchor="middle" className="obs-donut-sub">
              条复查
            </text>
          </svg>
        </div>

        <div className="obs-donut-legend">
          {slices.map((s) => {
            const pct = counts.total > 0 ? Math.round((s.count / counts.total) * 100) : 0
            const selected = activeFilter === s.key
            return (
              <button
                key={s.key}
                type="button"
                className={`obs-donut-row${selected ? ' active' : ''}`}
                aria-pressed={selected}
                onClick={() => onSelectFilter(selected ? 'all' : s.key)}
              >
                <span className="obs-donut-row-head">
                  <span className="obs-prop-label">
                    <i className="obs-legend-dot" style={{ background: s.color }} />
                    {s.label}
                  </span>
                  <span className="obs-prop-val">
                    <span className="obs-mono obs-meta-text">{pct}%</span>
                    <strong className="obs-mono">{s.count} 条</strong>
                  </span>
                </span>
                <span className="obs-prop-track" aria-hidden="true">
                  <span className="obs-prop-fill" style={{ width: `${pct}%`, background: s.color }} />
                </span>
              </button>
            )
          })}
        </div>
      </div>
    </Sheet>
  )
}
