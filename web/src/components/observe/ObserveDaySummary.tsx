import { ChevronRight } from 'lucide-react'
import { formatCost } from '../../domain/observe'
import type { DayActivityState } from '../../store/observe'
import { Button, Spinner } from '../ui'

export function ObserveDaySummary({
  date, day, dayLabelPrefix, userWorkCount, bgWorkCount, failedJobCount, counts, reloadAll, onOpenHealth, onOpenIssues,
}: {
  date: string
  day: DayActivityState
  dayLabelPrefix: string
  userWorkCount: number
  bgWorkCount: number
  failedJobCount: number
  counts: { failures: number; deferrals: number }
  reloadAll: () => void
  onOpenHealth: () => void
  onOpenIssues: () => void
}) {
  const dailyCost = day.data?.cost
  const settledCost = dailyCost?.settled ?? 0
  const cacheSavings = dailyCost?.cacheSavings ?? 0
  const heldReservations = dailyCost?.heldReservations ?? 0

  return (
    <section className="obs-hero-pulse" aria-label="当日概览">
      {day.phase === 'loading' && !day.data ? (
        <p className="row obs-meta-text">
          <Spinner /> 正在读取 {date} 的系统动态…
        </p>
      ) : day.phase === 'failed' ? (
        <div className="obs-problem" role="alert">
          <span>{day.problem}</span>
          <Button size="sm" onClick={reloadAll}>
            重试
          </Button>
        </div>
      ) : (
        <>
          <p className="obs-hero-sentence">
            {dayLabelPrefix}帮你办了 <strong>{userWorkCount}</strong> 件事，后台自动整理了{' '}
            <strong>{bgWorkCount.toLocaleString('zh-CN')}</strong> 次，花了{' '}
            <strong className="obs-mono">{formatCost(settledCost)}</strong>
            {cacheSavings > 0.0001 && (
              <span className="obs-hero-saved">
                （缓存省 <span className="obs-mono">{formatCost(cacheSavings)}</span>）
              </span>
            )}
            。
          </p>
          <div className="obs-hero-status-row">
            {failedJobCount > 0 && (
              <button type="button" className="obs-status-btn danger" onClick={onOpenHealth}>
                <span className="obs-dot danger" aria-hidden="true" />
                <span>{failedJobCount} 项后台任务待处理</span>
                <ChevronRight size={14} />
              </button>
            )}
            {counts.failures > 0 && (
              <button type="button" className="obs-status-btn warn" onClick={onOpenIssues}>
                <span className="obs-dot warn" aria-hidden="true" />
                <span>当日 {counts.failures} 次异常记录</span>
                <ChevronRight size={14} />
              </button>
            )}
            {failedJobCount === 0 && counts.failures === 0 && (
              <span className="obs-status-inline">
                <span className="obs-dot ok" aria-hidden="true" />
                <span>
                  {counts.deferrals > 0
                    ? `一切正常 · ${counts.deferrals} 次正常排队让行`
                    : '一切正常'}
                </span>
              </span>
            )}
            {heldReservations > 0 && (
              <span className="obs-meta-text">· 预留未结算 {formatCost(heldReservations)}</span>
            )}
            {day.data?.cost?.unknownCostInvocations ? (
              <span className="obs-meta-text">· {day.data.cost.unknownCostInvocations} 次花费未知</span>
            ) : null}
          </div>
        </>
      )}
    </section>
  )
}
