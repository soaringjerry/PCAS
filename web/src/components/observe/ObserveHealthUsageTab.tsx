import { useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router'
import { ArrowUpRight, CheckCheck, FileText, RotateCw, Unlock, X } from 'lucide-react'
import type { Job } from '../../domain/types'
import { jobStatusLabel, sourceStatusLabel, triggerLabel } from '../../domain/labels'
import {
  connectorLabel,
  coverageGapLabel,
  formatCost,
  formatTokens,
  functionLabel,
  importBatchStateLabel,
  reasonLabel,
  shiftCivilDate,
} from '../../domain/observe'
import { formatAgo, formatWhen } from '../../domain/time'
import { useStore } from '../../store/context'
import { useBackgroundHealth, useInputCoverage, useUsageSummary } from '../../store/observe'
import { useToast } from '../../store/toast'
import { SourceSheet } from '../SourceSheet'
import { Button, Empty, Fold, Progress, Seg, Sheet, Spinner, Tag } from '../ui'
import {
  DailyCostChart,
  ExecutionTimingSheet,
  PurposeBreakdownChart,
  type DailyCostPoint,
  type PurposeAggregate,
} from './ObserveCharts'

type RangeDays = '7' | '14' | '30'

const jobRank = { failed: 0, running: 1, waiting: 2, queued: 3, done: 4 } as const
const DONE_PAGE_SIZE = 20
const CONNECTOR_COLORS = [
  'var(--chart-1)',
  'var(--chart-2)',
  'var(--chart-3)',
  'var(--chart-4)',
  'var(--chart-5)',
  'var(--chart-6)',
] as const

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

/** Merged Spend & Background Health Tab ("花费与健康", P6):
 *  - Single hero metric (30px) + plain-language spend/cache/health summary sentence
 *  - Daily cost chart (click any bar -> jump to Today timeline) + Top-5 functions (expand rest) + latency waterfall
 *  - Explicitly scoped "近 1 小时后台健康": failed jobs with single & batch retry/dismiss,
 *    only-expand-abnormal stages (calm green summary when healthy), input coverage bar & gaps with SourceSheet */
export function ObserveHealthUsageTab({
  focusHealth = false,
  onSelectDate,
}: {
  focusHealth?: boolean
  onSelectDate: (date: string) => void
}) {
  const { state, dispatch } = useStore()
  const toast = useToast()
  const tz = state.settings.timezone ?? 'UTC'
  const [range, setRange] = useState<RangeDays>('14')
  const [doneShown, setDoneShown] = useState(0)
  const [showNormalStages, setShowNormalStages] = useState(false)
  const [sourceId, setSourceId] = useState<string | null>(null)
  const [retryingId, setRetryingId] = useState<string | null>(null)
  const [dismissingId, setDismissingId] = useState<string | null>(null)
  const [retryingAll, setRetryingAll] = useState(false)
  const [dismissingAll, setDismissingAll] = useState(false)
  const healthSectionRef = useRef<HTMLElement | null>(null)

  const summary = useUsageSummary(Number(range), tz, true)
  const health = useBackgroundHealth(true)
  const coverage = useInputCoverage(true)

  useEffect(() => {
    if (focusHealth && healthSectionRef.current) {
      healthSectionRef.current.scrollIntoView({ behavior: 'smooth', block: 'start' })
    }
  }, [focusHealth])

  const aggregated = useMemo(() => {
    const days = Array.isArray(summary.data?.days) ? summary.data.days : []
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
        for (const p of Array.isArray(day.purposes) ? day.purposes : []) {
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

    const serverPurposes = Array.isArray(summary.data?.purposes) ? summary.data.purposes : []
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

  // Queue jobs & stage health
  const finishedJobs = state.jobs.filter((j) => j.status === 'done')
  const finishedCount = finishedJobs.length
  const failedJobs = state.jobs.filter((j) => j.status === 'failed')
  const failedCount = failedJobs.length
  const runningCount = state.jobs.filter((j) => j.status === 'running' || j.status === 'queued' || j.status === 'waiting').length
  const activeJobs = state.jobs.filter((j) => j.status !== 'done').sort((a, b) => jobRank[a.status] - jobRank[b.status])
  const visibleDoneJobs = doneShown > 0 ? finishedJobs.slice(0, doneShown) : []
  const jobs = [...activeJobs, ...visibleDoneJobs]
  const remainingDone = finishedCount - visibleDoneJobs.length
  const attentionSources = state.sources.filter((s) => s.status === 'failed' || s.status === 'syncing' || s.status === 'unverified')

  const healthStages = Array.isArray(health.data?.stages) ? health.data.stages : []
  const healthOverflow = Array.isArray(health.data?.overflow) ? health.data.overflow : []
  const totalDeferred = healthStages.reduce((sum, s) => sum + s.deferred, 0)
  const totalStageFailures = healthStages.reduce((sum, s) => sum + s.failure, 0)
  const totalOverflow = healthOverflow.reduce((sum, o) => sum + o.count, 0)

  const sortedStages = [...healthStages].sort(
    (a, b) => (b.failure - a.failure) || (b.deferred - a.deferred) || (b.calls - a.calls) || (b.success - a.success),
  )
  const abnormalStages = sortedStages.filter(
    (s) => s.failure > 0 || s.deferred > 0 || (s.hourlyBudget > 0 && s.calls / s.hourlyBudget >= 0.7),
  )
  const normalStages = sortedStages.filter((s) => !abnormalStages.includes(s))
  const stagesToRender = showNormalStages ? sortedStages : abnormalStages

  const refreshing = summary.phase === 'loading' || health.phase === 'loading' || coverage.phase === 'loading'

  const reloadAll = () => {
    summary.reload()
    health.reload()
    coverage.reload()
  }

  const handleRetry = async (jobId: string) => {
    setRetryingId(jobId)
    await dispatch({ type: 'retryJob', id: jobId })
    setRetryingId(null)
    health.reload()
    coverage.reload()
  }

  const handleReleaseVault = async (job: Job) => {
    if (!job.recordId) return
    setRetryingId(job.id)
    const ok = await dispatch({ type: 'setMemoryPrivacyDrawer', id: job.recordId, drawer: 'private' })
    setRetryingId(null)
    if (ok) toast.show('已移出保险箱至「私人」抽屉并重新排队处理')
    health.reload()
    coverage.reload()
  }

  const handleDismiss = async (jobId: string) => {
    setDismissingId(jobId)
    const ok = await dispatch({ type: 'dismissJob', id: jobId })
    setDismissingId(null)
    if (ok) toast.show('已忽略该条报错，原资料已保留')
    health.reload()
    coverage.reload()
  }

  const retryableJobs = failedJobs.filter((j) => j.errorCode !== 'vault_cloud_blocked')

  const handleRetryAll = async () => {
    if (retryableJobs.length === 0) return
    setRetryingAll(true)
    for (const j of retryableJobs) {
      await dispatch({ type: 'retryJob', id: j.id })
    }
    setRetryingAll(false)
    toast.show(`已将 ${retryableJobs.length} 项失败任务重新排队`)
    health.reload()
    coverage.reload()
  }

  const handleDismissAll = async () => {
    setDismissingAll(true)
    let cleared = 0
    for (const j of failedJobs) {
      if (await dispatch({ type: 'dismissJob', id: j.id })) cleared++
    }
    setDismissingAll(false)
    if (cleared > 0) toast.show(`已忽略 ${cleared} 项报错，所有原资料保持完好`)
    health.reload()
    coverage.reload()
  }

  const totalHealthProblems = failedCount + totalStageFailures

  return (
    <div className="obs-wide-col stack">
      {/* Top Range Bar + Single Hero Spend Metric (30px) & Health Status */}
      <section className="obs-health-hero" aria-label="花费与健康总览">
        <div className="obs-health-hero-top">
          <div className="obs-health-hero-main">
            <div className="obs-hero-big-row">
              <span className="obs-hero-big obs-mono">{formatCost(aggregated.totalCost)}</span>
              <span className="obs-hero-big-sub">
                近 {range} 天实付
                {aggregated.totalCacheSavings > 0.0001 && (
                  <span className="obs-hero-saved">
                    {' '}· 缓存省 <span className="obs-mono">{formatCost(aggregated.totalCacheSavings)}</span>
                  </span>
                )}
              </span>
            </div>
            <div className="obs-hero-status-row">
              <span className="obs-meta-text">
                {aggregated.totalCalls.toLocaleString('zh-CN')} 次调用 · 输入 {formatTokens(aggregated.totalInput)}
                {aggregated.cacheHitPct > 0 ? `（缓存 ${aggregated.cacheHitPct}%）` : ''} · 输出{' '}
                {formatTokens(aggregated.totalOutput)}
              </span>
              {totalHealthProblems > 0 ? (
                <button
                  type="button"
                  className="obs-status-btn danger"
                  onClick={() => healthSectionRef.current?.scrollIntoView({ behavior: 'smooth', block: 'start' })}
                >
                  <span className="obs-dot danger" aria-hidden="true" />
                  <span>
                    {failedCount > 0 ? `${failedCount} 项队列失败` : `近 1 小时 ${totalStageFailures} 次阶段失败`}
                  </span>
                </button>
              ) : totalDeferred > 0 ? (
                <span className="obs-status-inline">
                  <span className="obs-dot ok" aria-hidden="true" />
                  <span>后台正常 · 近 1 小时 {totalDeferred} 次正常限流让行</span>
                </span>
              ) : (
                <span className="obs-status-inline">
                  <span className="obs-dot ok" aria-hidden="true" />
                  <span>后台一切正常{runningCount > 0 ? ` · ${runningCount} 项进行中` : ''}</span>
                </span>
              )}
            </div>
          </div>

          <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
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
            <Button
              size="sm"
              variant="quiet"
              aria-label={refreshing ? '刷新中' : '刷新'}
              disabled={refreshing}
              icon={<RotateCw size={14} className={refreshing ? 'obs-spin' : undefined} />}
              onClick={reloadAll}
            />
          </div>
        </div>
      </section>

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
          <p className="row obs-meta-text">
            <Spinner /> 正在读取花费与性能统计…
          </p>
        </Sheet>
      )}

      {/* PART A: Spend & Latency */}
      {summary.data && (
        <div className="stack">
          <DailyCostChart points={aggregated.points} onSelectDate={onSelectDate} />
          <PurposeBreakdownChart items={aggregated.purposes} title={`近 ${range} 天按功能分摊`} defaultLimit={5} />
          <ExecutionTimingSheet days={summary.data.days} rangeTimings={summary.data.timings} />
        </div>
      )}

      {/* PART B: Background Health & Queue Recovery (Explicitly 1-Hour Window) */}
      <section ref={healthSectionRef} className="obs-section-divider stack" aria-label="近 1 小时后台健康与队列恢复">
        <div className="obs-section-head">
          <h2>近 1 小时后台健康与队列恢复</h2>
          <span className="obs-meta-text">
            {runningCount > 0 ? `进行/排队 ${runningCount} 项 · ` : ''}
            已完成 {finishedCount} 项
            {state.organize ? ` · 整理进度 ${state.organize.done}/${state.organize.total}` : ''}
          </span>
        </div>

        {health.phase === 'failed' && (
          <div className="obs-problem" role="alert">
            <span>{health.problem}</span>
            <Button size="sm" onClick={health.reload}>
              重试
            </Button>
          </div>
        )}

        {/* Queue Jobs */}
        <Sheet
          title={<h3>后台在做的事</h3>}
          aside={
            failedCount > 0 ? (
              <div className="row" style={{ gap: 8 }}>
                {retryableJobs.length > 0 && failedCount > 1 && (
                  <Button
                    size="sm"
                    disabled={retryingAll || dismissingAll || retryingId !== null || dismissingId !== null}
                    icon={<RotateCw size={13} className={retryingAll ? 'obs-spin' : undefined} />}
                    onClick={() => void handleRetryAll()}
                  >
                    {retryingAll ? '重试中…' : `全部重试（${retryableJobs.length}）`}
                  </Button>
                )}
                <Button
                  size="sm"
                  variant="quiet"
                  disabled={retryingAll || dismissingAll || retryingId !== null || dismissingId !== null}
                  icon={<CheckCheck size={13} />}
                  onClick={() => void handleDismissAll()}
                >
                  {dismissingAll ? '忽略中…' : failedCount > 1 ? `全部忽略（${failedCount}）` : '忽略报错'}
                </Button>
              </div>
            ) : (
              <span className="obs-meta-text">失败任务可原地重试或忽略</span>
            )
          }
        >
          {jobs.length === 0 ? (
            <Empty>现在没有进行中或卡住的后台任务。</Empty>
          ) : (
            <div className="list">
              {jobs.map((job) => (
                <div key={job.id} className="item">
                  <div className="grow stack-sm" style={{ gap: 6 }}>
                    <div className="spread">
                      <span className="item-title">{job.title}</span>
                      <Tag tone={jobStatusLabel[job.status].tone}>{jobStatusLabel[job.status].text}</Tag>
                    </div>
                    <div className="obs-row-meta">
                      {triggerLabel[job.trigger]} · {job.detail}
                      {job.nextRunAt && job.status !== 'done' ? ` · 下次：${formatWhen(job.nextRunAt, tz)}` : ''}
                    </div>
                    {job.status === 'running' && job.progress !== undefined && <Progress value={job.progress} />}
                    {job.status === 'failed' && (
                      <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
                        {job.recovery && <span className="obs-meta-text">建议：{job.recovery}</span>}
                        {job.errorCode === 'vault_cloud_blocked' && job.recordId ? (
                          <>
                            <Button
                              size="sm"
                              variant="primary"
                              disabled={retryingId === job.id || dismissingId === job.id}
                              icon={<Unlock size={13} />}
                              onClick={() => void handleReleaseVault(job)}
                            >
                              {retryingId === job.id ? '处理中…' : '移到私人并重跑'}
                            </Button>
                            <Button
                              size="sm"
                              variant="quiet"
                              disabled={retryingId === job.id || dismissingId === job.id}
                              icon={<FileText size={13} />}
                              onClick={() => setSourceId(job.recordId!)}
                            >
                              查看原文
                            </Button>
                          </>
                        ) : (
                          <Button
                            size="sm"
                            variant="primary"
                            disabled={retryingId === job.id || dismissingId === job.id}
                            icon={<RotateCw size={13} />}
                            onClick={() => void handleRetry(job.id)}
                          >
                            {retryingId === job.id ? '正在重试…' : '重试'}
                          </Button>
                        )}
                        <Button
                          size="sm"
                          variant="quiet"
                          disabled={retryingId === job.id || dismissingId === job.id}
                          icon={<X size={13} />}
                          onClick={() => void handleDismiss(job.id)}
                        >
                          {dismissingId === job.id ? '忽略中…' : '忽略报错'}
                        </Button>
                      </div>
                    )}
                  </div>
                </div>
              ))}
            </div>
          )}

          {finishedCount > 0 && (
            <div className="obs-expand-footer row" style={{ gap: 12 }}>
              {doneShown === 0 ? (
                <button
                  type="button"
                  className="obs-text-link"
                  aria-expanded={false}
                  onClick={() => setDoneShown(DONE_PAGE_SIZE)}
                >
                  已完成 {finishedCount} 项，点开查看
                </button>
              ) : (
                <>
                  {remainingDone > 0 && (
                    <button
                      type="button"
                      className="obs-text-link"
                      onClick={() => setDoneShown((n) => n + DONE_PAGE_SIZE)}
                    >
                      再看 {Math.min(DONE_PAGE_SIZE, remainingDone)} 项（还剩 {remainingDone} 项）
                    </button>
                  )}
                  <button
                    type="button"
                    className="obs-text-link"
                    aria-expanded={true}
                    onClick={() => setDoneShown(0)}
                  >
                    收起已完成
                  </button>
                </>
              )}
            </div>
          )}
        </Sheet>

        {/* Stage Health: Expand ONLY abnormal/deferred/near-budget stages by default */}
        <Sheet
          title={<h3>受限阶段健康（近 1 小时）</h3>}
          aside={<span className="obs-meta-text">仅展开异常或限流阶段</span>}
        >
          {health.phase === 'loading' && !health.data && (
            <div className="sheet-pad">
              <p className="row obs-meta-text">
                <Spinner /> 正在读取阶段健康…
              </p>
            </div>
          )}
          {health.data && healthStages.length === 0 && <Empty>暂无已登记的受限后台阶段。</Empty>}
          {health.data && healthStages.length > 0 && (
            <>
              {stagesToRender.length === 0 ? (
                <div className="obs-healthy-summary">
                  <span className="obs-status-inline">
                    <span className="obs-dot ok" aria-hidden="true" />
                    <span>全部 {sortedStages.length} 个后台阶段近 1 小时运行正常</span>
                  </span>
                  <button
                    type="button"
                    className="obs-text-link"
                    aria-expanded={false}
                    onClick={() => setShowNormalStages(true)}
                  >
                    展开查看明细
                  </button>
                </div>
              ) : (
                <>
                  <div className="list">
                    {stagesToRender.map((s) => {
                      const deferredEntries = Object.entries(s.deferredBy ?? {})
                      const ratio = s.hourlyBudget > 0 ? Math.min(1, s.calls / s.hourlyBudget) : 0
                      return (
                        <div key={s.stage} className="item">
                          <div className="grow obs-stage-row">
                            <div className="spread" style={{ gap: 8, flexWrap: 'wrap' }}>
                              <span className="item-title">
                                {functionLabel(s.stage)}{' '}
                                <span className="obs-mono obs-meta-text">{s.stage}</span>
                              </span>
                              <div className="obs-stage-nums">
                                <span className="obs-meta-text">成功 {s.success}</span>
                                {s.deferred > 0 && <Tag tone="warning">延后等待 {s.deferred}</Tag>}
                                {s.failure > 0 && <Tag tone="danger">失败 {s.failure}</Tag>}
                                {s.overflow > 0 && <span className="obs-meta-text">裁剪 {s.overflow}</span>}
                              </div>
                            </div>
                            <div className={`obs-stage-budget${ratio >= 0.95 ? ' danger' : ratio >= 0.7 ? ' warn' : ''}`}>
                              <span className="obs-meta-text">
                                小时调用 {s.calls} / {s.hourlyBudget}
                              </span>
                              <Progress value={ratio} />
                              <span className="obs-mono obs-meta-text">{Math.round(ratio * 100)}%</span>
                            </div>
                            {deferredEntries.length > 0 && (
                              <div className="obs-meta-text">
                                延后原因：{deferredEntries.map(([r, n]) => `${reasonLabel(r)}（${n}）`).join('、')}
                              </div>
                            )}
                            {s.lastFailure && (
                              <div className="obs-warn-text">近 1 小时最近失败：{reasonLabel(s.lastFailure)}</div>
                            )}
                            {(s.withdrawn.deadlines > 0 || s.withdrawn.requirements > 0) && (
                              <div className="obs-meta-text">
                                重整理撤回：期限 {s.withdrawn.deadlines} · 助手要求 {s.withdrawn.requirements}
                              </div>
                            )}
                          </div>
                        </div>
                      )
                    })}
                  </div>

                  {normalStages.length > 0 && (
                    <div className="obs-expand-footer">
                      <button
                        type="button"
                        className="obs-text-link"
                        aria-expanded={showNormalStages}
                        onClick={() => setShowNormalStages((v) => !v)}
                      >
                        {showNormalStages
                          ? '收起正常阶段'
                          : `其余 ${normalStages.length} 个阶段运行正常，点开查看`}
                      </button>
                    </div>
                  )}
                </>
              )}
            </>
          )}
        </Sheet>

        {health.data && healthOverflow.length > 0 && (
          <Sheet>
            <Fold
              title="近 1 小时预算与上下文裁剪记录"
              summary={`${totalOverflow.toLocaleString('zh-CN')} 次（正常上下文配额保护）`}
            >
              <ul className="obs-gaps">
                {healthOverflow.map((o, i) => (
                  <li key={`${o.stage}:${o.reason}:${i}`}>
                    {functionLabel(o.stage)}：{reasonLabel(o.reason)}（× {o.count.toLocaleString('zh-CN')}）
                  </li>
                ))}
              </ul>
            </Fold>
          </Sheet>
        )}

        {/* Input Coverage & Gaps */}
        {coverage.data && typeof coverage.data.sourcesTotal === 'number' && (
          <Sheet
            title={<h3>输入覆盖度与缺口</h3>}
            aside={
              <Link className="obs-action-link" to="/library?tab=sources">
                <span>全部来源（{(coverage.data.sourcesTotal ?? 0).toLocaleString('zh-CN')}）</span>
                <ArrowUpRight size={13} />
              </Link>
            }
          >
            <div className="sheet-pad stack">
              <div className="obs-row-meta">
                有效来源 {(coverage.data.sourcesTotal ?? 0).toLocaleString('zh-CN')} 条 · 含附件{' '}
                {(coverage.data.attachmentsTotal ?? 0).toLocaleString('zh-CN')} 个
                {(coverage.data.redactedAttachments ?? 0) > 0 ? ` · 已移除原附件 ${coverage.data.redactedAttachments} 个` : ''}
                {(coverage.data.sourceJobsQueued ?? 0) > 0 ? ` · 待处理 ${coverage.data.sourceJobsQueued} 项` : ''}
                {(coverage.data.sourceJobsFailed ?? 0) > 0 ? ` · 来源异常 ${coverage.data.sourceJobsFailed} 项` : ''}
              </div>

              {(coverage.data.connectors ?? []).length > 0 && (() => {
                const connectors = coverage.data.connectors ?? []
                const sumTotal = Math.max(
                  coverage.data.sourcesTotal ?? 0,
                  connectors.reduce((acc, c) => acc + (c.total ?? 0), 0),
                  1,
                )
                return (
                  <>
                    <div className="obs-mix-bar" role="img" aria-label="各渠道输入来源占比">
                      {connectors.slice(0, 8).map((c, idx) => {
                        const pct = ((c.total ?? 0) / sumTotal) * 100
                        if (pct <= 0) return null
                        return (
                          <span
                            key={c.connector}
                            className="obs-mix-seg"
                            style={{ width: `${Math.max(2, pct)}%`, background: CONNECTOR_COLORS[idx % CONNECTOR_COLORS.length] }}
                            title={`${connectorLabel(c.connector)}：${(c.total ?? 0).toLocaleString('zh-CN')} 条（${Math.round(pct)}%）`}
                          />
                        )
                      })}
                    </div>
                    <div className="obs-cov-grid">
                      {connectors.map((c, idx) => {
                        const share = Math.round(((c.total ?? 0) / sumTotal) * 100)
                        const color = CONNECTOR_COLORS[idx % CONNECTOR_COLORS.length]
                        return (
                          <div key={c.connector} className="obs-cov-cell">
                            <div className="obs-cov-head">
                              <span className="obs-cov-name">
                                <i className="obs-legend-dot" style={{ background: color }} />
                                {connectorLabel(c.connector)}
                              </span>
                              <span className="obs-mono obs-meta-text">{share}%</span>
                            </div>
                            <span className="obs-cov-num obs-mono">{(c.total ?? 0).toLocaleString('zh-CN')} 条</span>
                            <span className="obs-meta-text">
                              {(c.attachments ?? 0) > 0 ? `附件 ${c.attachments} · ` : ''}
                              {formatAgo(c.latestAt, tz)}
                            </span>
                          </div>
                        )
                      })}
                    </div>
                  </>
                )
              })()}

              {(coverage.data.importBatches ?? []).length > 0 && (
                <div className="stack-sm">
                  <div className="obs-slider-lbl">历史导入批次</div>
                  {(coverage.data.importBatches ?? []).map((b) => {
                    const st = importBatchStateLabel[b.state] ?? { text: b.state, tone: 'neutral' as const }
                    const total = Math.max(b.total ?? 0, (b.stored ?? 0) + (b.leftOut ?? 0), 1)
                    const storedPct = Math.min(100, Math.round(((b.stored ?? 0) / total) * 100))
                    const leftOutPct = Math.min(100 - storedPct, Math.round(((b.leftOut ?? 0) / total) * 100))
                    return (
                      <div key={b.id} className="obs-ref-row">
                        <div className="grow stack-sm" style={{ gap: 6 }}>
                          <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
                            <span className="item-title">{b.name}</span>
                            <Tag tone={st.tone}>{st.text}</Tag>
                            {(b.leftOut ?? 0) > 0 && <Tag tone="warning">未导入 {b.leftOut} 条</Tag>}
                          </div>
                          <div className="obs-mix-bar" aria-hidden="true">
                            {storedPct > 0 && (
                              <span className="obs-mix-seg" style={{ width: `${storedPct}%`, background: 'var(--chart-3)' }} />
                            )}
                            {leftOutPct > 0 && (
                              <span className="obs-mix-seg" style={{ width: `${Math.max(3, leftOutPct)}%`, background: 'var(--chart-4)' }} />
                            )}
                          </div>
                          <div className="obs-meta-text">
                            已存 {(b.stored ?? 0).toLocaleString('zh-CN')} / 总计 {(b.total ?? 0).toLocaleString('zh-CN')}（{storedPct}%）
                            {b.errorCode ? ` · ${reasonLabel(b.errorCode)}` : ''}
                          </div>
                        </div>
                        <span className="obs-meta-text">{formatAgo(b.updatedAt, tz)}</span>
                      </div>
                    )
                  })}
                </div>
              )}

              {(coverage.data.gaps ?? []).length > 0 && (
                <Fold title="覆盖缺口明细" summary={`${(coverage.data.gaps ?? []).length} 条可查看原文`}>
                  <div className="obs-refs-list" style={{ marginTop: 10 }}>
                    {(coverage.data.gaps ?? []).map((g, i) => (
                      <div key={`${g.sourceId}:${g.reason}:${i}`} className="obs-ref-row">
                        <div className="grow stack-sm" style={{ gap: 4 }}>
                          <div className="row" style={{ gap: 8 }}>
                            <Tag tone={g.reason === 'attachment_redacted' ? 'warning' : 'danger'}>
                              {coverageGapLabel(g.reason, g.errorCode)}
                            </Tag>
                            <span className="obs-meta-text">{connectorLabel(g.connector)}</span>
                          </div>
                          <div className="obs-ref-body">{g.title || g.sourceId.slice(0, 8)}</div>
                        </div>
                        <div className="row" style={{ gap: 8, flexShrink: 0 }}>
                          {g.jobId && (
                            <>
                              <Button
                                size="sm"
                                disabled={retryingId === g.jobId || dismissingId === g.jobId}
                                icon={<RotateCw size={13} />}
                                onClick={() => void handleRetry(g.jobId!)}
                              >
                                重试
                              </Button>
                              <Button
                                size="sm"
                                variant="quiet"
                                disabled={retryingId === g.jobId || dismissingId === g.jobId}
                                icon={<X size={13} />}
                                onClick={() => void handleDismiss(g.jobId!)}
                              >
                                忽略
                              </Button>
                            </>
                          )}
                          <Button size="sm" variant="quiet" onClick={() => setSourceId(g.sourceId)}>
                            查看原文
                          </Button>
                        </div>
                      </div>
                    ))}
                  </div>
                </Fold>
              )}
            </div>
          </Sheet>
        )}

        {attentionSources.length > 0 && (
          <Sheet
            title={<h3>需要留意的输入来源</h3>}
            aside={
              <Link className="obs-action-link" to="/library?tab=sources">
                <span>全部来源</span>
                <ArrowUpRight size={13} />
              </Link>
            }
          >
            <div className="list">
              {attentionSources.map((src) => (
                <div key={src.id} className="item">
                  <div className="grow stack-sm" style={{ gap: 4 }}>
                    <div className="spread">
                      <span className="item-title">{src.name}</span>
                      <Tag tone={sourceStatusLabel[src.status].tone}>{sourceStatusLabel[src.status].text}</Tag>
                    </div>
                    {src.note && <div className="obs-meta-text">{src.note}</div>}
                    <div className="obs-meta-text">
                      {!src.single ? `${src.itemCount} 条` : ''}
                      {!src.single && src.lastSyncAt ? ' · ' : ''}
                      {src.lastSyncAt ? `更新于 ${formatAgo(src.lastSyncAt, tz)}` : ''}
                    </div>
                  </div>
                  {src.single ? (
                    <Button size="sm" variant="quiet" onClick={() => setSourceId(src.id)}>
                      查看原文
                    </Button>
                  ) : (
                    <Link className="btn btn-quiet btn-sm" to="/library?tab=sources">
                      去来源列表
                    </Link>
                  )}
                </div>
              ))}
            </div>
          </Sheet>
        )}
      </section>

      {sourceId && <SourceSheet id={sourceId} onClose={() => { setSourceId(null); health.reload(); coverage.reload() }} />}
    </div>
  )
}
