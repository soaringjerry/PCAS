import { useMemo, useState } from 'react'
import { RotateCw } from 'lucide-react'
import { formatCost, formatTokens, shiftCivilDate } from '../../domain/observe'
import { useStore } from '../../store/context'
import { useUsageCallById, useUsageCallsByRun, useUsageSummary } from '../../store/observe'
import { Button, Seg, Sheet, Spinner } from '../ui'
import { ExecutionXRay } from './ExecutionXRay'
import { DailyCostChart, ExecutionTimingSheet, PurposeBreakdownChart, type DailyCostPoint, type PurposeAggregate } from './ObserveCharts'

type RangeDays = '7' | '14' | '30'

function buildDateRange(from: string, to: string): string[] {
  if (!from || !to || from > to) return []
  const out: string[] = []
  let cur = from
  while (cur <= to && out.length < 90) {
    out.push(cur)
    cur = shiftCivilDate(cur, 1)
  }
  return out
}

/** Cost, Prompt Cache Savings, and Latency Analytics ("花了多少"):
 *  - Purely dedicated to spend/cache/latency charts without duplicating the execution feed.
 *  - Clicking any day bar jumps straight into "今天干了啥" on that date.
 *  - Deep links (?call= / ?run= from ThingPage or DossierSheet) open the unified ExecutionXRay inline. */
export function ObserveUsageTab({
  highlightedCallId,
  highlightedRunId,
  onSelectDate,
  onClearHighlight,
}: {
  highlightedCallId: string
  highlightedRunId: string
  onSelectDate: (date: string) => void
  onClearHighlight: () => void
}) {
  const { state } = useStore()
  const tz = state.settings.timezone ?? 'UTC'
  const [range, setRange] = useState<RangeDays>('14')

  const summary = useUsageSummary(Number(range), tz, true)
  const lookedUp = useUsageCallById(highlightedCallId, Boolean(highlightedCallId))
  const runCalls = useUsageCallsByRun(highlightedRunId, Boolean(highlightedRunId))

  const locatedRunCalls = useMemo(() => (highlightedRunId ? runCalls.data ?? [] : []), [highlightedRunId, runCalls.data])
  const locatedRunCost = useMemo(() => locatedRunCalls.reduce((sum, c) => sum + c.cost, 0), [locatedRunCalls])

  const aggregated = useMemo(() => {
    const days = summary.data?.days ?? []
    const byDate = new Map(days.map((d) => [d.date, d]))
    const dates = buildDateRange(summary.from, summary.to)
    for (const d of days) {
      if (!dates.includes(d.date)) dates.push(d.date)
    }
    dates.sort()

    const points: DailyCostPoint[] = []
    const byPurpose = new Map<string, PurposeAggregate & { medians: number[] }>()
    let totalCost = 0
    let totalCalls = 0
    let totalInput = 0
    let totalCachedInput = 0
    let totalCacheSavings = 0
    let totalOutput = 0
    let estimatedCostCalls = 0
    let activeDays = 0

    for (const date of dates) {
      const day = byDate.get(date)
      let dCost = 0
      let dCalls = 0
      let dIn = 0
      let dCached = 0
      let dSavings = 0
      let dOut = 0
      let dEst = 0
      if (day) {
        for (const p of day.purposes) {
          dCost += p.cost
          dCalls += p.calls
          dIn += p.inputTokens
          dCached += p.cachedInputTokens ?? 0
          dSavings += p.cacheSavings ?? 0
          dOut += p.outputTokens
          dEst += p.estimatedCostCalls

          const cur = byPurpose.get(p.purpose) ?? {
            purpose: p.purpose,
            calls: 0,
            cost: 0,
            inputTokens: 0,
            outputTokens: 0,
            estimatedCostCalls: 0,
            medianMs: null,
            maxMs: null,
            isRangeMedian: false,
            medians: [],
          }
          cur.calls += p.calls
          cur.cost += p.cost
          cur.inputTokens += p.inputTokens
          cur.outputTokens += p.outputTokens
          cur.estimatedCostCalls += p.estimatedCostCalls
          if (p.durationMs?.median !== null && p.durationMs?.median !== undefined) cur.medians.push(p.durationMs.median)
          if (p.durationMs?.max !== null && p.durationMs?.max !== undefined) {
            cur.maxMs = cur.maxMs === null ? p.durationMs.max : Math.max(cur.maxMs, p.durationMs.max)
          }
          byPurpose.set(p.purpose, cur)
        }
      }
      if (dCalls > 0) activeDays++
      totalCost += dCost
      totalCalls += dCalls
      totalInput += dIn
      totalCachedInput += dCached
      totalCacheSavings += dSavings
      totalOutput += dOut
      estimatedCostCalls += dEst
      points.push({ date, cost: dCost, calls: dCalls, inputTokens: dIn, outputTokens: dOut, estimatedCalls: dEst })
    }

    const serverPurposes = summary.data?.purposes
    const purposes: PurposeAggregate[] =
      serverPurposes && serverPurposes.length > 0
        ? serverPurposes.map((p) => ({
            purpose: p.purpose,
            calls: p.calls,
            cost: p.cost,
            inputTokens: p.inputTokens,
            outputTokens: p.outputTokens,
            estimatedCostCalls: p.estimatedCostCalls,
            medianMs: p.durationMs?.median ?? null,
            maxMs: p.durationMs?.max ?? null,
            isRangeMedian: true,
          }))
        : [...byPurpose.values()]
            .map(({ medians, ...rest }) => ({
              ...rest,
              medianMs: medians.length ? medians.reduce((a, b) => a + b, 0) / medians.length : null,
              isRangeMedian: false,
            }))
            .sort((a, b) => b.cost - a.cost || b.calls - a.calls)

    const cacheHitPct = totalInput > 0 ? Math.round((totalCachedInput * 100) / totalInput) : 0

    return {
      points: activeDays > 0 ? points : [],
      activeDays,
      windowDays: points.length,
      purposes,
      totalCost,
      totalCalls,
      totalInput,
      totalCachedInput,
      totalCacheSavings,
      cacheHitPct,
      totalOutput,
      estimatedCostCalls,
    }
  }, [summary.data, summary.from, summary.to])

  const refreshing = summary.phase === 'loading' || (Boolean(highlightedCallId) && lookedUp.phase === 'loading')

  return (
    <div className="stack">
      {/* Deep-linked Call or Deputy Run X-Ray (when jumping from ThingPage "看调用" or Dossier "看调用内容") */}
      {highlightedCallId && (
        <div className="stack-sm">
          <div className="obs-trace-banner" role="status">
            <span>
              {lookedUp.data ? (
                <>
                  已定位调用记录：<span className="obs-mono">{highlightedCallId.slice(0, 8)}</span>
                </>
              ) : lookedUp.phase === 'failed' ? (
                lookedUp.notFound ? (
                  <>
                    未找到编号 <span className="obs-mono">{highlightedCallId.slice(0, 8)}</span> 的调用记录（可能已清理或无权限）。
                  </>
                ) : (
                  <>定位调用记录失败：{lookedUp.problem}</>
                )
              ) : (
                <>
                  正在定位调用记录：<span className="obs-mono">{highlightedCallId.slice(0, 8)}</span>
                </>
              )}
            </span>
            <Button size="sm" variant="quiet" onClick={onClearHighlight}>
              关闭定位
            </Button>
          </div>
          {lookedUp.data && <ExecutionXRay standaloneCall={lookedUp.data} />}
        </div>
      )}

      {highlightedRunId && (
        <div className="stack-sm">
          <div className="obs-trace-banner" role="status">
            <span>
              {runCalls.phase === 'loading' ? (
                <>
                  正在调取副手任务调用：<span className="obs-mono">{highlightedRunId.slice(0, 8)}</span>
                </>
              ) : runCalls.phase === 'failed' ? (
                <>读取副手任务调用失败：{runCalls.problem}</>
              ) : locatedRunCalls.length > 0 ? (
                <>
                  已定位副手任务 <span className="obs-mono">{highlightedRunId.slice(0, 8)}</span>：{locatedRunCalls.length} 次调用 · 合计花费{' '}
                  <strong>{formatCost(locatedRunCost)}</strong>
                </>
              ) : (
                <>
                  副手任务 <span className="obs-mono">{highlightedRunId.slice(0, 8)}</span> 暂无已记录的模型调用（可能为手动转交或尚未提交模型）。
                </>
              )}
            </span>
            <Button size="sm" variant="quiet" onClick={onClearHighlight}>
              关闭定位
            </Button>
          </div>
          {locatedRunCalls.map((call) => (
            <ExecutionXRay key={call.id} standaloneCall={call} />
          ))}
        </div>
      )}

      {/* Time Range Toolbar */}
      <div className="obs-toolbar obs-usage-toolbar">
        <div className="row" style={{ gap: 10, flexWrap: 'wrap' }}>
          <Seg<RangeDays>
            label="统计时间范围"
            value={range}
            onChange={setRange}
            items={[
              { value: '7', label: '近 7 天' },
              { value: '14', label: '近 14 天' },
              { value: '30', label: '近 30 天' },
            ]}
          />
          <span className="tiny muted obs-desktop-only">点击每日柱状图任意一天，直接跳到「今天干了啥」看当天每笔执行与 Prompt 解剖</span>
        </div>
        <Button
          size="sm"
          variant="quiet"
          aria-label={refreshing ? '刷新中' : '刷新'}
          disabled={refreshing}
          icon={<RotateCw size={13} className={refreshing ? 'obs-spin' : undefined} />}
          onClick={() => {
            summary.reload()
            if (highlightedCallId) lookedUp.reload()
            if (highlightedRunId) runCalls.reload()
          }}
        >
          <span className="obs-desktop-only">{refreshing ? '刷新中…' : '刷新'}</span>
        </Button>
      </div>

      {summary.phase === 'failed' && (
        <div className="obs-problem" role="alert">
          <span>{summary.problem}</span>
          <Button size="sm" onClick={summary.reload}>
            重试
          </Button>
        </div>
      )}

      {summary.phase === 'loading' && !summary.data && (
        <Sheet pad>
          <p className="row muted">
            <Spinner /> 正在读取花费与性能统计…
          </p>
        </Sheet>
      )}

      {summary.data && (
        <>
          <div className="obs-overview" role="group" aria-label="区间花费概览">
            <div className="obs-tile">
              <span className="k">近 {range} 天实付总计</span>
              <span className="v">{formatCost(aggregated.totalCost)}</span>
              <span className="d">
                {aggregated.totalCacheSavings > 0
                  ? `Prompt 缓存已省 ${formatCost(aggregated.totalCacheSavings)}${aggregated.estimatedCostCalls > 0 ? ` · 含 ${aggregated.estimatedCostCalls} 次估算` : ''}`
                  : aggregated.estimatedCostCalls > 0
                    ? `含 ${aggregated.estimatedCostCalls} 次单价估算`
                    : '按每次调用单价汇总'}
              </span>
            </div>
            <div className="obs-tile">
              <span className="k">调用总次数</span>
              <span className="v">{aggregated.totalCalls} 次</span>
              <span className="d">
                {aggregated.activeDays} 个活跃日（共 {aggregated.windowDays} 天）
              </span>
            </div>
            <div className="obs-tile">
              <span className="k">输入 Token</span>
              <span className="v">{formatTokens(aggregated.totalInput)}</span>
              <span className="d">
                {aggregated.totalCachedInput > 0
                  ? `缓存命中 ${aggregated.cacheHitPct}%（${formatTokens(aggregated.totalCachedInput)}）`
                  : '累计上下文读取'}
              </span>
            </div>
            <div className="obs-tile">
              <span className="k">输出 Token</span>
              <span className="v">{formatTokens(aggregated.totalOutput)}</span>
              <span className="d">累计模型生成</span>
            </div>
          </div>

          <DailyCostChart points={aggregated.points} onSelectDate={onSelectDate} />
          <PurposeBreakdownChart items={aggregated.purposes} title={`近 ${range} 天按功能分摊`} />
          <ExecutionTimingSheet days={summary.data.days} rangeTimings={summary.data.timings} />
        </>
      )}
    </div>
  )
}
